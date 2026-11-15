// Package app is Penne's single Flatte application: one State, Handle, and a
// pure View. Services report back through named StateUpdates.
package app

import (
	"context"
	"errors"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"

	"github.com/lunguini/penne/internal/workspace"
)

// Pane identifies a focusable region, in focus-ring order.
type Pane int

const (
	PaneTree Pane = iota
	PaneEditor
	PaneSessions
	paneCount
)

func (p Pane) String() string {
	switch p {
	case PaneTree:
		return "files"
	case PaneEditor:
		return "editor"
	case PaneSessions:
		return "sessions"
	}
	return "?"
}

// tabWidth is the display width of a tab in the viewer.
const tabWidth = 4

// State is the whole application state.
type State struct {
	root          string
	width, height int
	focus         flatui.FocusRing

	scanning  bool
	scanErr   error
	tree      flatui.Tree
	dirs      map[string]bool // tree IDs that are directories
	fileCount int
	truncated bool

	file openFile
}

type openFile struct {
	path    string   // "" when nothing is open
	lines   []string // tabs expanded, line endings stripped
	err     error
	loading bool
	scroll  int // first visible line
}

// New returns the state for a workspace rooted at root.
func New(root string) *State {
	s := &State{root: root, dirs: map[string]bool{}, scanning: true}
	s.focus.SetCount(int(paneCount))
	s.resize(80, 24)
	return s
}

// App wires the state into a Flatte application.
func App(s *State) flatte.App[State] {
	return flatte.App[State]{State: s, Init: Init, Handle: Handle, View: View}
}

// Init starts the workspace scan.
func Init(s *State, fx flatte.Effects[State]) {
	root := s.root
	flatte.Go(fx, "workspace.scan",
		func(context.Context) (workspace.Tree, error) { return workspace.Scan(root, 0) },
		func(s *State, t workspace.Tree, err error) { s.applyScan(t, err) })
}

func (s *State) applyScan(t workspace.Tree, err error) {
	s.scanning = false
	s.scanErr = err
	if err != nil {
		return
	}
	s.dirs = map[string]bool{}
	s.tree.SetNodes(s.treeNodes(t.Root.Children))
	s.fileCount, s.truncated = t.Count, t.Truncated
}

func (s *State) treeNodes(es []workspace.Entry) []flatui.TreeNode {
	nodes := make([]flatui.TreeNode, 0, len(es))
	for _, e := range es {
		n := flatui.TreeNode{ID: e.Path, Label: e.Name}
		if e.Dir {
			s.dirs[e.Path] = true
			n.Children = s.treeNodes(e.Children)
		}
		nodes = append(nodes, n)
	}
	return nodes
}

// Handle applies one input event.
func Handle(s *State, ev flatte.Event, fx flatte.Effects[State]) {
	switch e := ev.(type) {
	case flatte.ResizeEvent:
		s.resize(e.Width, e.Height)
	case flatte.KeyEvent:
		s.key(e, fx)
	}
}

func (s *State) resize(w, h int) {
	s.width, s.height = max(w, 0), max(h, 0)
	m := measure(s.width, s.height)
	s.tree.SetHeight(m.bodyRows)
	s.clampScroll()
}

func (s *State) focused() Pane { return Pane(s.focus.Index()) }

func (s *State) key(k flatte.KeyEvent, fx flatte.Effects[State]) {
	// Global bindings first.
	switch {
	case k.Key == flatte.KeyCharacter && k.Mod.Contains(flatte.ModCtrl) && k.Rune == 'q':
		fx.Quit()
		return
	case k.Key == flatte.KeyTab && k.Mod.Contains(flatte.ModShift):
		s.focus.Prev()
		return
	case k.Key == flatte.KeyTab:
		s.focus.Next()
		return
	}
	switch s.focused() {
	case PaneTree:
		s.treeKey(k, fx)
	case PaneEditor:
		s.editorKey(k)
	}
}

