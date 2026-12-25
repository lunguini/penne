// Package editor is the editing model: a document (text and history) and
// the operations a user performs on a view of it. It owns no UI state,
// no goroutines, and no key policy: the app decides which key does what.
package editor

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"github.com/lunguini/penne/internal/buffer"
)

// Sel is one selection: it runs from Anchor to Cursor and is empty (a plain
// cursor) when they are equal.
type Sel struct {
	Anchor, Cursor buffer.Pos
	goal           int // display column vertical moves aim for; -1: the cursor's own
}

// Range is the selection ordered: from <= to.
func (s Sel) Range() (from, to buffer.Pos) {
	if s.Cursor.Less(s.Anchor) {
		return s.Cursor, s.Anchor
	}
	return s.Anchor, s.Cursor
}

// Empty reports a plain cursor.
func (s Sel) Empty() bool { return s.Anchor == s.Cursor }

func caret(p buffer.Pos) Sel { return Sel{Anchor: p, Cursor: p, goal: -1} }

type selections struct {
	sels    []Sel
	primary int

	folds  []Fold   // sorted by start line, the widest at a line first
	hidden [][2]int // the lines the folds and collapsed ranges hide, merged and sorted
	// collapsed are ranges the app hides whole (see SetCollapsed).
	collapsed []Fold
	marks     []Mark // ranges that move with edits (SetMarks)
}

type docCore struct {
	tabs  Tabs // its tab stops (SetTabs)
	text  buffer.Text
	views map[int]*selections

	undo, redo []history
	group      group // the kind of the last edit, for coalescing undo steps
	version    uint64
	nextID     uint64 // version ids are never reused, so undo can restore one
	saved      uint64
	pending    *TextChange // since TakeChange

	columns Columns // long lines' display columns (columns.go)
}

// Doc is an open document. The zero Doc is not ready; use New. View 0 is the
// explicit unshown view used when a file has no pane.
type Doc struct {
	*docCore
}

// View is one pane's handle to a document. Its selections are private to
// this view; text and history are shared with every other view.
// Selections are sorted by position and never overlap. Movement and edits
// apply to every selection; movement with extend set keeps each anchor,
// without it each selection collapses.
type View struct {
	*docCore
	*selections
	viewID int
}

type state struct {
	text    buffer.Text
	version uint64
	viewID  int // view whose goal undo resets
}

type history struct {
	before      state
	after       state
	beforeViews map[int]selectionSnapshot
	afterViews  map[int]selectionSnapshot
	edits       []editTransform // nil: known by its lines only (ReplaceTextBy)
	hunks       Hunks
}

type selectionSnapshot struct {
	sels    []Sel
	primary int
}

type editTransform struct {
	from, to, end buffer.Pos
}

// group classifies edits so a run of typing is one undo step.
type group int

const (
	groupNone group = iota
	groupType
	groupDelete
	groupJoined // part of the edit before it (Also)
)

// Edit describes the lines an edit replaced: lines [From, To] of the old
// text became lines [From, From+Lines) of the new one. A multi-cursor edit
// reports the one range covering all of its changes. Apps use it to keep
// per-line data (highlight spans) aligned until they recompute it.
//
// The zero Edit (Lines 0) reports that nothing changed: a real edit always
// leaves at least one line.
type Edit struct {
	From, To, Lines int
}

// Delta is how many lines the edit added (negative: removed); a line
// after it moves by that many.
func (e Edit) Delta() int { return e.Lines - (e.To - e.From + 1) }

// UnshownView is the view ID kept for a document that no pane shows.
const UnshownView = 0

// New opens t with one unshown view at the start, clean.
func New(t buffer.Text) Doc {
	vs := &selections{sels: []Sel{caret(buffer.Pos{})}}
	c := &docCore{text: t, views: map[int]*selections{UnshownView: vs}, nextID: 1}
	return Doc{docCore: c}
}

// AddView gives id its own selection set, copied from from. It does nothing
// when id already has a view.
func (d *Doc) AddView(id, from int) {
	if d.docCore == nil {
		return
	}
	if _, ok := d.views[id]; ok || id == UnshownView {
		return
	}
	base := d.views[from]
	if base == nil {
		base = d.views[UnshownView]
	}
	d.views[id] = &selections{sels: append([]Sel(nil), base.sels...), primary: base.primary, folds: append([]Fold(nil), base.folds...)}
}

// CopyView replaces id's selections with a copy of from's.
func (d *Doc) CopyView(from, id int) {
	if d.docCore == nil || id == UnshownView {
		return
	}
	base := d.views[from]
	if base == nil {
		base = d.views[UnshownView]
	}
	sels, primary := append([]Sel(nil), base.sels...), base.primary
	target := d.views[id]
	if target == nil {
		target = &selections{}
		d.views[id] = target
	}
	target.sels, target.primary = sels, primary
	target.folds = append(target.folds[:0], base.folds...)
	target.normalizeFolds()
}

// DropView removes a pane's selections from the document.
func (d *Doc) DropView(id int) {
	if d.docCore != nil && id != UnshownView {
		delete(d.views, id)
	}
}

// HasView reports whether id has a selection set in this document.
func (d *Doc) HasView(id int) bool { return d.docCore != nil && d.views[id] != nil }

// View returns the handle for id, or nil when it has no selection set.
func (d *Doc) View(id int) *View {
	if d.docCore == nil {
		return nil
	}
	vs := d.views[id]
	if vs == nil {
		return nil
	}
	return &View{docCore: d.docCore, selections: vs, viewID: id}
}

// SelsForView returns a copy of id's selections and its primary index.
func (d *Doc) SelsForView(id int) ([]Sel, int) {
	if d.docCore == nil {
		return nil, 0
	}
	vs := d.views[id]
	if vs == nil {
		return nil, 0
	}
	return append([]Sel(nil), vs.sels...), vs.primary
}

