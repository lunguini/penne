package app

import (
	"context"
	"errors"
	"image/color"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/vcs"
)

// Change markers: the gutter's last cell, beside the code, shows which
// lines of the buffer differ from HEAD's: a line on added ones, a broken
// line on changed ones, a dash where lines were deleted. HEAD's text is
// read, and compared, off the loop: for a file that comes to show, after a
// save, a reload from disk or a move of HEAD. While typing, the changes
// move with each edit at once (changeMarks.follow) and a comparison after a
// pause settles them. A press on a marker opens its popover (changepeek.go).

const (
	// changePause is how long after an edit the buffer is compared again.
	changePause = 300 * time.Millisecond

	idMarkPrefix = "mark." // a marker's place in the gutter, by the change's index
)

// lineChange is one change of a file: lines [a0, a1) of HEAD's became
// lines [b0, b1) of the buffer. One of the two may be empty.
type lineChange struct{ a0, a1, b0, b1 int }

func (c lineChange) deleted() bool { return c.b0 == c.b1 }
func (c lineChange) added() bool   { return c.a0 == c.a1 }

// line is the first of n lines marked: a deletion's is the line after it,
// or the last line for one at the end.
func (c lineChange) line(n int) int { return max(min(c.b0, n-1), 0) }

// last is the last line marked.
func (c lineChange) last(n int) int { return max(c.b1-1, c.line(n)) }

// name says what the change did, and where, for a tooltip and VoiceOver.
func (c lineChange) name(n int) string {
	switch {
	case c.deleted():
		k := c.a1 - c.a0
		return strconv.Itoa(k) + " " + pluralWord(k, "line", "lines") + " deleted here"
	case c.added():
		return "Added " + linesName(c.line(n), c.b1-c.b0)
	}
	return "Changed " + linesName(c.line(n), c.b1-c.b0)
}

// changeMarks are an open file's changes since HEAD, as one window has it.
type changeMarks struct {
	asked bool     // HEAD's text was asked for (or landed) since it last moved
	known bool     // it landed
	why   string   // why nothing is marked, when nothing can be ("" : it can)
	base  []string // HEAD's lines

	changes []lineChange // in order, of text
	text    buffer.Text
	version uint64 // the document's version text is

	due  bool  // the text changed since they were compared
	wait pause // for the typing to stop
}

// at is the change marked on line of n lines, -1 for none.
func (m *changeMarks) at(line, n int) int { return m.within(line, line, n) }

// within is the first change marked on lines from to to, -1 for none.
func (m *changeMarks) within(from, to, n int) int {
	i := sort.Search(len(m.changes), func(i int) bool { return m.changes[i].last(n) >= from })
	if i < len(m.changes) && m.changes[i].line(n) <= to {
		return i
	}
	return -1
}

// follow moves the changes with what became of the text they are of, which
// is now text at version; a comparison is due then.
func (m *changeMarks) follow(c editor.TextChange, text buffer.Text, version uint64) {
	if !m.known || m.why != "" || m.version != c.Version {
		return // followChanges looks for itself
	}
	if len(c.Hunks) > 0 {
		m.edit(c.Hunks, text)
		m.due = true
	}
	m.text, m.version = text, version
}

// edit moves the changes with hs, which made text of the text they are of:
// those that meet become one, cut to the lines that do differ from HEAD's.
func (m *changeMarks) edit(hs editor.Hunks, text buffer.Text) {
	was := make(editor.Hunks, len(m.changes))
	for i, c := range m.changes {
		was[i] = editor.Hunk{A0: c.a0, A1: c.a1, B0: c.b0, B1: c.b1}
	}
	out := make([]lineChange, 0, len(was)+len(hs))
	for _, h := range was.Then(hs) {
		c := lineChange{h.A0, h.A1, h.B0, h.B1}
		if n := len(out); n > 0 && out[n-1].a1 == c.a0 && out[n-1].b1 == c.b0 {
			c.a0, c.b0 = out[n-1].a0, out[n-1].b0
			out = out[:n-1]
		}
		out = append(out, c)
	}
	kept := out[:0]
	for _, c := range out {
		for c.a0 < c.a1 && c.b0 < c.b1 && m.base[c.a0] == text.Line(c.b0) {
			c.a0, c.b0 = c.a0+1, c.b0+1
		}
		for c.a0 < c.a1 && c.b0 < c.b1 && m.base[c.a1-1] == text.Line(c.b1-1) {
			c.a1, c.b1 = c.a1-1, c.b1-1
		}
		if c.a0 < c.a1 || c.b0 < c.b1 {
			kept = append(kept, c)
		}
	}
	m.changes = kept
}

