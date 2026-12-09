package app

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/vcs"
)

// Blame: who last changed each line. An annotate gutter (View ▸ Annotate
// with Git Blame, or the editor's menu) left of the line numbers names
// each run of lines from one commit by its date and author; a hover shows
// the commit's message, a click its diff of the file. With the Git
// setting "Current line blame" the caret's line ends with a faint hint.
// Blame is asked for the buffer's text (`git blame --contents -`) when it
// is wanted, again after a save or when HEAD moves; in between it follows
// edits, the lines an edit replaced counting as not committed.

// Layout IDs of blame.
const (
	idBlameGutter  = "blame.gutter"
	idBlameAnchor  = "blame.anchor"
	idBlamePopover = "blame.popover"
	blameCols      = 15 // the gutter's width: a short date, a short name, a margin
)

// fileBlame is an open file's blame.
type fileBlame struct {
	annotate bool // its gutter shows
	asked    bool // a blame of the current text was asked for (or landed)
	commits  []vcs.CommitInfo
	labels   []string  // each commit's gutter words, made when the blame lands
	ages     []float64 // each commit's age among the file's: 1 the newest, 0 the oldest
	lines    []int     // the commit of each line (-1: not committed); nil: none yet
	err      string
}

// commitAt is line i's commit, false when it has none (yet).
func (b *fileBlame) commitAt(i int) (vcs.CommitInfo, bool) {
	if i < 0 || i >= len(b.lines) || b.lines[i] < 0 || b.lines[i] >= len(b.commits) {
		return vcs.CommitInfo{}, false
	}
	return b.commits[b.lines[i]], true
}

// edit moves the lines' commits with an edit; lines it replaced are the
// working copy's, not committed.
func (b *fileBlame) edit(e editor.Edit, text buffer.Text) {
	if e.Lines == 0 || b.lines == nil {
		return
	}
	out := make([]int, text.Lines())
	for i := range out {
		out[i] = -1
	}
	for i, c := range b.lines {
		if at, ok := e.Moved(i); ok && at < len(out) {
			out[at] = c
		}
	}
	b.lines = out
}

// blameHover is the commit under the pointer in an annotate gutter.
type blameHover struct {
	file *openFile
	pane int
	line int
}

// wantsBlame reports f's blame shown: its gutter, or the current line's
// hint on the file the caret is in.
func (s *State) wantsBlame(f *openFile) bool {
	return f.ready() && (f.blame.annotate || s.settings.cfg.Files.LineBlame && f == s.currentFile().openFile)
}

// syncBlame asks for the blame of each file that shows it and has none of
// its text (run after each event).
func (s *State) syncBlame(fx flatte.Effects[State]) {
	for _, f := range s.files {
		if s.wantsBlame(f) && !f.blame.asked {
			s.askBlame(f, fx)
		}
	}
}

// askBlame blames f's text off the loop; the answer lands only for the
// text it was asked about (else it is asked again).
func (s *State) askBlame(f *openFile, fx flatte.Effects[State]) {
	f.blame.asked = true
	root, path, version := s.root, f.path, f.doc.Version()
	file, text := onDisk(s.root, f.path), []byte(f.doc.Text().String())
	if f.doc.Text().Final() {
		text = append(text, '\n')
	}
	flatte.Latest(fx, "blame:"+path,
		func(ctx context.Context) (vcs.Blame, error) { return vcs.BlameText(ctx, file, text) },
		func(s *State, b vcs.Blame, err error) {
			if s.root != root || s.files[path] != f {
				return
			}
			if f.doc.Version() != version {
				f.blame.asked = false // edited meanwhile: ask about the text as it is
				return
			}
			f.blame.err = ""
			switch {
			case errors.Is(err, vcs.ErrNoRepo):
				f.blame.err = "Not in a git repository"
				f.blame.commits, f.blame.lines = nil, nil
			case err != nil:
				f.blame.err = err.Error()
			default:
				f.blame.commits, f.blame.lines = b.Commits, b.Lines
				f.blame.labels, f.blame.ages = blameLabels(b.Commits, time.Now())
				for len(f.blame.lines) < f.doc.Lines() {
					f.blame.lines = append(f.blame.lines, -1)
				}
			}
		})
}