// SetSelsForView sets an existing view's selections.
func (d *Doc) SetSelsForView(id int, sels []Sel, primary int) bool {
	v := d.View(id)
	if v == nil {
		return false
	}
	v.SetSels(sels, primary)
	return true
}

// FoldsForView is an existing view's folds.
func (d *Doc) FoldsForView(id int) []Fold {
	if d.docCore == nil || d.views[id] == nil {
		return nil
	}
	return append([]Fold(nil), d.views[id].folds...)
}

// SetFoldsForView folds an existing view, as SetFolds does.
func (d *Doc) SetFoldsForView(id int, folds []Fold) {
	if v := d.View(id); v != nil {
		v.SetFolds(folds)
	}
}

func (d *docCore) Text() buffer.Text { return d.text }
func (d *docCore) Valid() bool       { return d != nil }
func (d *docCore) Dirty() bool       { return d.version != d.saved }
func (d *docCore) CanUndo() bool     { return len(d.undo) > 0 }
func (d *docCore) CanRedo() bool     { return len(d.redo) > 0 }
func (d *docCore) Line(i int) string { return d.text.Line(i) }
func (d *docCore) Lines() int        { return d.text.Lines() }
func (d *docCore) Version() uint64   { return d.version }

// Cursor and Anchor are the primary selection's ends.
func (d *View) Cursor() buffer.Pos { return d.sels[d.primary].Cursor }
func (d *View) Anchor() buffer.Pos { return d.sels[d.primary].Anchor }

// Sels returns a copy of every selection, in text order, and the primary's
// index.
func (d *View) Sels() ([]Sel, int) { return append([]Sel(nil), d.sels...), d.primary }

// Multi reports more than one selection.
func (d *View) Multi() bool { return len(d.sels) > 1 }

// SetSels puts back selections taken with Sels (another view of the same
// text, say): clamped to the text as it is now, merged where they overlap.
// No selections leaves the current ones. The slice is copied.
func (d *View) SetSels(sels []Sel, primary int) {
	if len(sels) == 0 {
		return
	}
	d.sels = append([]Sel(nil), sels...)
	d.primary = min(max(primary, 0), len(sels)-1)
	d.normalize()
}

// MarkSaved records that version (a Version() value taken when the save
// began) is what the file on disk now holds; edits made during the save
// keep the doc dirty.
func (d *docCore) MarkSaved(version uint64) { d.saved = version }

// Checkpoint ends the current undo step: the next edit starts a new one.
// Call it when a pane becomes active or a save begins.
func (d *docCore) Checkpoint() { d.group = groupNone }

// ReplaceText replaces the whole text as one undoable edit.
func (d *Doc) ReplaceText(t buffer.Text) { d.ReplaceTextBy(t, HunksBetween(d.text, t)) }

// ReplaceTextBy is ReplaceText for a text that differs by hs (a diff of the
// two): every view's selections and folds stay on their lines.
func (d *Doc) ReplaceTextBy(t buffer.Text, hs Hunks) {
	before := d.snapshot(UnshownView)
	beforeViews := d.viewSnapshot()
	d.redo = nil
	d.group = groupNone
	d.text = t
	d.version, d.nextID = d.nextID, d.nextID+1
	for _, vs := range d.views {
		vs.moveSels(hs)
		vs.moveRanges(hs)
	}
	d.adjustViews(nil, -1) // within the new lines
	d.undo = append(d.undo, history{
		before: before, after: d.snapshot(UnshownView),
		beforeViews: beforeViews, afterViews: d.viewSnapshot(), hunks: hs,
	})
	d.changed(before.text, before.version, hs)
}

// Selection is the primary selection's range; ok is false when it is empty.
func (d *View) Selection() (from, to buffer.Pos, ok bool) {
	from, to = d.sels[d.primary].Range()
	return from, to, from != to
}

// SelectedText is the selected text of every non-empty selection, joined
// with "\n" in text order ("" when nothing is selected).
func (d *View) SelectedText() string { return strings.Join(d.SelectedTexts(), "\n") }

// SelectedTexts is each non-empty selection's text, in text order.
func (d *View) SelectedTexts() []string {
	var out []string
	for _, s := range d.sels {
		if !s.Empty() {
			from, to := s.Range()
			out = append(out, d.text.Slice(from, to))
		}
	}
	return out
}

// set replaces the selections with one.
func (d *View) set(s Sel) {
	s.Anchor, s.Cursor = d.text.Clamp(s.Anchor), d.text.Clamp(s.Cursor)
	d.sels, d.primary, d.group = []Sel{s}, 0, groupNone
}

// SetCursor leaves one selection, moved to p (clamped): extend keeps the
// primary's anchor, otherwise it is a plain cursor at p.
func (d *View) SetCursor(p buffer.Pos, extend bool) {
	s := caret(d.text.Clamp(p))
	if extend {
		s.Anchor = d.sels[d.primary].Anchor
	}
	d.set(s)
}

// Select leaves one selection, from anchor to cursor (both clamped).
func (d *View) Select(anchor, cursor buffer.Pos) {
	d.set(Sel{Anchor: anchor, Cursor: cursor, goal: -1})
}

// Collapse leaves only the primary selection, as it is.
func (d *View) Collapse() { d.set(d.sels[d.primary]) }

// SelectAll selects the whole text, cursor at the end.
func (d *View) SelectAll() {
	last := d.text.Lines() - 1
	d.Select(buffer.Pos{}, buffer.Pos{Line: last, Col: len(d.text.Line(last))})
}

// SelectWord leaves one selection: the word at p (see WordAt).
func (d *View) SelectWord(p buffer.Pos) {
	p = d.text.Clamp(p)
	from, to := WordAt(d.text.Line(p.Line), p.Col)
	d.Select(buffer.Pos{Line: p.Line, Col: from}, buffer.Pos{Line: p.Line, Col: to})
}