// lineChangesOf compares text with base as a diff tab does.
func lineChangesOf(ctx context.Context, base []string, text buffer.Text) ([]lineChange, error) {
	work := make([]string, 0, text.Lines())
	for i := 0; i < text.Lines(); i += 1024 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		work = text.LinesRange(work, i, i+1024)
	}
	ops := diff.LinesContext(ctx, base, work)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ops = diff.Tidy(base, ops)
	var out []lineChange
	for _, h := range hunksOf(ops) {
		out = append(out, lineChange{ops[h.from].A0, ops[h.to-1].A1, ops[h.from].B0, ops[h.to-1].B1})
	}
	return out, nil
}

// marksChanges reports whether f's changes are marked: not in the light
// editor, which knows no project, nor in large-file mode.
func (s *State) marksChanges(f *openFile) bool { return f.ready() && !s.light && !f.light() }

// syncChanges brings the changes of every file shown up to its text and
// HEAD (run after each event).
func (s *State) syncChanges(fx flatte.Effects[State]) {
	for i := range s.panes {
		if s.panes[i].terminal() == nil {
			if f := s.files[s.panes[i].shownPath()]; s.marksChanges(f) {
				s.followChanges(f, fx)
			}
		}
	}
	if s.peek.file != nil && !s.peek.valid(s) {
		s.peek = changePeek{}
	}
}

// followChanges moves f's changes with what its text became since, asks
// for a comparison once the typing stops, and for HEAD's text when due.
func (s *State) followChanges(f *openFile, fx flatte.Effects[State]) {
	m := &f.marks
	if !m.asked {
		s.readChanges(f, fx)
	}
	if !m.known || m.why != "" {
		return
	}
	if version := f.doc.Version(); m.version != version { // read for a text from before the last changes
		text := f.doc.Text()
		m.follow(editor.TextChange{Version: m.version, Hunks: editor.HunksBetween(m.text, text)}, text, version)
	}
	if m.due {
		m.due = false
		m.wait.start(fx, "changes.wait", changePause, "", func(s *State) { s.compareChanges(f, fx) })
	}
}

// readChanges reads HEAD's text of f and compares the buffer with it.
func (s *State) readChanges(f *openFile, fx flatte.Effects[State]) {
	m := &f.marks
	m.asked = true
	root, path, file := s.root, f.path, onDisk(s.root, f.path)
	text, version := f.doc.Text(), f.doc.Version()
	type read struct {
		base    []string
		why     string
		changes []lineChange
	}
	flatte.Latest(fx, "changes.read:"+path,
		func(ctx context.Context) (read, error) {
			if real, err := filepath.EvalSymlinks(file); err == nil {
				file = real // git keeps where a link leads, not what is there
			}
			base, err := vcs.Show(ctx, file, "HEAD")
			switch {
			case ctx.Err() != nil:
				return read{}, ctx.Err()
			case errors.Is(err, vcs.ErrNoRepo):
				return read{why: "Not in a git repository"}, nil
			case err != nil: // not text there, or git failed
				return read{why: "The last commit's version cannot be compared"}, nil //nolint:nilerr // the step says it
			case base.New:
				return read{why: "The last commit does not have this file"}, nil
			}
			changes, err := lineChangesOf(ctx, base.Lines, text)
			return read{base: base.Lines, changes: changes}, err
		},
		func(s *State, r read, err error) {
			if s.root != root || s.files[path] != f {
				return
			}
			if err != nil {
				m.asked = false
				return
			}
			m.known, m.why, m.base, m.changes = true, r.why, r.base, r.changes
			m.text, m.version = text, version
			s.syncChanges(fx) // the text may have moved on
		})
}

// compareChanges compares f's buffer with HEAD's text anew.
func (s *State) compareChanges(f *openFile, fx flatte.Effects[State]) {
	m := &f.marks
	if s.files[f.path] != f || !s.marksChanges(f) || !m.known || m.why != "" {
		return
	}
	s.followChanges(f, fx)
	root, path, base, text, version := s.root, f.path, m.base, f.doc.Text(), f.doc.Version()
	flatte.Latest(fx, "changes.compare:"+path,
		func(ctx context.Context) ([]lineChange, error) { return lineChangesOf(ctx, base, text) },
		func(s *State, changes []lineChange, err error) {
			if err != nil || s.root != root || s.files[path] != f || f.doc.Version() != version || !sameLines(m.base, base) {
				return // edited or read again meanwhile: another comparison follows
			}
			m.changes, m.text, m.version = changes, text, version
		})
}

