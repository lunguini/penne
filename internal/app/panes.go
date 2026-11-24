package app

import (
	"math"
	"slices"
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

// paneID is the prefix of pane i's layout IDs while another is active.
func paneID(i int) string { return panePrefix + strconv.Itoa(i) + ":" }

// useBody makes r the code view's size.
func (s *State) useBody(r layout.Rect) { s.editorBody, s.editorRows = r, r.H }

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
		// A page, or a file not loaded yet (loadPanes starts it): the pane
		// keeps showing its tab, never the welcome view.
		s.file = paneFile(v.path)
		return
	}
	s.file = f
	f.scroll, f.frac = v.scroll, v.frac
	if f.ready() {
		f.doc.SetSels(v.sels, v.primary)
	}
	s.clampScroll()
}

// splitEditor opens a pane right of the active one (below it, down)
// showing the same file at the same place (⌘\, ⇧⌘\).
func (s *State) splitEditor(down bool) {
	if !s.file.ready() || len(s.panes) >= maxPanes {
		return
	}
	v := s.liveView()
	clone := v
	clone.tabs = []editorTab{{path: v.path}}
	s.addPane(s.pane, clone, down, false)
}

// addPane puts v in a new pane next to pane at (see splitBox.insert) and
// makes it the active one. Not yet split, the editor becomes pane 0.
func (s *State) addPane(at int, v editorView, down, before bool) int {
	if len(s.panes) == 0 {
		s.panes, s.pane, s.splits = []editorView{{}}, 0, leafBox(0)
		at = 0
	}
	s.panes[s.pane] = s.liveView()
	n := len(s.panes)
	s.panes = append(s.panes, v)
	s.splits.insert(at, n, down, before)
	s.pane = n
	s.load(v)
	s.tabRects = nil
	s.focus.Select(int(PaneEditor))
	return n
}

// activatePane makes pane i the active one.
func (s *State) activatePane(i int) {
	if !s.split() || i == s.pane || i < 0 || i >= len(s.panes) {
		return
	}
	s.panes[s.pane] = s.liveView()
	if s.paneBodies == nil {
		s.paneBodies = map[int]layout.Rect{}
	}
	s.paneBodies[s.pane] = s.editorBody
	s.pane = i
	if r, ok := s.paneBodies[i]; ok {
		s.useBody(r) // before the load, which keeps the scroll within it
	}
	s.load(s.panes[i])
	s.tabRects = nil // the other pane's; this one's come with the next layout
	s.focus.Select(int(PaneEditor))
}

// activateNth makes the nth pane in reading order active (⌘1 … ⌘4).
func (s *State) activateNth(n int) {
	if !s.split() {
		return
	}
	if order := s.splits.leaves(); n >= 0 && n < len(order) {
		s.activatePane(order[n])
	}
}

// closeActivePane removes the active pane (its last tab closed) and shows
// the one before it in reading order; one pane left is no split.
func (s *State) closeActivePane() {
	if !s.split() {
		return
	}
	order := s.splits.leaves()
	next := order[max(slices.Index(order, s.pane)-1, 0)]
	if next == s.pane {
		next = order[1]
	}
	s.removePane(s.pane)
	if next > s.pane {
		next--
	}
	s.pane = next
	s.load(s.panes[s.pane])
	s.tabRects = nil
	if len(s.panes) == 1 {
		s.panes, s.pane, s.splits = nil, 0, splitBox{}
	}
}