// SelectLine leaves one selection: line i including its line break (up to
// the next line's start), as a triple-click does.
func (d *View) SelectLine(i int) {
	i = min(max(i, 0), d.text.Lines()-1)
	end := buffer.Pos{Line: i + 1}
	if i == d.text.Lines()-1 {
		end = buffer.Pos{Line: i, Col: len(d.text.Line(i))}
	}
	d.Select(buffer.Pos{Line: i}, end)
}

// AddCursor toggles a cursor at p (⌥-click): it removes a selection that
// already contains p (when more than one is left), else adds a cursor there
// as the new primary.
func (d *View) AddCursor(p buffer.Pos) {
	p = d.text.Clamp(p)
	if len(d.sels) > 1 {
		for i, s := range d.sels {
			if from, to := s.Range(); !p.Less(from) && !to.Less(p) {
				d.sels = append(d.sels[:i], d.sels[i+1:]...)
				d.primary = min(d.primary, len(d.sels)-1)
				d.group = groupNone
				return
			}
		}
	}
	d.add(caret(p))
}

// add appends s as the new primary and normalizes.
func (d *View) add(s Sel) {
	d.sels = append(d.sels, s)
	d.primary = len(d.sels) - 1
	d.group = groupNone
	d.normalize()
}

// AddCursorVertical adds a cursor n lines from the primary (⌥⌘↓ / ⌥⌘↑),
// at its display column, as the new primary. ok is false past the text.
func (d *View) AddCursorVertical(n int) bool {
	return d.AddCursorVerticalBy(n,
		func(p buffer.Pos) int { return d.DisplayColAt(p.Line, p.Col) },
		func(line, x int) buffer.Pos { return buffer.Pos{Line: line, Col: d.ByteAtCol(line, x)} })
}

// AddCursorVerticalBy is AddCursorVertical in a view's columns, as
// VerticalBy takes them: x is p's column in the view, and to is the place
// on line nearest column x.
func (d *View) AddCursorVerticalBy(n int, x func(p buffer.Pos) int, to func(line, x int) buffer.Pos) bool {
	p := d.sels[d.primary]
	line := p.Cursor.Line + n
	if line < 0 || line >= d.text.Lines() {
		return false
	}
	goal := p.goal
	if goal < 0 {
		goal = x(p.Cursor)
	}
	s := caret(d.text.Clamp(to(line, goal)))
	s.goal = goal
	d.add(s)
	return true
}

// SelectNextMatch is ⌘D: with an empty primary selection it selects the
// word there; otherwise it adds a selection on the next occurrence of the
// primary's text after the last selection (wrapping around), as the new
// primary. ok is false when there is nothing new to add.
func (d *View) SelectNextMatch() bool {
	p := d.sels[d.primary]
	if p.Empty() {
		from, to := WordAt(d.text.Line(p.Cursor.Line), p.Cursor.Col)
		if from == to {
			return false
		}
		d.sels[d.primary] = Sel{Anchor: buffer.Pos{Line: p.Cursor.Line, Col: from}, Cursor: buffer.Pos{Line: p.Cursor.Line, Col: to}, goal: -1}
		d.group = groupNone
		d.normalize()
		return true
	}
	from, to := p.Range()
	needle := d.text.Slice(from, to)
	_, after := d.sels[len(d.sels)-1].Range()
	for _, start := range []buffer.Pos{after, {}} {
		mfrom, mto, ok := d.find(needle, start)
		if !ok {
			continue
		}
		taken := false
		for _, s := range d.sels {
			if f, _ := s.Range(); f == mfrom {
				taken = true
			}
		}
		if taken {
			return false // every occurrence is already selected
		}
		d.add(Sel{Anchor: mfrom, Cursor: mto, goal: -1})
		return true
	}
	return false
}

// find is the first occurrence of needle at or after start.
func (d *View) find(needle string, start buffer.Pos) (from, to buffer.Pos, ok bool) {
	if needle == "" {
		return from, to, false
	}
	parts := strings.Split(needle, "\n")
	for l := start.Line; l < d.text.Lines(); l++ {
		line := d.text.Line(l)
		col := 0
		if l == start.Line {
			col = min(start.Col, len(line))
		}
		for {
			i := strings.Index(line[col:], parts[0])
			if i < 0 {
				break
			}
			at := col + i
			if len(parts) == 1 {
				return buffer.Pos{Line: l, Col: at}, buffer.Pos{Line: l, Col: at + len(parts[0])}, true
			}
			if at+len(parts[0]) == len(line) && d.matchesFrom(parts[1:], l+1) {
				last := l + len(parts) - 1
				return buffer.Pos{Line: l, Col: at}, buffer.Pos{Line: last, Col: len(parts[len(parts)-1])}, true
			}
			col = at + 1
			if col > len(line) { // an empty first part (a needle starting with a line break) matched at the end
				break
			}
		}
	}
	return from, to, false
}

// matchesFrom reports whether lines from l on are parts: whole lines for
// all but the last part, which must be a prefix.
func (d *View) matchesFrom(parts []string, l int) bool {
	for i, part := range parts {
		if l+i >= d.text.Lines() {
			return false
		}
		line := d.text.Line(l + i)
		if i < len(parts)-1 && line != part || i == len(parts)-1 && !strings.HasPrefix(line, part) {
			return false
		}
	}
	return true
}

// normalize clamps, sorts, and merges the selections, keeping track of the
// primary. Selections that overlap merge; two cursors at one position merge.
func (d *View) normalize() {
	type tagged struct {
		Sel
		primary bool
	}
	ts := make([]tagged, len(d.sels))
	for i, s := range d.sels {
		s.Anchor, s.Cursor = d.text.Clamp(s.Anchor), d.text.Clamp(s.Cursor)
		ts[i] = tagged{s, i == d.primary}
	}
	sort.SliceStable(ts, func(i, j int) bool {
		fi, _ := ts[i].Range()
		fj, _ := ts[j].Range()
		return fi.Less(fj)
	})
	out := ts[:1]
	for _, t := range ts[1:] {
		last := &out[len(out)-1]
		lf, lt := last.Range()
		tf, tt := t.Range()
		if tf.Less(lt) || tf == lf {
			// Overlap: one selection spanning both, keeping the later one's
			// direction (forward when they disagree).
			end := lt
			if end.Less(tt) {
				end = tt
			}
			last.Sel = Sel{Anchor: lf, Cursor: end, goal: -1}
			last.primary = last.primary || t.primary
			continue
		}
		out = append(out, t)
	}
	d.sels = d.sels[:0]
	d.primary = 0
	for i, t := range out {
		d.sels = append(d.sels, t.Sel)
		if t.primary {
			d.primary = i
		}
	}
}

