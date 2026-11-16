// Package editor is the editing model: a document (text, cursor,
// selection, and history) and the operations a user performs on it. It owns
// no UI state, no goroutines, and no key policy: the app decides which key
// does what.
package editor

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"github.com/lunguini/penne/internal/buffer"
)

// TabWidth is the distance between tab stops, in display cells.
const TabWidth = 4

// Doc is an open document. The zero Doc is not ready; use New.
//
// The selection runs from anchor to cursor; it is empty when they are
// equal. Movement with extend set keeps the anchor (shift-movement); without
// it, movement collapses the selection.
type Doc struct {
	text   buffer.Text
	cursor buffer.Pos
	anchor buffer.Pos
	goal   int // display column vertical moves aim for; -1: the cursor's own

	undo, redo []state
	group      group // the kind of the last edit, for coalescing undo steps
	version    uint64
	nextID     uint64 // version ids are never reused, so undo can restore one
	saved      uint64
}

type state struct {
	text           buffer.Text
	cursor, anchor buffer.Pos
	version        uint64
}

// group classifies edits so a run of typing is one undo step.
type group int

const (
	groupNone group = iota
	groupType
	groupDelete
)

// Edit describes the lines an edit replaced: lines [From, To] of the old
// text became lines [From, From+Lines) of the new one. Apps use it to keep
// per-line data (highlight spans) aligned until they recompute it.
type Edit struct {
	From, To, Lines int
}

// New opens t with the cursor at the start, clean.
func New(t buffer.Text) Doc {
	return Doc{text: t, goal: -1, version: 0, nextID: 1}
}

func (d *Doc) Text() buffer.Text  { return d.text }
func (d *Doc) Cursor() buffer.Pos { return d.cursor }
func (d *Doc) Anchor() buffer.Pos { return d.anchor }
func (d *Doc) Dirty() bool        { return d.version != d.saved }
func (d *Doc) CanUndo() bool      { return len(d.undo) > 0 }
func (d *Doc) CanRedo() bool      { return len(d.redo) > 0 }
func (d *Doc) Line(i int) string  { return d.text.Line(i) }
func (d *Doc) Lines() int         { return d.text.Lines() }
func (d *Doc) Version() uint64    { return d.version }

// MarkSaved records that version (a Version() value taken when the save
// began) is what the file on disk now holds; edits made during the save
// keep the doc dirty.
func (d *Doc) MarkSaved(version uint64) { d.saved = version }

// Checkpoint ends the current undo step: the next edit starts a new one.
// Call it when a save begins, so undo can return to exactly the saved text.
func (d *Doc) Checkpoint() { d.group = groupNone }

// Selection is the selected range, ordered; ok is false when it is empty.
func (d *Doc) Selection() (from, to buffer.Pos, ok bool) {
	from, to = d.anchor, d.cursor
	if to.Less(from) {
		from, to = to, from
	}
	return from, to, from != to
}

// SelectedText is the selected text ("" when nothing is selected).
func (d *Doc) SelectedText() string {
	from, to, ok := d.Selection()
	if !ok {
		return ""
	}
	return d.text.Slice(from, to)
}

// SetCursor moves the cursor to p (clamped); extend keeps the anchor,
// otherwise the selection collapses to p.
func (d *Doc) SetCursor(p buffer.Pos, extend bool) {
	d.cursor = d.text.Clamp(p)
	if !extend {
		d.anchor = d.cursor
	}
	d.goal, d.group = -1, groupNone
}

// Select selects from anchor to cursor (both clamped).
func (d *Doc) Select(anchor, cursor buffer.Pos) {
	d.anchor, d.cursor = d.text.Clamp(anchor), d.text.Clamp(cursor)
	d.goal, d.group = -1, groupNone
}

// SelectAll selects the whole text, cursor at the end.
func (d *Doc) SelectAll() {
	last := d.text.Lines() - 1
	d.Select(buffer.Pos{}, buffer.Pos{Line: last, Col: len(d.text.Line(last))})
}

// SelectWord selects the word at p: a run of letters, digits, and
// underscores, or else the single grapheme there (whitespace runs select
// as one).
func (d *Doc) SelectWord(p buffer.Pos) {
	p = d.text.Clamp(p)
	line := d.text.Line(p.Line)
	from, to := WordAt(line, p.Col)
	d.Select(buffer.Pos{Line: p.Line, Col: from}, buffer.Pos{Line: p.Line, Col: to})
}