// sameLines reports a and b one slice, not two alike.
func sameLines(a, b []string) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// shownChange is the change marked on line in v: its own, else the first
// among the lines a fold there hides.
func (v paneView) shownChange(line int) int {
	f := v.file
	if !v.state.marksChanges(f.openFile) {
		return -1
	}
	n := f.doc.Lines()
	if i := f.marks.at(line, n); i >= 0 {
		return i
	}
	if fold, ok := f.doc.FoldAt(line); ok {
		return f.marks.within(line, fold.End, n)
	}
	return -1
}

// The markers. They differ in shape, not in color alone.
const (
	addedMark   = "┃"
	changedMark = "╹"
	deletedMark = "▔"
	deletedEnd  = "▁" // lines deleted after the last one
)

// changeMark is the gutter's last cell on line ("" for none): first is
// whether the row is the line's first, as a wrapped line has more.
func (v paneView) changeMark(line int, first bool, p *theme.Palette) string {
	i := v.shownChange(line)
	if i < 0 {
		return ""
	}
	c, n := v.file.marks.changes[i], v.file.doc.Lines()
	switch {
	case line < c.line(n) || line > c.last(n): // in the fold
		if !first {
			return ""
		}
		return fg(p.Warning).Render(changedMark)
	case c.deleted() && !first:
		return ""
	case c.deleted() && c.b0 >= n:
		return fg(p.Danger).Render(deletedEnd)
	case c.deleted():
		return fg(p.Danger).Render(deletedMark)
	case c.added():
		return fg(p.Success).Render(addedMark)
	}
	return fg(p.Warning).Render(changedMark)
}

// changeNodes are the places of the markers in view, which a press opens
// and which name them: one for each run of rows of one change.
func (v paneView) changeNodes(g bool) []layout.Node {
	f := v.file
	if !v.state.marksChanges(f.openFile) || len(f.marks.changes) == 0 {
		return nil
	}
	var out []layout.Node
	lines := v.rowLines()
	n, cols, height := f.doc.Lines(), v.state.gutterCols(f.doc.Lines()), float64(max(v.rows, 1))
	top, start, was := 0.0, 0.0, -1
	if g {
		top = -v.pane.frac
	}
	end := func() {
		from, to := max(start, 0), min(top, height)
		if was < 0 || to <= from {
			return
		}
		h := layout.Fixed(int(to - from))
		if g && v.state.line > 0 {
			h = layout.Points(int(math.Round((to - from) * v.state.line)))
		}
		name := f.marks.changes[was].name(n)
		out = append(out, layout.Col{NodeBase: layout.NodeBase{
			ID: v.id(idMarkPrefix + strconv.Itoa(was)), Overlay: true, Anchor: v.id(idEditorBody), At: &layout.Point{X: float64(cols - 1), Y: from},
			W: layout.Fixed(1), H: h, NoPadding: true, Tooltip: name, Access: layout.Access{Role: layout.AccessButton, Label: name},
			Box: layout.Box{Background: color.Transparent}, // no hover wash: it would cover the marker
		}})
	}
	for k, line := range lines {
		if i := v.shownChange(line); i != was {
			end()
			start, was = top, i
		}
		if v.tall() {
			top += v.lineScale(line) + v.roomUnder(lines, k)
		} else {
			top++
		}
	}
	end()
	return out
}

// markMouse opens the popover of the marker pressed; the wheel and other
// buttons over one are the code's beneath it, so they are retargeted there.
func (s *State) markMouse(m *flatte.MouseEvent) bool {
	i, ok := rowOf(m.Target, idMarkPrefix)
	if !ok {
		return false
	}
	if m.Button != flatte.MouseLeft || m.Action != flatte.MousePress {
		m.Target = idEditorBody
		return false
	}
	s.focus.Select(int(PaneEditor))
	s.openPeek(i, false)
	return true
}

// changesFile is the file whose changes the commands are about: the active
// pane's own. Nil, with a notice, over a terminal, whose pane has none
// though currentFile names the file last used.
func (s *State) changesFile() *openFile {
	if f := s.paneView(s.pane).file; f != nil && f.ready() {
		return f.openFile
	}
	s.notice = "Changes are in a file or a diff"
	return nil
}