// move applies f to every selection: f returns the new cursor position for
// a selection; extend keeps each anchor. Goals reset.
func (d *View) move(extend bool, f func(s Sel) buffer.Pos) {
	for i, s := range d.sels {
		c := d.text.Clamp(f(s))
		d.sels[i].Cursor, d.sels[i].goal = c, -1
		if !extend {
			d.sels[i].Anchor = c
		}
	}
	d.group = groupNone
	d.normalize()
}

// change is one replacement in a multi-selection edit.
type change struct {
	from, to buffer.Pos
	s        string
	noop     bool // keep the selection's place, change nothing
	extra    bool // owns no selection (ReplaceEach's extra)
	back     int  // bytes the caret stays before the end of s
}

// apply performs one change per selection as a single undo step (g
// coalesces like a single edit) and leaves a cursor after each inserted
// text. Changes are applied bottom-up, so each one's positions are valid
// when it runs, and the cursors already placed below shift with it.
func (d *View) apply(cs []change, g group) Edit {
	return d.applyChanges(cs, g, false)
}

func (d *View) applyChanges(cs []change, g group, keepSelections bool) Edit {
	return d.applyPlaced(cs, g, keepSelections, nil)
}

// applyPlaced is applyChanges with place deciding, after the text changed
// and before the history's after-snapshot is taken, what the selections
// become: it gets the selections as they were before the edit, in Sels
// order, and returns one per selection (the primary keeps its index). Undo
// then restores the selections the user had, Redo the ones the operation
// chose. place nil uses the rules above.
func (d *View) applyPlaced(cs []change, g group, keepSelections bool, place func(before []Sel) []Sel) Edit {
	pushed := g == groupNone || g != d.group
	before := d.snapshot(d.viewID)
	beforeViews := d.viewSnapshot()

	for i := range cs {
		cs[i].from, cs[i].to = d.text.Clamp(cs[i].from), d.text.Clamp(cs[i].to)
		if cs[i].to.Less(cs[i].from) {
			cs[i].from, cs[i].to = cs[i].to, cs[i].from
		}
	}
	// Overlapping deletions (two cursors deleting into each other) merge.
	order := make([]int, len(cs))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return cs[order[a]].from.Less(cs[order[b]].from) })
	// Each change is compared with the last one still applied, so a third
	// change reaching into a merged pair merges too.
	live := -1
	for _, i := range order {
		cur := &cs[i]
		if cur.noop {
			continue
		}
		if live >= 0 && cur.from.Less(cs[live].to) {
			prev := &cs[live]
			if prev.to.Less(cur.to) {
				prev.to = cur.to
			}
			cur.from, cur.to, cur.noop = prev.from, prev.from, true
			continue
		}
		live = i
	}

	ends := make([]buffer.Pos, len(cs))
	edits := make([]editTransform, 0, len(cs))
	e := Edit{From: -1}
	delta := 0
	for k := len(order) - 1; k >= 0; k-- {
		i := order[k]
		c := cs[i]
		if c.noop {
			ends[i] = c.from
			continue
		}
		var end buffer.Pos
		d.text, end = d.text.Replace(c.from, c.to, c.s)
		edits = append(edits, editTransform{from: c.from, to: c.to, end: end})
		ends[i] = end
		for _, j := range order[k+1:] {
			ends[j] = shift(ends[j], c.to, end)
		}
		if e.From < 0 || c.from.Line < e.From {
			e.From = c.from.Line
		}
		e.To = max(e.To, c.to.Line)
		delta += strings.Count(c.s, "\n") - (c.to.Line - c.from.Line)
	}
	if e.From < 0 { // nothing changed: no history, selections as they were
		return Edit{}
	}
	d.redo = nil
	d.group = g
	e.Lines = e.To - e.From + 1 + delta
	d.version, d.nextID = d.nextID, d.nextID+1
	d.adjustViews(edits, d.viewID)
	d.adjustFolds(edits, false)
	hunks := hunksOf(edits, before.text, d.text)
	d.changed(before.text, before.version, hunks)
	if place != nil {
		if sels := place(beforeViews[d.viewID].sels); len(sels) > 0 {
			d.sels = sels
		}
	} else if keepSelections {
		for i := range d.sels {
			for _, e := range edits {
				d.sels[i].Anchor = transform(d.sels[i].Anchor, e)
				d.sels[i].Cursor = transform(d.sels[i].Cursor, e)
				d.sels[i].goal = -1
			}
		}
	} else {
		own := len(cs)
		for _, c := range cs {
			if c.extra {
				own--
			}
		}
		if own == len(d.sels) { // the extra changes come after the selections' own
			for i := range d.sels {
				d.sels[i] = caret(d.before(ends[i], cs[i].back))
			}
		} else { // not one change per selection (replace all): one cursor
			d.sels, d.primary = []Sel{caret(ends[order[0]])}, 0
		}
	}
	d.normalize()
	after := d.snapshot(d.viewID)
	afterViews := d.viewSnapshot()
	if pushed || len(d.undo) == 0 {
		d.undo = append(d.undo, history{
			before: before, after: after, beforeViews: beforeViews, afterViews: afterViews, edits: edits, hunks: hunks,
		})
	} else {
		last := &d.undo[len(d.undo)-1]
		last.after = after
		last.afterViews = afterViews
		last.edits = append(last.edits, edits...)
		last.hunks = last.hunks.Then(hunks)
	}
	return e
}