// removePane takes pane i out of the panes and the splits; the caller
// picks the active pane after it.
func (s *State) removePane(i int) {
	s.splits.remove(i)
	clear(s.paneBodies) // renumbered; the next layout has them
	s.panes = append(s.panes[:i], s.panes[i+1:]...)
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

// paneRows is how many lines inactive pane i shows; the active pane's until
// a layout has told.
func (s *State) paneRows(i int) int {
	if r, ok := s.paneBodies[i]; ok {
		return r.H
	}
	return s.editorRows
}

// scrollView scrolls inactive pane i by lines.
func (s *State) scrollView(i int, lines float64) {
	v := &s.panes[i]
	f, ok := s.files[v.path]
	if !ok || !f.ready() {
		return
	}
	pos := float64(v.scroll) + v.frac + lines
	pos = min(max(pos, 0), float64(max(f.doc.Lines()-s.paneRows(i), 0)))
	whole := math.Floor(pos)
	v.scroll, v.frac = int(whole), pos-whole
}

// editorArea is the editor's panes as split: the active one live, the
// others drawn from their views (no caret, no find bar, IDs prefixed).
// Every box is wrapped and ID'd (splitBoxPrefix), and held borders between
// boxes resize them.
func (s *State) editorArea(g bool, p *theme.Palette) layout.Node {
	if !s.split() {
		return s.dropHinted(0, layout.Col{NodeBase: layout.NodeBase{ID: splitBoxPrefix + pathString(nil), W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{s.editorPane(g, p)}}, g)
	}
	return s.splitNode(s.splits, nil, g, p)
}

// splitNode draws box b at path.
func (s *State) splitNode(b splitBox, path []int, g bool, p *theme.Palette) layout.Node {
	base := layout.NodeBase{ID: splitBoxPrefix + pathString(path), W: layout.Grow(1), H: layout.Grow(1)}
	if b.leaf() {
		pane := s.editorPane(g, p)
		if b.Pane != s.pane && b.Pane < len(s.panes) {
			pane = s.viewState(b.Pane, s.panes[b.Pane]).editorPane(g, p)
		}
		return s.dropHinted(b.Pane, layout.Col{NodeBase: base, Children: []layout.Node{pane}}, g)
	}
	kids := make([]layout.Node, 0, 2*len(b.Kids))
	for i, k := range b.Kids {
		kp := append(slices.Clip(path), i)
		if i > 0 {
			id := splitBorderPrefix + pathString(path) + ":" + strconv.Itoa(i)
			if b.Down {
				kids = append(kids, hsplit(id, g))
			} else {
				kids = append(kids, vsplit(id, g))
			}
		}
		n := s.splitNode(k, kp, g, p)
		w := k.weight()
		// The box's share along the split; it fills across it.
		switch c := n.(type) {
		case layout.Col:
			if b.Down {
				c.H = layout.Grow(w)
			} else {
				c.W = layout.Grow(w)
			}
			n = c
		case layout.Row:
			if b.Down {
				c.H = layout.Grow(w)
			} else {
				c.W = layout.Grow(w)
			}
			n = c
		}
		kids = append(kids, n)
	}
	if b.Down {
		return layout.Col{NodeBase: base, Children: kids}
	}
	return layout.Row{NodeBase: base, Children: kids}
}

// viewState is a copy of the state that draws inactive pane i: its tabs
// and file at its place, unfocused, IDs prefixed. The copy shares the
// buffers but sets only its own fields, so drawing it changes nothing.
func (s *State) viewState(i int, v editorView) *State {
	c := *s
	c.idp = paneID(i)
	if r, ok := s.paneBodies[i]; ok {
		c.useBody(r)
	} else {
		c.editorRows = 0 // not laid out yet: as many lines as may fit
	}
	c.tabs = v.tabs
	c.find = findState{}
	c.focus.Select(int(PaneTree)) // no caret
	c.file = paneFile(v.path)
	if f, ok := s.files[v.path]; ok && !isPage(v.path) {
		fc := *f
		fc.scroll, fc.frac = v.scroll, v.frac
		if fc.ready() {
			fc.doc.SetSels(v.sels, v.primary)
		}
		c.file = &fc
		if c.editorRows > 0 {
			c.clampScroll() // a pane grown since it was scrolled leaves no gap
		}
	}
	return &c
}

// paneFile is what a pane shows for path before its file is loaded: the
// page, or the file loading (nothing for no path).
func paneFile(path string) *openFile {
	if path == "" || isPage(path) {
		return &openFile{path: path}
	}
	return &openFile{path: path, loading: true}
}

// loadPanes starts loading any file a pane shows that is not loaded or
// loading: one that came back from a session, or became a pane's through
// a dropped tab or a closed one.
func (s *State) loadPanes(fx flatte.Effects[State]) {
	paths := []string{s.file.path}
	for i, v := range s.panes {
		if i != s.pane {
			paths = append(paths, v.path)
		}
	}
	for _, p := range paths {
		if p == "" || isPage(p) {
			continue
		}
		if _, ok := s.files[p]; ok || s.loadFailed[p] {
			continue
		}
		f := &openFile{path: p, loading: true}
		s.files[p] = f
		if s.file.path == p {
			s.file = f
		}
		s.loadFile(p, "file.load:"+p, fx)
	}
}