// reblame asks again for the blame of every file in the repository at
// top: HEAD moved. One not shown is asked when it shows.
func (s *State) reblame(top string, fx flatte.Effects[State]) {
	for _, f := range s.files {
		if inTree(onDisk(s.root, f.path), top) {
			s.reblameFile(f, fx)
		}
	}
}

// reblameFile asks again for f's blame: it was saved, or HEAD moved.
func (s *State) reblameFile(f *openFile, fx flatte.Effects[State]) {
	f.blame.asked = false
	if s.wantsBlame(f) {
		s.askBlame(f, fx)
	}
}

// toggleAnnotate shows or hides the annotate gutter of the current file.
func (s *State) toggleAnnotate() {
	f := s.currentFile().openFile
	if !f.ready() {
		s.notice = "Open a file to annotate it"
		return
	}
	f.blame.annotate = !f.blame.annotate
	s.blameHover = blameHover{}
}

// blameLabels are the gutter's words for each commit, as of now: a short
// date ("9 Dec" this year, "2024-03-02" before) and the author's first
// name; and each commit's age among them by time (1 the newest).
func blameLabels(commits []vcs.CommitInfo, now time.Time) ([]string, []float64) {
	labels, ages := make([]string, len(commits)), make([]float64, len(commits))
	var oldest, newest time.Time
	for _, c := range commits {
		if c.Uncommitted() {
			continue
		}
		if oldest.IsZero() || c.When.Before(oldest) {
			oldest = c.When
		}
		if c.When.After(newest) {
			newest = c.When
		}
	}
	span := newest.Sub(oldest).Seconds()
	for i, c := range commits {
		if c.Uncommitted() {
			labels[i], ages[i] = "Not committed", 1
			continue
		}
		date := c.When.Format("2006-01-02")
		if c.When.Year() == now.Year() {
			date = c.When.Format("2 Jan")
		}
		author, _, _ := strings.Cut(strings.TrimSpace(c.Author), " ")
		labels[i] = date + " " + author
		if span > 0 {
			ages[i] = c.When.Sub(oldest).Seconds() / span
		} else {
			ages[i] = 1
		}
	}
	return labels, ages
}

// blameColumn is the annotate gutter of pane v's file: the rows the code
// view shows, each run of lines from one commit named on its first row.
// nil while the gutter is off, or the rows are not one line each (live
// Markdown's taller rows).
func (v paneView) blameColumn(p *theme.Palette, g bool) layout.Node {
	f := v.file
	if !f.ready() || !f.blame.annotate || v.live() {
		return nil
	}
	b := &f.blame
	caret := -1
	if _, ok := b.commitAt(f.doc.Cursor().Line); ok {
		caret = b.lines[f.doc.Cursor().Line]
	}
	hovered := -1
	if h := v.state.blameHover; h.file == f.openFile && h.pane == v.index {
		if _, ok := b.commitAt(h.line); ok {
			hovered = b.lines[h.line]
		}
	}
	var rows []layout.Node
	prev := -2
	for _, r := range v.blameRows() {
		label := ""
		id := -1
		if _, ok := b.commitAt(r.line); ok {
			id = b.lines[r.line]
		}
		switch {
		case b.lines == nil && r.sub == 0 && len(rows) == 0 && b.err != "":
			label = b.err
		case b.lines == nil && r.sub == 0 && len(rows) == 0:
			label = "Reading blame…"
		case id >= 0 && r.sub == 0 && id != prev && id < len(b.labels):
			label = b.labels[id]
		}
		if r.sub == 0 {
			prev = id
		}
		// Quiet, newer commits a little stronger; the caret's and the
		// hovered commit's runs stronger still.
		style := layout.TextStyle{Role: layout.TextMeta, Fg: p.TextMuted}
		switch {
		case id >= 0 && (id == caret || id == hovered):
			style.Fg = p.TextSecondary
		case id >= 0 && id < len(b.ages):
			style.Fg = theme.Mix(p.TextMuted, p.TextSecondary, 0.6*b.ages[id])
		}
		rows = append(rows, layout.Label{NodeBase: layout.NodeBase{H: layout.Fixed(1), W: layout.Grow(1), PadLeft: 1, PadRight: 1}, Text: label, Style: style, Truncate: true})
	}
	col := layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: rows}
	sc := layout.Scroll{NodeBase: layout.NodeBase{ID: v.id(idBlameGutter), W: layout.Fixed(blameCols), H: layout.Grow(1)}, Child: col}
	if g {
		sc.OffsetPoints = f.frac * v.state.line // the code's fraction of a line, scrolled smoothly
	}
	return sc
}