// shift moves p, a position at or after old end to (in the old text), to
// where it lands after a replacement ending at to now ends at end.
func shift(p, to, end buffer.Pos) buffer.Pos {
	switch {
	case p.Line > to.Line:
		p.Line += end.Line - to.Line
	case p.Line == to.Line && !p.Less(to):
		p.Line, p.Col = end.Line, end.Col+p.Col-to.Col
	}
	return p
}

func transform(p buffer.Pos, edit editTransform) buffer.Pos {
	if p.Less(edit.from) {
		return p
	}
	if edit.from != edit.to && p.Less(edit.to) {
		return edit.end
	}
	return shift(p, edit.to, edit.end)
}

func (d *docCore) adjustViews(edits []editTransform, except int) {
	for id, vs := range d.views {
		if id == except {
			continue
		}
		for _, e := range edits {
			for j := range vs.sels {
				vs.sels[j].Anchor = transform(vs.sels[j].Anchor, e)
				vs.sels[j].Cursor = transform(vs.sels[j].Cursor, e)
				vs.sels[j].goal = -1
			}
		}
		view := View{docCore: d, selections: vs, viewID: id}
		view.normalize()
	}
}

func (d *docCore) viewSnapshot() map[int]selectionSnapshot {
	views := make(map[int]selectionSnapshot, len(d.views))
	for id, view := range d.views {
		views[id] = selectionSnapshot{sels: append([]Sel(nil), view.sels...), primary: view.primary}
	}
	return views
}

func sameSelections(a, b selectionSnapshot) bool {
	if a.primary != b.primary || len(a.sels) != len(b.sels) {
		return false
	}
	for i := range a.sels {
		// Goals are movement state that restore resets, not selection
		// identity: they must not keep a view from its snapshot.
		if a.sels[i].Anchor != b.sels[i].Anchor || a.sels[i].Cursor != b.sels[i].Cursor {
			return false
		}
	}
	return true
}

// restoreViews gives the views still as expected target's selections, and
// moves the others' through edits (undone when reverse), or by hunks for a
// step known by its lines only.
func (d *docCore) restoreViews(target, expected map[int]selectionSnapshot, edits []editTransform, reverse bool, hunks Hunks) {
	for id, view := range d.views {
		current := selectionSnapshot{sels: append([]Sel(nil), view.sels...), primary: view.primary}
		if after, ok := expected[id]; ok && sameSelections(current, after) {
			if before, ok := target[id]; ok {
				view.sels, view.primary = append([]Sel(nil), before.sels...), before.primary
				continue
			}
		}
		if edits == nil {
			view.moveSels(hunks)
		}
		if reverse {
			for i := len(edits) - 1; i >= 0; i-- {
				e := edits[i]
				inverse := editTransform{from: e.from, to: e.end, end: e.to}
				for j := range view.sels {
					view.sels[j].Anchor = transform(view.sels[j].Anchor, inverse)
					view.sels[j].Cursor = transform(view.sels[j].Cursor, inverse)
					view.sels[j].goal = -1
				}
			}
		} else {
			for _, e := range edits {
				for j := range view.sels {
					view.sels[j].Anchor = transform(view.sels[j].Anchor, e)
					view.sels[j].Cursor = transform(view.sels[j].Cursor, e)
					view.sels[j].goal = -1
				}
			}
		}
		tmp := View{docCore: d, selections: view, viewID: id}
		tmp.normalize()
	}
}

// each builds one change per selection with f; ok is false when every
// change is a no-op.
func (d *View) each(f func(s Sel) change) ([]change, bool) {
	cs := make([]change, len(d.sels))
	any := false
	for i, s := range d.sels {
		cs[i] = f(s)
		if !cs[i].noop && (cs[i].from != cs[i].to || cs[i].s != "") {
			any = true
		} else {
			cs[i].noop = true
			cs[i].from, cs[i].to = s.Cursor, s.Cursor
		}
	}
	return cs, any
}

// Insert types s at every selection, replacing it ("\r\n" and "\r" become
// "\n"). When s has as many lines as there are selections, each gets its
// own line (multi-cursor paste). Runs of single-grapheme typing coalesce
// into one undo step (a run that began by typing over a selection
// included); a paste is its own.
func (d *View) Insert(s string) Edit {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	parts := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	split := len(d.sels) > 1 && len(parts) == len(d.sels)
	g := groupType
	replacing := false
	for _, sel := range d.sels {
		replacing = replacing || !sel.Empty()
	}
	switch {
	case strings.Contains(s, "\n") || uniseg.GraphemeClusterCount(s) > 1:
		g = groupNone // a paste is its own step
	case replacing:
		// Typing over a selection starts a new typing run that the next
		// keystrokes join: one undo restores the selection.
		d.group = groupNone
	}
	i := 0
	cs, _ := d.each(func(sel Sel) change {
		from, to := sel.Range()
		text := s
		if split {
			text = parts[i]
		}
		i++
		return change{from: from, to: to, s: text}
	})
	return d.apply(cs, g)
}

// Replacement replaces [From, To) with Text. The caret that follows it
// stays Back bytes before the end of Text (0: after it), as between the
// brackets of a pair typed together.
type Replacement struct {
	From, To buffer.Pos
	Text     string
	Back     int
}

// ReplaceEach applies own, one replacement per selection in Sels order
// (an empty one, From == To and no Text, leaves its selection a caret
// where it is), then extra, which belong to no selection, as one undo
// step. Each selection becomes a caret after its own replacement's text.
// A completion accepted at every cursor, with an import added, is one.
func (d *View) ReplaceEach(own, extra []Replacement) Edit {
	if len(own) != len(d.sels) {
		panic("editor: ReplaceEach needs one replacement per selection")
	}
	i := 0
	cs, _ := d.each(func(Sel) change {
		r := own[i]
		i++
		return change{from: r.From, to: r.To, s: r.Text, back: r.Back}
	})
	for _, r := range extra {
		if r.From != r.To || r.Text != "" {
			cs = append(cs, change{from: r.From, to: r.To, s: r.Text, extra: true})
		}
	}
	return d.apply(cs, groupNone)
}