// SelectLine selects line i including its line break (up to the next
// line's start), as a triple-click does.
func (d *Doc) SelectLine(i int) {
	i = min(max(i, 0), d.text.Lines()-1)
	end := buffer.Pos{Line: i + 1}
	if i == d.text.Lines()-1 {
		end = buffer.Pos{Line: i, Col: len(d.text.Line(i))}
	}
	d.Select(buffer.Pos{Line: i}, end)
}

// replace applies one edit and records history. g coalesces: an edit of the
// same non-none group as the previous one joins its undo step. The
// selection collapses to the end of the inserted text.
func (d *Doc) replace(from, to buffer.Pos, s string, g group) Edit {
	from, to = d.text.Clamp(from), d.text.Clamp(to)
	if to.Less(from) {
		from, to = to, from
	}
	if g == groupNone || g != d.group {
		d.undo = append(d.undo, state{d.text, d.cursor, d.anchor, d.version})
	}
	d.redo = nil
	d.group = g
	d.text, d.cursor = d.text.Replace(from, to, s)
	d.anchor = d.cursor
	d.version, d.nextID = d.nextID, d.nextID+1
	d.goal = -1
	return Edit{From: from.Line, To: to.Line, Lines: strings.Count(s, "\n") + 1}
}

// target is where an edit at the cursor applies: the selection when there
// is one, else the cursor position; replacing reports a selection.
func (d *Doc) target() (from, to buffer.Pos, replacing bool) {
	if from, to, ok := d.Selection(); ok {
		return from, to, true
	}
	return d.cursor, d.cursor, false
}

// Insert types s at the cursor, replacing the selection ("\r\n" and "\r"
// become "\n"). Runs of single-grapheme typing coalesce into one undo step;
// a paste or a replaced selection is its own.
func (d *Doc) Insert(s string) Edit {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	from, to, replacing := d.target()
	g := groupType
	if replacing || strings.Contains(s, "\n") || uniseg.GraphemeClusterCount(s) > 1 {
		g = groupNone
	}
	return d.replace(from, to, s, g)
}

// Newline replaces the selection with a line break and indents the new
// line like the line it starts from (its leading spaces and tabs, up to
// the break).
func (d *Doc) Newline() Edit {
	from, to, _ := d.target()
	line := d.text.Line(from.Line)
	indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	if len(indent) > from.Col {
		indent = indent[:from.Col]
	}
	return d.replace(from, to, "\n"+indent, groupNone)
}

// Backspace deletes the selection, or the grapheme before the cursor
// (joining with the previous line at a line start). ok is false when there
// is nothing to delete.
func (d *Doc) Backspace() (Edit, bool) {
	if from, to, ok := d.Selection(); ok {
		return d.replace(from, to, "", groupNone), true
	}
	from := d.prev(d.cursor)
	if from == d.cursor {
		return Edit{}, false
	}
	return d.replace(from, d.cursor, "", groupDelete), true
}

// Delete deletes the selection, or the grapheme after the cursor (joining
// with the next line at a line end). ok is false when there is nothing to
// delete.
func (d *Doc) Delete() (Edit, bool) {
	if from, to, ok := d.Selection(); ok {
		return d.replace(from, to, "", groupNone), true
	}
	to := d.next(d.cursor)
	if to == d.cursor {
		return Edit{}, false
	}
	return d.replace(d.cursor, to, "", groupDelete), true
}

// Cut deletes the selection and returns its text; ok is false (and nothing
// changes) when nothing is selected.
func (d *Doc) Cut() (text string, e Edit, ok bool) {
	from, to, ok := d.Selection()
	if !ok {
		return "", Edit{}, false
	}
	text = d.text.Slice(from, to)
	return text, d.replace(from, to, "", groupNone), true
}

// Undo restores the state before the last undo step, selection included;
// ok is false when there is none.
func (d *Doc) Undo() bool {
	if len(d.undo) == 0 {
		return false
	}
	d.redo = append(d.redo, state{d.text, d.cursor, d.anchor, d.version})
	d.restore(d.undo[len(d.undo)-1])
	d.undo = d.undo[:len(d.undo)-1]
	return true
}

// Redo re-applies the last undone step; ok is false when there is none.
func (d *Doc) Redo() bool {
	if len(d.redo) == 0 {
		return false
	}
	d.undo = append(d.undo, state{d.text, d.cursor, d.anchor, d.version})
	d.restore(d.redo[len(d.redo)-1])
	d.redo = d.redo[:len(d.redo)-1]
	return true
}

func (d *Doc) restore(s state) {
	d.text, d.cursor, d.anchor, d.version = s.text, s.cursor, s.anchor, s.version
	d.goal, d.group = -1, groupNone
}