// blameRows are the code view's rows, top first, as lines and the row
// of each.
func (v paneView) blameRows() []vrow {
	if v.softWrap() {
		return v.shownRows()
	}
	rows := v.rows
	if rows <= 0 {
		rows = maxRenderedLines
	}
	if v.pane.frac > 0 {
		rows++
	}
	lines := v.visibleLines(v.file.scroll, rows)
	out := make([]vrow, len(lines))
	for i, l := range lines {
		out[i] = vrow{line: l}
	}
	return out
}

// blameLineAt is the line under a pointer in pane v's annotate gutter.
func (v paneView) blameLineAt(m flatte.MouseEvent) (int, bool) {
	_, py := m.Point()
	frac := 0.0
	if v.state.line > 0 {
		frac = v.file.frac
	}
	i := int(math.Floor(py - float64(m.TargetRect.Y) + frac))
	rows := v.blameRows()
	if i < 0 || i >= len(rows) {
		return 0, false
	}
	return rows[i].line, true
}

// blameMouse takes the pointer over an annotate gutter: hovering names the
// commit, a press opens its change to the file.
func (s *State) blameMouse(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	i, base, other := paneOf(m.Target)
	if !other {
		i = s.pane
	}
	if base == idBlameGutter && (m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown) {
		return false // the wheel scrolls the code beside it
	}
	if base != idBlameGutter {
		if m.Action == flatte.MouseMotion && s.blameHover.file != nil && m.Target != idBlamePopover {
			s.blameHover = blameHover{}
		}
		return false
	}
	if i < 0 || i >= len(s.panes) {
		return true
	}
	v := s.paneView(i)
	line, ok := v.blameLineAt(m)
	if !ok {
		s.blameHover = blameHover{}
		return true
	}
	switch {
	case m.Action == flatte.MouseMotion:
		s.blameHover = blameHover{file: v.file.openFile, pane: i, line: line}
		s.askCommitMessage(v.file.openFile, line, fx)
	case m.Action == flatte.MousePress && m.Button == flatte.MouseLeft:
		s.blameHover = blameHover{}
		s.openBlameCommit(v.file.openFile, line, fx)
	}
	return true
}

// openBlameCommit opens what line's commit changed in the file; a line not
// committed opens the file's changes since HEAD.
func (s *State) openBlameCommit(f *openFile, line int, fx flatte.Effects[State]) {
	c, ok := f.blame.commitAt(line)
	if !ok {
		return
	}
	if c.Uncommitted() {
		s.openDiff(f.path, "HEAD", true, fx)
		return
	}
	s.openDiff(f.path, commitRev(c.Hash), false, fx)
}

