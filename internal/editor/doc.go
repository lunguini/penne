// Package editor is the editing model: a document (text plus cursor and
// history) and the operations a user performs on it. It owns no UI state,
// no goroutines, and no key policy: the app decides which key does what.
package editor

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"github.com/lunguini/penne/internal/buffer"
)

// TabWidth is the distance between tab stops, in display cells.
const TabWidth = 4

// Doc is an open document. The zero Doc is not ready; use New.
type Doc struct {
	text   buffer.Text
	cursor buffer.Pos
	goal   int // display column vertical moves aim for; -1: the cursor's own

	undo, redo []state
	group      group // the kind of the last edit, for coalescing undo steps
	version    uint64
	nextID     uint64 // version ids are never reused, so undo can restore one
	saved      uint64
}

type state struct {
	text    buffer.Text
	cursor  buffer.Pos
	version uint64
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

func (d *Doc) Text() buffer.Text      { return d.text }
func (d *Doc) Cursor() buffer.Pos     { return d.cursor }
func (d *Doc) Dirty() bool            { return d.version != d.saved }
func (d *Doc) CanUndo() bool          { return len(d.undo) > 0 }
func (d *Doc) CanRedo() bool          { return len(d.redo) > 0 }
func (d *Doc) Line(i int) string      { return d.text.Line(i) }
func (d *Doc) Lines() int             { return d.text.Lines() }
func (d *Doc) Version() uint64        { return d.version }
func (d *Doc) SetCursor(p buffer.Pos) { d.cursor, d.goal, d.group = d.text.Clamp(p), -1, groupNone }

// MarkSaved records that version (a Version() value taken when the save
// began) is what the file on disk now holds; edits made during the save
// keep the doc dirty.
func (d *Doc) MarkSaved(version uint64) { d.saved = version }

// Checkpoint ends the current undo step: the next edit starts a new one.
// Call it when a save begins, so undo can return to exactly the saved text.
func (d *Doc) Checkpoint() { d.group = groupNone }

// replace applies one edit and records history. g coalesces: an edit of the
// same non-none group as the previous one joins its undo step.
func (d *Doc) replace(from, to buffer.Pos, s string, g group) Edit {
	from, to = d.text.Clamp(from), d.text.Clamp(to)
	if to.Less(from) {
		from, to = to, from
	}
	if g == groupNone || g != d.group {
		d.undo = append(d.undo, state{d.text, d.cursor, d.version})
	}
	d.redo = nil
	d.group = g
	d.text, d.cursor = d.text.Replace(from, to, s)
	d.version, d.nextID = d.nextID, d.nextID+1
	d.goal = -1
	return Edit{From: from.Line, To: to.Line, Lines: strings.Count(s, "\n") + 1}
}

// Insert types s at the cursor ("\r\n" and "\r" become "\n"). Runs of
// single-line typing coalesce into one undo step; a paste is its own.
func (d *Doc) Insert(s string) Edit {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	g := groupType
	if strings.Contains(s, "\n") || uniseg.GraphemeClusterCount(s) > 1 {
		g = groupNone
	}
	return d.replace(d.cursor, d.cursor, s, g)
}

// Newline splits the line at the cursor and indents the new line like the
// current one (its leading spaces and tabs, up to the cursor).
func (d *Doc) Newline() Edit {
	line := d.text.Line(d.cursor.Line)
	indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	if len(indent) > d.cursor.Col {
		indent = indent[:d.cursor.Col]
	}
	return d.replace(d.cursor, d.cursor, "\n"+indent, groupNone)
}

// Backspace deletes the grapheme before the cursor, joining with the
// previous line at a line start. ok is false at the start of the text.
func (d *Doc) Backspace() (Edit, bool) {
	from := d.prev(d.cursor)
	if from == d.cursor {
		return Edit{}, false
	}
	return d.replace(from, d.cursor, "", groupDelete), true
}

// Delete deletes the grapheme after the cursor, joining with the next line
// at a line end. ok is false at the end of the text.
func (d *Doc) Delete() (Edit, bool) {
	to := d.next(d.cursor)
	if to == d.cursor {
		return Edit{}, false
	}
	return d.replace(d.cursor, to, "", groupDelete), true
}

// Undo restores the state before the last undo step; ok is false when
// there is none.
func (d *Doc) Undo() bool {
	if len(d.undo) == 0 {
		return false
	}
	d.redo = append(d.redo, state{d.text, d.cursor, d.version})
	s := d.undo[len(d.undo)-1]
	d.undo = d.undo[:len(d.undo)-1]
	d.text, d.cursor, d.version, d.goal, d.group = s.text, s.cursor, s.version, -1, groupNone
	return true
}

// Redo re-applies the last undone step; ok is false when there is none.
func (d *Doc) Redo() bool {
	if len(d.redo) == 0 {
		return false
	}
	d.undo = append(d.undo, state{d.text, d.cursor, d.version})
	s := d.redo[len(d.redo)-1]
	d.redo = d.redo[:len(d.redo)-1]
	d.text, d.cursor, d.version, d.goal, d.group = s.text, s.cursor, s.version, -1, groupNone
	return true
}

// Left and Right move one grapheme, across line ends.
func (d *Doc) Left()  { d.SetCursor(d.prev(d.cursor)) }
func (d *Doc) Right() { d.SetCursor(d.next(d.cursor)) }

// Home moves to the first non-blank character of the line, or to the line
// start when already there (the usual editor toggle). End moves to the end.
func (d *Doc) Home() {
	line := d.text.Line(d.cursor.Line)
	first := len(line) - len(strings.TrimLeft(line, " \t"))
	col := first
	if d.cursor.Col == first {
		col = 0
	}
	d.SetCursor(buffer.Pos{Line: d.cursor.Line, Col: col})
}

func (d *Doc) End() {
	d.SetCursor(buffer.Pos{Line: d.cursor.Line, Col: len(d.text.Line(d.cursor.Line))})
}

// Vertical moves n lines down (negative: up), keeping the display column
// the first vertical move started from. Past the first or last line it
// goes to that line's start or end.
func (d *Doc) Vertical(n int) {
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

// DisplayCol is the display column of byte col in line: tabs to the next
// TabWidth stop, each grapheme its display width.
func DisplayCol(line string, col int) int {
	col = min(max(col, 0), len(line))
	w := 0
	for state, rest := -1, line[:col]; rest != ""; {
		var g string
		g, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		w = advance(w, g)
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
		nw := advance(w, g)
		if nw > dc {
			return col
		}
		w, col = nw, col+len(g)
	}
	return col
}

func advance(w int, g string) int {
	if g == "\t" {
		return w + TabWidth - w%TabWidth
	}
	return w + ansi.StringWidth(g)
}