// Left and Right move one grapheme, across line ends. Without extend, a
// selection collapses to its start (Left) or end (Right) instead.
func (d *Doc) Left(extend bool) {
	if from, _, ok := d.Selection(); ok && !extend {
		d.SetCursor(from, false)
		return
	}
	d.SetCursor(d.prev(d.cursor), extend)
}

func (d *Doc) Right(extend bool) {
	if _, to, ok := d.Selection(); ok && !extend {
		d.SetCursor(to, false)
		return
	}
	d.SetCursor(d.next(d.cursor), extend)
}

// Home moves to the first non-blank character of the line, or to the line
// start when already there (the usual editor toggle). End moves to the end.
func (d *Doc) Home(extend bool) {
	line := d.text.Line(d.cursor.Line)
	first := len(line) - len(strings.TrimLeft(line, " \t"))
	col := first
	if d.cursor.Col == first {
		col = 0
	}
	d.SetCursor(buffer.Pos{Line: d.cursor.Line, Col: col}, extend)
}

func (d *Doc) End(extend bool) {
	d.SetCursor(buffer.Pos{Line: d.cursor.Line, Col: len(d.text.Line(d.cursor.Line))}, extend)
}

// Vertical moves n lines down (negative: up), keeping the display column
// the first vertical move started from. Past the first or last line it
// goes to that line's start or end.
func (d *Doc) Vertical(n int, extend bool) {
	if d.goal < 0 {
		d.goal = DisplayCol(d.text.Line(d.cursor.Line), d.cursor.Col)
	}
	goal := d.goal
	target := d.cursor.Line + n
	switch {
	case target < 0:
		d.cursor = buffer.Pos{}
	case target >= d.text.Lines():
		last := d.text.Lines() - 1
		d.cursor = buffer.Pos{Line: last, Col: len(d.text.Line(last))}
	default:
		d.cursor = buffer.Pos{Line: target, Col: ColAt(d.text.Line(target), goal)}
	}
	if !extend {
		d.anchor = d.cursor
	}
	d.goal, d.group = goal, groupNone
}

// prev is the position one grapheme before p (the previous line's end at a
// line start); p itself at the start of the text.
func (d *Doc) prev(p buffer.Pos) buffer.Pos {
	p = d.text.Clamp(p)
	if p.Col == 0 {
		if p.Line == 0 {
			return p
		}
		return buffer.Pos{Line: p.Line - 1, Col: len(d.text.Line(p.Line - 1))}
	}
	line := d.text.Line(p.Line)[:p.Col]
	last := 0
	for state, rest := -1, line; rest != ""; {
		var g string
		g, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		if rest == "" {
			last = len(line) - len(g)
		}
	}
	return buffer.Pos{Line: p.Line, Col: last}
}

// next is the position one grapheme after p (the next line's start at a
// line end); p itself at the end of the text.
func (d *Doc) next(p buffer.Pos) buffer.Pos {
	p = d.text.Clamp(p)
	line := d.text.Line(p.Line)
	if p.Col >= len(line) {
		if p.Line >= d.text.Lines()-1 {
			return p
		}
		return buffer.Pos{Line: p.Line + 1}
	}
	g, _, _, _ := uniseg.FirstGraphemeClusterInString(line[p.Col:], -1)
	return buffer.Pos{Line: p.Line, Col: p.Col + len(g)}
}

// WordAt is the byte range of the word in line at col: the run of word
// characters (letters, digits, underscore) touching col, else the run of
// whitespace there, else the one grapheme at col.
func WordAt(line string, col int) (from, to int) {
	col = min(max(col, 0), len(line))
	type seg struct {
		start, end int
		class      int
	}
	var segs []seg
	off := 0
	for state, rest := -1, line; rest != ""; {
		var g string
		g, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		c := classOf(g)
		if n := len(segs); n > 0 && c != 0 && segs[n-1].class == c {
			segs[n-1].end = off + len(g)
		} else {
			segs = append(segs, seg{off, off + len(g), c})
		}
		off += len(g)
	}
	for _, s := range segs {
		if col >= s.start && col < s.end {
			return s.start, s.end
		}
	}
	if n := len(segs); n > 0 && col == len(line) {
		return segs[n-1].start, segs[n-1].end // at the end: the last word
	}
	return col, col
}

// classOf groups graphemes for word selection: 1 word, 2 space, 0 other
// (each "other" grapheme is its own run).
func classOf(g string) int {
	r := []rune(g)[0]
	switch {
	case r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
		return 1
	case unicode.IsSpace(r):
		return 2
	}
	return 0
}