// TypeEach is ReplaceEach for typing: the replacements join the run of
// typing that came before, as Insert's do, so a pair typed together and
// what is typed inside it are one undo step.
func (d *View) TypeEach(own []Replacement) Edit {
	if len(own) != len(d.sels) {
		panic("editor: TypeEach needs one replacement per selection")
	}
	replacing := false
	for _, sel := range d.sels {
		replacing = replacing || !sel.Empty()
	}
	if replacing {
		d.group = groupNone // typing over a selection starts a run
	}
	i := 0
	cs, _ := d.each(func(Sel) change {
		r := own[i]
		i++
		return change{from: r.From, to: r.To, s: r.Text, back: r.Back}
	})
	return d.apply(cs, groupType)
}

// Also replaces [from, to) with text as part of the edit just made: one
// undo step takes both back. Carets stay on their text.
func (d *View) Also(from, to buffer.Pos, text string) Edit {
	g := d.group
	d.group = groupJoined
	e := d.applyChanges([]change{{from: from, to: to, s: text}}, groupJoined, true)
	d.group = g
	return e
}

// before is the position n bytes before p in the text, where the n bytes
// are text just inserted before p (so a line break is one byte).
func (d *View) before(p buffer.Pos, n int) buffer.Pos {
	for n > 0 {
		if p.Col >= n {
			p.Col -= n
			break
		}
		n -= p.Col + 1 // the line break before this line
		if p.Line == 0 {
			return buffer.Pos{}
		}
		p.Line--
		p.Col = len(d.text.Line(p.Line))
	}
	return p
}

// InsertSpacesTo replaces each selection with spaces up to the next
// multiple of width columns from where it starts (a soft tab), so cursors
// at different columns each line up.
func (d *View) InsertSpacesTo(width int) Edit {
	cs, _ := d.each(func(sel Sel) change {
		from, to := sel.Range()
		col := d.DisplayColAt(from.Line, from.Col)
		return change{from: from, to: to, s: strings.Repeat(" ", width-col%width)}
	})
	return d.apply(cs, groupType)
}

// Newline replaces each selection with a line break and indents the new
// line like the line it starts from (its leading spaces and tabs, up to the
// break).
func (d *View) Newline() Edit {
	cs, _ := d.each(func(sel Sel) change {
		from, to := sel.Range()
		return change{from: from, to: to, s: "\n" + Indent(d.text.Line(from.Line), from.Col)}
	})
	return d.apply(cs, groupNone)
}

// IndentEnd is the byte column where line's indentation ends: of its first
// character that is not a space or tab (its end when it is all blank).
func IndentEnd(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }

// Indent is the indentation a line break at col of line carries to the
// new line: line's leading spaces and tabs, up to col.
func Indent(line string, col int) string {
	indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	return indent[:min(len(indent), col)]
}

// deleteWith deletes every non-empty selection, and for each empty one the
// range from reach(cursor) to the cursor (either order). ok is false when
// nothing would change.
func (d *View) deleteWith(g group, reach func(p buffer.Pos) buffer.Pos) (Edit, bool) {
	return d.deleteSpans(g, func(p buffer.Pos) (from, to buffer.Pos) { return reach(p), p })
}

// deleteSpans is deleteWith with span giving each empty selection's range.
func (d *View) deleteSpans(g group, span func(p buffer.Pos) (from, to buffer.Pos)) (Edit, bool) {
	anySel := false
	for _, s := range d.sels {
		anySel = anySel || !s.Empty()
	}
	if anySel {
		g = groupNone
	}
	cs, ok := d.each(func(sel Sel) change {
		if !sel.Empty() {
			from, to := sel.Range()
			return change{from: from, to: to}
		}
		from, to := span(sel.Cursor)
		return change{from: from, to: to}
	})
	if !ok {
		return Edit{}, false
	}
	return d.apply(cs, g), true
}

// BackspaceSpans is Backspace, except that at a cursor where span says ok
// the range it gives goes instead of the grapheme before it: a pair of
// brackets with nothing between them, as Backspace between them takes both.
func (d *View) BackspaceSpans(span func(p buffer.Pos) (from, to buffer.Pos, ok bool)) (Edit, bool) {
	return d.deleteSpans(groupDelete, func(p buffer.Pos) (buffer.Pos, buffer.Pos) {
		if from, to, ok := span(p); ok {
			return from, to
		}
		return d.prev(p), p
	})
}

// Backspace deletes each selection, or the grapheme before each cursor
// (joining with the previous line at a line start).
func (d *View) Backspace() (Edit, bool) { return d.deleteWith(groupDelete, d.prev) }

// Delete deletes each selection, or the grapheme after each cursor
// (joining with the next line at a line end).
func (d *View) Delete() (Edit, bool) { return d.deleteWith(groupDelete, d.next) }

// DeleteWordBackward deletes each selection, or back to WordLeft (⌥⌫).
func (d *View) DeleteWordBackward() (Edit, bool) { return d.deleteWith(groupNone, d.wordLeft) }

// DeleteWordForward deletes each selection, or up to WordRight (⌥⌦).
func (d *View) DeleteWordForward() (Edit, bool) { return d.deleteWith(groupNone, d.wordRight) }

// DeleteToLineStart deletes each selection, or from the line start to the
// cursor (⌘⌫); at a line start it joins with the previous line.
func (d *View) DeleteToLineStart() (Edit, bool) {
	return d.deleteWith(groupNone, func(p buffer.Pos) buffer.Pos {
		if p.Col == 0 {
			return d.prev(p)
		}
		return buffer.Pos{Line: p.Line}
	})
}