// askCommitMessage reads the whole message of line's commit for the hover,
// once per commit.
func (s *State) askCommitMessage(f *openFile, line int, fx flatte.Effects[State]) {
	c, ok := f.blame.commitAt(line)
	if !ok || c.Uncommitted() {
		return
	}
	if _, ok := s.commitMessages[c.Hash]; ok {
		return
	}
	if s.commitMessages == nil {
		s.commitMessages = map[string]string{}
	}
	s.commitMessages[c.Hash] = c.Summary // until the whole one lands
	dir := filepath.Dir(onDisk(s.root, f.path))
	flatte.Go(fx, "blame.message",
		func(ctx context.Context) (string, error) { return vcs.Message(ctx, dir, c.Hash) },
		func(s *State, msg string, err error) {
			if err == nil && msg != "" {
				s.commitMessages[c.Hash] = msg
			}
		})
}

// blamePopover is the hovered commit: its hash, author and date, and its
// message, under the hovered line.
func (s *State) blamePopover(frameW int, g bool) []layout.Node {
	h := s.blameHover
	if h.file == nil || h.pane < 0 || h.pane >= len(s.panes) || s.activeOverlay() != overlayNone {
		return nil
	}
	v := s.paneView(h.pane)
	if v.file.openFile != h.file {
		return nil
	}
	c, ok := h.file.blame.commitAt(h.line)
	if !ok {
		return nil
	}
	_, y, lineH, ok := v.positionPoint(buffer.Pos{Line: h.line}, g)
	if !ok {
		return nil
	}
	head, subject, body := "Not committed yet", "This line is the working copy's own: no commit has it.", ""
	if !c.Uncommitted() {
		head = c.Short() + "  " + c.Author + "  " + c.When.Format("2006-01-02 15:04")
		msg := s.commitMessages[c.Hash]
		if msg == "" {
			msg = c.Summary
		}
		subject, body, _ = strings.Cut(msg, "\n")
		body = strings.TrimSpace(body)
	}
	children := []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1, PadRight: 1}, Text: head, Style: layout.TextStyle{Role: layout.TextMeta}, Truncate: true},
		layout.Label{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1, PadBottom: 1}, Text: subject, Style: layout.TextStyle{Role: layout.TextStrong}, Wrap: true},
	}
	if body != "" {
		children = append(children, layout.Label{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1, PadBottom: 1}, Text: body, Wrap: true})
	}
	if !c.Uncommitted() {
		children = append(children, layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1, PadRight: 1}, Text: "Click to see its changes to this file", Style: subtle})
	}
	return []layout.Node{
		v.pointAnchor(idBlameAnchor, 0, y+lineH), // under the line, where its code starts
		kit.Popover{ID: idBlamePopover, Anchor: idBlameAnchor, Width: layout.Fixed(min(56, max(frameW-4, 30))), Children: children}.Layout(),
	}
}

// lineBlameHint is the faint end of the caret's line with the Git setting
// "Current line blame": who changed it last, when, and why.
func (v paneView) lineBlameHint(i int, p *theme.Palette) string {
	f := v.file
	if !v.state.settings.cfg.Files.LineBlame || i != f.doc.Cursor().Line || f.doc.Multi() || !v.focused() {
		return ""
	}
	c, ok := f.blame.commitAt(i)
	if !ok {
		return ""
	}
	text := "You · not committed"
	if !c.Uncommitted() {
		text = c.Author + ", " + c.When.Format("2006-01-02") + " · " + c.Summary
	}
	return lipgloss.NewStyle().Foreground(p.TextMuted).Italic(true).Render("    " + text)
}

// annotateItem is Annotate with Git Blame, ticked while the current file
// shows its gutter.
func (s *State) annotateItem() flatte.MenuItem {
	it := s.commandItem(mAnnotate)
	f := s.currentFile()
	it.Disabled = !f.ready()
	it.Checked = f.ready() && f.blame.annotate
	return it
}

// gitFileItems are the Git items about the current file: its blame and
// its history.
func (s *State) gitFileItems() []flatte.MenuItem {
	file := s.currentFile().ready()
	history, lines := s.commandItem(mFileHistory), s.commandItem(mSelectionHistory)
	history.Disabled, lines.Disabled = !file, !file
	return []flatte.MenuItem{s.annotateItem(), history, lines}
}