func (s *State) treeKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	id := s.tree.CursorID()
	switch {
	case k.Key == flatte.KeyUp || isRune(k, 'k'):
		s.tree.MoveUp()
	case k.Key == flatte.KeyDown || isRune(k, 'j'):
		s.tree.MoveDown()
	case k.Key == flatte.KeyLeft || isRune(k, 'h'):
		if row, ok := s.cursorRow(); ok && row.Expanded {
			s.tree.Toggle(id)
		} else if parent := parentPath(id); parent != "" {
			s.selectTreeID(parent)
		}
	case k.Key == flatte.KeyRight || isRune(k, 'l'):
		if row, ok := s.cursorRow(); ok && row.Expandable && !row.Expanded {
			s.tree.Toggle(id)
		}
	case k.Key == flatte.KeyEnter:
		switch {
		case id == "":
		case s.dirs[id]:
			s.tree.Toggle(id)
		default:
			s.open(id, fx)
		}
	}
}

func (s *State) editorKey(k flatte.KeyEvent) {
	page := measure(s.width, s.height).bodyRows
	switch {
	case k.Key == flatte.KeyUp || isRune(k, 'k'):
		s.file.scroll--
	case k.Key == flatte.KeyDown || isRune(k, 'j'):
		s.file.scroll++
	case k.Key == flatte.KeyPageUp:
		s.file.scroll -= page
	case k.Key == flatte.KeyPageDown || isRune(k, ' '):
		s.file.scroll += page
	case k.Key == flatte.KeyHome || isRune(k, 'g'):
		s.file.scroll = 0
	case k.Key == flatte.KeyEnd || isRune(k, 'G'):
		s.file.scroll = len(s.file.lines)
	}
	s.clampScroll()
}

func (s *State) clampScroll() {
	maxScroll := max(len(s.file.lines)-measure(s.width, s.height).bodyRows, 0)
	s.file.scroll = min(max(s.file.scroll, 0), maxScroll)
}

// open loads path into the viewer; a newer open supersedes a pending one.
func (s *State) open(path string, fx flatte.Effects[State]) {
	s.file = openFile{path: path, loading: true}
	root := s.root
	flatte.Latest(fx, "file.open",
		func(context.Context) (workspace.File, error) { return workspace.ReadFile(root, path) },
		func(s *State, f workspace.File, err error) {
			s.file = openFile{path: path, err: err}
			if err == nil {
				s.file.lines = expandTabs(f.Lines)
			}
		})
	s.focus.Select(int(PaneEditor))
}

func (s *State) cursorRow() (flatui.TreeRow, bool) {
	id := s.tree.CursorID()
	for _, r := range s.tree.VisibleRows() {
		if r.ID == id {
			return r, true
		}
	}
	return flatui.TreeRow{}, false
}

func (s *State) selectTreeID(id string) {
	for i, r := range s.tree.VisibleRows() {
		if r.ID == id {
			s.tree.SelectVisible(i)
			return
		}
	}
}

func parentPath(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return ""
}

func isRune(k flatte.KeyEvent, r rune) bool {
	return k.Key == flatte.KeyCharacter && k.Rune == r && k.Mod == 0
}

func expandTabs(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		if !strings.Contains(l, "\t") {
			out[i] = l
			continue
		}
		var b strings.Builder
		col := 0
		for _, r := range l {
			if r == '\t' {
				n := tabWidth - col%tabWidth
				b.WriteString(strings.Repeat(" ", n))
				col += n
				continue
			}
			b.WriteRune(r)
			col++ // approximate: display columns for wide runes are handled at render
		}
		out[i] = b.String()
	}
	return out
}

// fileError renders a load error for the viewer.
func fileError(err error) string {
	switch {
	case errors.Is(err, workspace.ErrBinary):
		return "Binary file — not shown."
	case errors.Is(err, workspace.ErrTooLarge):
		return "File is too large to view yet."
	}
	return "Could not open: " + err.Error()
}