// DeleteToLineEnd deletes each selection, or from the cursor to the line
// end; at a line end it joins with the next line.
func (d *View) DeleteToLineEnd() (Edit, bool) {
	return d.deleteWith(groupNone, func(p buffer.Pos) buffer.Pos {
		line := d.text.Line(p.Line)
		if p.Col >= len(line) {
			return d.next(p)
		}
		return buffer.Pos{Line: p.Line, Col: len(line)}
	})
}

// Cut deletes the non-empty selections and returns their text joined with
// "\n"; ok is false (and nothing changes) when nothing is selected.
func (d *View) Cut() (text string, e Edit, ok bool) {
	texts := d.SelectedTexts()
	if len(texts) == 0 {
		return "", Edit{}, false
	}
	cs, _ := d.each(func(sel Sel) change {
		if sel.Empty() {
			return change{noop: true}
		}
		from, to := sel.Range()
		return change{from: from, to: to}
	})
	return strings.Join(texts, "\n"), d.apply(cs, groupNone), true
}

// Undo restores the state before the last undo step, selections included;
// ok is false when there is none.
func (d *View) Undo() bool {
	return d.applyHistory(true)
}

// Redo re-applies the last undone step; ok is false when there is none.
func (d *View) Redo() bool {
	return d.applyHistory(false)
}

// applyHistory moves one step between the undo and redo stacks.
func (d *View) applyHistory(undo bool) bool {
	from, to := &d.undo, &d.redo
	if !undo {
		from, to = &d.redo, &d.undo
	}
	if len(*from) == 0 {
		return false
	}

	i := len(*from) - 1
	h := (*from)[i]
	before, hunks := h.before, h.hunks.Inverse()
	beforeViews, afterViews := h.beforeViews, h.afterViews
	if !undo {
		before, hunks = h.after, h.hunks
		beforeViews, afterViews = afterViews, beforeViews
	}
	d.changed(d.text, d.version, hunks)
	d.text = before.text
	d.restoreViews(beforeViews, afterViews, h.edits, undo, hunks)
	if h.edits == nil {
		for _, vs := range d.views {
			vs.moveRanges(hunks)
		}
	} else {
		d.adjustFolds(h.edits, undo)
	}
	d.restore(before)
	*to = append(*to, h)
	*from = (*from)[:i]
	return true
}

func (d *docCore) snapshot(viewID int) state {
	return state{text: d.text, version: d.version, viewID: viewID}
}

func (d *docCore) restore(s state) {
	d.text, d.version = s.text, s.version
	if view := d.views[s.viewID]; view != nil {
		for i := range view.sels {
			view.sels[i].goal = -1
		}
	}
	d.group = groupNone
}

// Left and Right move each selection one grapheme, across line ends.
// Without extend, a non-empty selection collapses to its start (Left) or
// end (Right) instead.
func (d *View) Left(extend bool) {
	d.move(extend, func(s Sel) buffer.Pos {
		if from, _ := s.Range(); !s.Empty() && !extend {
			return from
		}
		return d.prev(s.Cursor)
	})
}

func (d *View) Right(extend bool) {
	d.move(extend, func(s Sel) buffer.Pos {
		if _, to := s.Range(); !s.Empty() && !extend {
			return to
		}
		return d.next(s.Cursor)
	})
}

// Home moves each cursor to the first non-blank character of its line, or
// to the line start when already there (the usual editor toggle). End moves
// to the line end.
func (d *View) Home(extend bool) {
	d.move(extend, func(s Sel) buffer.Pos {
		line := d.text.Line(s.Cursor.Line)
		first := len(line) - len(strings.TrimLeft(line, " \t"))
		if s.Cursor.Col == first {
			first = 0
		}
		return buffer.Pos{Line: s.Cursor.Line, Col: first}
	})
}

func (d *View) End(extend bool) {
	d.move(extend, func(s Sel) buffer.Pos {
		return buffer.Pos{Line: s.Cursor.Line, Col: len(d.text.Line(s.Cursor.Line))}
	})
}

// WordLeft moves each cursor to the start of the word before it: back over
// separators (spaces, punctuation), then over the word — the macOS ⌥←. At
// a line start it goes to the previous line's end.
func (d *View) WordLeft(extend bool) {
	d.move(extend, func(s Sel) buffer.Pos { return d.wordLeft(s.Cursor) })
}

// WordRight moves each cursor to the end of the word after it: over
// separators, then over the word — the macOS ⌥→. At a line end it goes to
// the next line's start.
func (d *View) WordRight(extend bool) {
	d.move(extend, func(s Sel) buffer.Pos { return d.wordRight(s.Cursor) })
}

// Vertical moves each cursor n lines down (negative: up), keeping the
// display column its first vertical move started from. Past the first or
// last line it goes to that line's start or end.
func (d *View) Vertical(n int, extend bool) {
	d.VerticalBy(n, extend,
		func(p buffer.Pos) int { return d.DisplayColAt(p.Line, p.Col) },
		func(p buffer.Pos, n, x int) buffer.Pos {
			target := p.Line + n
			switch {
			case target < 0:
				return buffer.Pos{}
			case target >= d.text.Lines():
				last := d.text.Lines() - 1
				return buffer.Pos{Line: last, Col: len(d.text.Line(last))}
			}
			return buffer.Pos{Line: target, Col: d.ByteAtCol(target, x)}
		})
}

// VerticalBy moves each cursor n rows of a view down (negative: up),
// keeping the column its first vertical move started from: x is p's
// column in the view, and to is the place n rows from p nearest column x.
func (d *View) VerticalBy(n int, extend bool, x func(p buffer.Pos) int, to func(p buffer.Pos, n, x int) buffer.Pos) {
	for i := range d.sels {
		s := &d.sels[i]
		goal := s.goal
		if goal < 0 {
			goal = x(s.Cursor)
		}
		s.Cursor = d.text.Clamp(to(s.Cursor, n, goal))
		if !extend {
			s.Anchor = s.Cursor
		}
		s.goal = goal
	}
	d.group = groupNone
	d.normalize() // keeps each unmerged selection's goal
}