// stepLineChange moves the caret to the next (d 1) or previous (-1) change
// of the file shown.
func (s *State) stepLineChange(d int) {
	f := s.changesFile()
	if f == nil {
		return
	}
	i, why := s.changeFrom(f, d)
	if why != "" {
		s.notice = why
		return
	}
	s.showLineChange(f, i)
}

// changeFrom is the change d steps from the caret in f, or why there is
// none.
func (s *State) changeFrom(f *openFile, d int) (int, string) {
	m := &f.marks
	switch {
	case !s.marksChanges(f):
		return -1, "Changes are not marked in a file this large"
	case !m.known:
		return -1, "Comparing with the last commit…"
	case m.why != "":
		return -1, m.why
	case len(m.changes) == 0:
		return -1, "No changes since the last commit"
	}
	n, line := f.doc.Lines(), s.viewForFile(f).Cursor().Line
	if d > 0 {
		if i := slices.IndexFunc(m.changes, func(c lineChange) bool { return c.line(n) > line }); i >= 0 {
			return i, ""
		}
		return -1, "No more changes below"
	}
	for i := len(m.changes) - 1; i >= 0; i-- {
		if m.changes[i].last(n) < line {
			return i, ""
		}
	}
	return -1, "No more changes above"
}

// showLineChange puts the caret on change i of f, scrolling when it is not
// all in view. Go Back returns.
func (s *State) showLineChange(f *openFile, i int) {
	n, c := f.doc.Lines(), f.marks.changes[i]
	text := f.doc.Line(c.line(n))
	at := place{path: f.path, line: c.line(n) + 1, col: len(text) - len(strings.TrimLeft(text, " \t")) + 1}
	s.navigationWatch.asked = true
	v := s.paneView(s.pane)
	_, top := v.lineRow(c.line(n))
	_, bottom := v.lineRow(c.last(n))
	if top && bottom {
		s.viewForFile(f).SetCursor(buffer.Pos{Line: at.line - 1, Col: at.col - 1}, false)
		s.ensureVisible()
		return
	}
	s.viewForFile(f).Reveal(c.line(n))
	if s.jumps == nil {
		s.jumps = map[string]place{}
	}
	s.jumps[f.path] = at
	s.jump(f)
}

// revertChange puts HEAD's lines back in place of change c of f, as one
// undo step.
func (s *State) revertChange(f *openFile, c lineChange, fx flatte.Effects[State]) {
	text, old := f.doc.Text(), f.marks.base[c.a0:c.a1]
	n := text.Lines()
	end := func(line int) buffer.Pos { return buffer.Pos{Line: line, Col: len(text.Line(line))} }
	r := editor.Replacement{From: buffer.Pos{Line: c.b0}, Text: strings.Join(old, "\n")}
	switch {
	case !c.deleted() && !c.added():
		r.To = end(c.b1 - 1)
	case c.deleted() && c.b0 < n:
		r.To, r.Text = r.From, r.Text+"\n"
	case c.deleted():
		r.From, r.Text = end(n-1), "\n"+r.Text
		r.To = r.From
	case c.b1 < n:
		r.To = buffer.Pos{Line: c.b1}
	case c.b0 > 0: // the last lines, with the break before them
		r.From, r.To = end(c.b0-1), end(n-1)
	default:
		r.To = end(n - 1)
	}
	s.replaceInFile(f, []editor.Replacement{r}, fx)
	s.clampScroll()
}

// revertChangeAtCaret is Revert Change: the change the caret is on.
func (s *State) revertChangeAtCaret(fx flatte.Effects[State]) {
	if i := s.changeAtCaret(); i >= 0 {
		f := s.currentFile().openFile
		s.revertChange(f, f.marks.changes[i], fx)
	}
}

// changeAtCaret is the change the caret is on, -1 with a notice when it is
// on none.
func (s *State) changeAtCaret() int {
	f := s.changesFile()
	if f == nil {
		return -1
	}
	if i := s.paneView(s.pane).shownChange(s.currentFile().doc.Cursor().Line); i >= 0 {
		return i
	}
	if _, why := s.changeFrom(f, 1); why != "" && !strings.HasPrefix(why, "No more") {
		s.notice = why
	} else {
		s.notice = "No change here; " + s.chord(mNextChange) + " goes to the next"
	}
	return -1
}