// DisplayCol is the display column of byte col in line: tabs to the next
// TabWidth stop, each grapheme its display width.
func DisplayCol(line string, col int) int {
	col = min(max(col, 0), len(line))
	w := 0
	for state, rest := -1, line[:col]; rest != ""; {
		var g string
		g, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		w = Advance(w, g)
	}
	return w
}

// ColAt is the byte column in line nearest display column dc without
// passing it (a wide character or tab spanning dc is not split).
func ColAt(line string, dc int) int {
	w, col := 0, 0
	for state, rest := -1, line; rest != ""; {
		var g string
		g, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		nw := Advance(w, g)
		if nw > dc {
			return col
		}
		w, col = nw, col+len(g)
	}
	return col
}

// Advance is the display column after grapheme g at column w: a tab goes to
// the next TabWidth stop; anything else adds its display width. Renderers
// use it so the caret and the drawn text agree.
func Advance(w int, g string) int {
	if g == "\t" {
		return w + TabWidth - w%TabWidth
	}
	return w + ansi.StringWidth(g)
}

// WordLeft moves to the start of the word before the cursor: back over
// separators (spaces, punctuation), then over the word — the macOS ⌥←. At
// a line start it goes to the previous line's end.
func (d *Doc) WordLeft(extend bool) { d.SetCursor(d.wordLeft(d.cursor), extend) }

// WordRight moves to the end of the word after the cursor: over
// separators, then over the word — the macOS ⌥→. At a line end it goes to
// the next line's start.
func (d *Doc) WordRight(extend bool) { d.SetCursor(d.wordRight(d.cursor), extend) }

// DeleteWordBackward deletes the selection, or from the cursor back to
// WordLeft's position (⌥⌫). ok is false when there is nothing to delete.
func (d *Doc) DeleteWordBackward() (Edit, bool) {
	if from, to, ok := d.Selection(); ok {
		return d.replace(from, to, "", groupNone), true
	}
	from := d.wordLeft(d.cursor)
	if from == d.cursor {
		return Edit{}, false
	}
	return d.replace(from, d.cursor, "", groupNone), true
}

// DeleteWordForward deletes the selection, or from the cursor to
// WordRight's position (⌥⌦).
func (d *Doc) DeleteWordForward() (Edit, bool) {
	if from, to, ok := d.Selection(); ok {
		return d.replace(from, to, "", groupNone), true
	}
	to := d.wordRight(d.cursor)
	if to == d.cursor {
		return Edit{}, false
	}
	return d.replace(d.cursor, to, "", groupNone), true
}

// DeleteToLineStart deletes the selection, or from the line start to the
// cursor (⌘⌫); at a line start it joins with the previous line.
func (d *Doc) DeleteToLineStart() (Edit, bool) {
	if from, to, ok := d.Selection(); ok {
		return d.replace(from, to, "", groupNone), true
	}
	if d.cursor.Col == 0 {
		return d.Backspace()
	}
	return d.replace(buffer.Pos{Line: d.cursor.Line}, d.cursor, "", groupNone), true
}

func (d *Doc) wordLeft(p buffer.Pos) buffer.Pos {
	p = d.text.Clamp(p)
	if p.Col == 0 {
		return d.prev(p)
	}
	segs := graphemes(d.text.Line(p.Line)[:p.Col])
	i := len(segs) - 1
	for i >= 0 && segs[i].class != classWord {
		i--
	}
	for i > 0 && segs[i-1].class == classWord {
		i--
	}
	if i < 0 {
		return buffer.Pos{Line: p.Line}
	}
	return buffer.Pos{Line: p.Line, Col: segs[i].start}
}

func (d *Doc) wordRight(p buffer.Pos) buffer.Pos {
	p = d.text.Clamp(p)
	line := d.text.Line(p.Line)
	if p.Col >= len(line) {
		return d.next(p)
	}
	segs := graphemes(line[p.Col:])
	i := 0
	for i < len(segs) && segs[i].class != classWord {
		i++
	}
	for i < len(segs) && segs[i].class == classWord {
		i++
	}
	if i == len(segs) {
		return buffer.Pos{Line: p.Line, Col: len(line)}
	}
	return buffer.Pos{Line: p.Line, Col: p.Col + segs[i].start}
}

const (
	classOther = 0
	classWord  = 1
	classSpace = 2
)

type grapheme struct{ start, class int }

// graphemes splits s into graphemes with their byte offsets and word classes.
func graphemes(s string) []grapheme {
	var out []grapheme
	off := 0
	for state, rest := -1, s; rest != ""; {
		var g string
		g, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		out = append(out, grapheme{off, classOf(g)})
		off += len(g)
	}
	return out
}