// Move moves each cursor to to(cursor); extend keeps each anchor. Goals
// reset.
func (d *View) Move(extend bool, to func(p buffer.Pos) buffer.Pos) {
	d.move(extend, func(s Sel) buffer.Pos { return to(s.Cursor) })
}

// prev is the position one grapheme before p (the previous line's end at a
// line start); p itself at the start of the text.
func (d *View) prev(p buffer.Pos) buffer.Pos {
	p = d.text.Clamp(p)
	if p.Col == 0 {
		if p.Line == 0 {
			return p
		}
		return buffer.Pos{Line: p.Line - 1, Col: len(d.text.Line(p.Line - 1))}
	}
	segs := graphemes(d.text.Line(p.Line)[:p.Col])
	return buffer.Pos{Line: p.Line, Col: segs[len(segs)-1].start}
}

// next is the position one grapheme after p (the next line's start at a
// line end); p itself at the end of the text.
func (d *View) next(p buffer.Pos) buffer.Pos {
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

func (d *View) wordLeft(p buffer.Pos) buffer.Pos {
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

func (d *View) wordRight(p buffer.Pos) buffer.Pos {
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

// WordAt is the byte range of the word in line at col: the run of word
// characters (letters, digits, underscore) touching col, else the run of
// whitespace there, else the one grapheme at col.
func WordAt(line string, col int) (from, to int) {
	col = min(max(col, 0), len(line))
	type run struct{ start, class int }
	var runs []run
	for _, g := range graphemes(line) {
		if n := len(runs); n > 0 && g.class != classOther && runs[n-1].class == g.class {
			continue
		}
		runs = append(runs, run(g))
	}
	for i, r := range runs {
		end := len(line)
		if i+1 < len(runs) {
			end = runs[i+1].start
		}
		if col >= r.start && col < end {
			return r.start, end
		}
	}
	if n := len(runs); n > 0 && col == len(line) {
		return runs[n-1].start, len(line) // at the end: the last word
	}
	return col, col
}

const (
	classOther = 0
	classWord  = 1
	classSpace = 2
)

// classOf groups graphemes for word movement and selection.
func classOf(g string) int {
	r, _ := utf8.DecodeRuneInString(g)
	switch {
	case buffer.WordRune(r):
		return classWord
	case unicode.IsSpace(r):
		return classSpace
	}
	return classOther
}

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

// asciiWidth is s's display width when it is printable ASCII and tabs only,
// where every byte is a grapheme: long lines are mostly that.
func (t Tabs) asciiWidth(s string) (w int, ok bool) {
	for i := range len(s) {
		switch c := s[i]; {
		case c == '\t':
			w = t.Advance(w, "\t")
		case c >= ' ' && c < 0x7f:
			w++
		default:
			return 0, false
		}
	}
	return w, true
}

// Tabs is the document's tab stops.
func (d *docCore) Tabs() Tabs { return d.tabs }

// SetTabs sets the document's tab stops.
func (d *docCore) SetTabs(t Tabs) { d.tabs = t }

// DisplayCol is the display column of byte col in line: tabs to the next
// stop, each grapheme its display width.
func (t Tabs) DisplayCol(line string, col int) int {
	col = min(max(col, 0), len(line))
	if w, ok := t.asciiWidth(line[:col]); ok {
		return w
	}
	w := 0
	for state, rest := -1, line[:col]; rest != ""; {
		var g string
		g, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		w = t.Advance(w, g)
	}
	return w
}

// ColAt is the byte column in line nearest display column dc without
// passing it (a wide character or tab spanning dc is not split).
func (t Tabs) ColAt(line string, dc int) int {
	w, col := 0, 0
	for state, rest := -1, line; rest != ""; {
		var g string
		g, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		nw := t.Advance(w, g)
		if nw > dc {
			return col
		}
		w, col = nw, col+len(g)
	}
	return col
}

// Advance is the display column after grapheme g at column w: a tab goes to
// the next stop; anything else adds its display width. Renderers use it so
// the caret and the drawn text agree.
func (t Tabs) Advance(w int, g string) int {
	if g == "\t" {
		tw := t.Width()
		return w + tw - w%tw
	}
	return w + ansi.StringWidth(g)
}

// EditBetween is the Edit that turns a into b (for an undo or redo, which
// swap whole versions). ok is false when they are equal. Both line ranges
// are widened to at least one line, keeping the zero Edit for "nothing".
func EditBetween(a, b buffer.Text) (e Edit, ok bool) {
	from, aEnd, bEnd, same := buffer.Diff(a, b)
	if same {
		return Edit{}, false
	}
	if aEnd == from || bEnd == from {
		if from > 0 {
			from--
		} else {
			aEnd, bEnd = aEnd+1, bEnd+1
		}
	}
	return Edit{From: from, To: aEnd - 1, Lines: bEnd - from}, true
}

// ForgetHistory leaves nothing to undo or redo; the text stays.
func (d *Doc) ForgetHistory() {
	if d.docCore != nil {
		d.undo, d.redo, d.group = nil, nil, groupNone
	}
}

// SeedHistory gives a document with nothing to undo (redo: to redo) the
// step it would have, had a change made to its file while it was not open
// been made in it: other is the text on the step's other side. The text,
// its version and whether it is saved stay as they are; ok is false when
// the document has steps of its own that way.
func (d *Doc) SeedHistory(other buffer.Text, redo bool) bool {
	if d.docCore == nil || !redo && len(d.undo) > 0 || redo && len(d.redo) > 0 {
		return false
	}
	now := d.snapshot(UnshownView)
	then := state{text: other, version: d.nextID, viewID: UnshownView}
	d.nextID++
	d.group = groupNone
	if redo {
		d.redo = append(d.redo, history{before: now, after: then})
	} else {
		d.undo = append(d.undo, history{before: then, after: now})
	}
	return true
}
