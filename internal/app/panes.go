package app

import (
	"math"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/editor"
)

// maxPanes is how many editor panes a split makes at most.
const maxPanes = 4

// panePrefix starts the layout IDs of an editor pane other than the active
// one: "pane<i>:" then the active pane's ID.
const panePrefix = "pane"

// editorView is an editor pane's own state while another pane is active:
// its tabs, the file it shows, and where (scroll and selections). The
// buffers are shared (s.files), so an edit shows in every pane; the active
// pane's live state is s.tabs and s.file.
type editorView struct {
	tabs    []editorTab
	path    string
	scroll  int
	frac    float64
	sels    []editor.Sel
	primary int
}

// id is a layout ID for the pane being drawn: the active pane's IDs are
// the plain ones.
func (s *State) id(base string) string { return s.idp + base }

// split reports whether the editor shows more than one pane.
func (s *State) split() bool { return len(s.panes) > 1 }

// liveView is the active pane as an editorView.
func (s *State) liveView() editorView {
	v := editorView{tabs: append([]editorTab(nil), s.tabs...), path: s.file.path, scroll: s.file.scroll, frac: s.file.frac}
	if s.file.ready() {
		v.sels, v.primary = s.file.doc.Sels()
	}
	return v
}

// load makes v the active pane's state.
func (s *State) load(v editorView) {
	s.tabs = v.tabs
	f, ok := s.files[v.path]
	if !ok {
		s.file = &openFile{}
		return
	}
	s.file = f
	f.scroll, f.frac = v.scroll, v.frac
	if f.ready() {
		f.doc.SetSels(v.sels, v.primary)
	}
	s.clampScroll()
}

// splitEditor opens a pane right of the active one showing the same file
// at the same place (⌘\).
func (s *State) splitEditor() {
	if !s.file.ready() || len(s.panes) >= maxPanes {
		return
	}
	if len(s.panes) == 0 {
		s.panes, s.pane = []editorView{{}}, 0
	}
	v := s.liveView()
	s.panes[s.pane] = v
	clone := v
	clone.tabs = []editorTab{{path: v.path}}
	at := s.pane + 1
	s.panes = append(s.panes[:at], append([]editorView{clone}, s.panes[at:]...)...)
	s.pane = at
	s.load(clone)
	s.focus.Select(int(PaneEditor))
}

// activatePane makes pane i the active one.
func (s *State) activatePane(i int) {
	if !s.split() || i == s.pane || i < 0 || i >= len(s.panes) {
		return
	}
	s.panes[s.pane] = s.liveView()
	s.pane = i
	s.load(s.panes[i])
	s.tabRects = nil // the other pane's; this one's come with the next layout
	s.focus.Select(int(PaneEditor))
}

// closeActivePane removes the active pane (its last tab closed) and shows
// its neighbour; one pane left is no split.
func (s *State) closeActivePane() {
	if !s.split() {
		return
	}
	s.panes = append(s.panes[:s.pane], s.panes[s.pane+1:]...)
	s.pane = min(s.pane, len(s.panes)-1)
	s.load(s.panes[s.pane])
	if len(s.panes) == 1 {
		s.panes, s.pane = nil, 0
	}
}

// tabbed reports whether path has a tab in any pane (its buffer is kept).
func (s *State) tabbed(path string) bool {
	if s.tabIndex(path) >= 0 {
		return true
	}
	for i, v := range s.panes {
		if i == s.pane {
			continue
		}
		for _, t := range v.tabs {
			if t.path == path {
				return true
			}
		}
	}
	return false
}

// paneOf is the pane a prefixed layout ID belongs to and the ID without
// its prefix; ok is false for the active pane's (plain) IDs.
func paneOf(id string) (i int, base string, ok bool) {
	rest, found := strings.CutPrefix(id, panePrefix)
	if !found {
		return 0, id, false
	}
	n, after, found := strings.Cut(rest, ":")
	i, err := strconv.Atoi(n)
	if !found || err != nil {
		return 0, id, false
	}
	return i, after, true
}

// paneMouse handles a pointer event over an inactive pane: the wheel
// scrolls it where it is; a press makes it active and is then handled as
// the active pane's (it reports false for that, with m retargeted).
func (s *State) paneMouse(m *flatte.MouseEvent) bool {
	i, base, ok := paneOf(m.Target)
	if !ok || i < 0 || i >= len(s.panes) || i == s.pane {
		return false
	}
	if m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown {
		lines := m.ScrollLines()
		if !m.HasPrecise {
			lines *= wheelLines
		}
		s.scrollView(i, lines)
		return true
	}
	s.activatePane(i)
	m.Target = base
	return false
}

// scrollView scrolls inactive pane i by lines.
func (s *State) scrollView(i int, lines float64) {
	v := &s.panes[i]
	f, ok := s.files[v.path]
	if !ok || !f.ready() {
		return
	}
	pos := float64(v.scroll) + v.frac + lines
	pos = min(max(pos, 0), float64(max(f.doc.Lines()-s.editorRows, 0)))
	whole := math.Floor(pos)
	v.scroll, v.frac = int(whole), pos-whole
}

// editorArea is the editor's panes side by side: the active one live, the
// others drawn from their views (no caret, no find bar, IDs prefixed).
func (s *State) editorArea(g bool, p *theme.Palette) layout.Node {
	if !s.split() {
		return s.editorPane(g, p)
	}
	kids := make([]layout.Node, 0, 2*len(s.panes))
	for i, v := range s.panes {
		if i > 0 {
			kids = append(kids, paneRule(g))
		}
		if i == s.pane {
			kids = append(kids, s.editorPane(g, p))
			continue
		}
		kids = append(kids, s.viewState(i, v).editorPane(g, p))
	}
	return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: kids}
}

// viewState is a copy of the state that draws inactive pane i: its tabs
// and file at its place, unfocused, IDs prefixed. The copy shares the
// buffers but sets only its own fields, so drawing it changes nothing.
func (s *State) viewState(i int, v editorView) *State {
	c := *s
	c.idp = panePrefix + strconv.Itoa(i) + ":"
	c.tabs = v.tabs
	c.find = findState{}
	c.focus.Select(int(PaneTree)) // no caret
	c.file = &openFile{}
	if isPage(v.path) {
		c.file = &openFile{path: v.path}
	} else if f, ok := s.files[v.path]; ok {
		fc := *f
		fc.scroll, fc.frac = v.scroll, v.frac
		if fc.ready() {
			fc.doc.SetSels(v.sels, v.primary)
		}
		c.file = &fc
	}
	return &c
}

// paneRule is the line between editor panes.
func paneRule(g bool) layout.Node {
	if g {
		return layout.Col{NodeBase: layout.NodeBase{W: layout.Points(separatorPoints), H: layout.Grow(1), Box: layout.Box{Fill: layout.FillSeparator}}}
	}
	return rule{NodeBase: layout.NodeBase{W: layout.Fixed(1), H: layout.Grow(1)}, glyph: "│"}
}
