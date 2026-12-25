package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/restore"
)

// maxPanes is how many panes may hold files.
const maxPanes = 4

// panePrefix starts the layout IDs of a pane other than the active
// one: "pane<i>:" then the active pane's ID.
const panePrefix = "pane"

// paneState owns one pane's tabs and editor view state.
type paneState struct {
	viewID int
	tabs   []paneTab
	shown  int
	viewPos
	// posOf is the file tab viewPos stands in ("" for none yet): the
	// tab's own until another one shows (placeShown).
	posOf       string
	acrossWheel float64
	stepWheel   float64
	heights     tallHeights // a tall view's heights for its scroll bar, kept while they hold

	tabScroll tabScroll
	restored  *restore.View
	// hidden is the terminal the pane showed when terminals were hidden
	// (a pane of files and terminals turns to a file then); showing
	// terminals again brings it back.
	hidden *terminal
}

// viewPos is where a pane's code view stands in a file. A file tab keeps
// its own while another tab of the pane shows.
type viewPos struct {
	scroll int
	frac   float64
	left   int
	col    int // the top row's byte in the top line (soft wrap)
}

type paneFileView struct {
	*openFile
	*paneState
	path string
	doc  *editor.View
}

// id is a layout ID for the pane being drawn: the active pane's IDs are
// the plain ones.
func (s *State) id(base string) string { return base }

// paneID is the prefix of pane i's layout IDs while another is active.
func paneID(i int) string { return panePrefix + strconv.Itoa(i) + ":" }

// paneLayoutID is base's layout ID in pane i: the plain one for the active
// pane.
func (s *State) paneLayoutID(i int, base string) string {
	if i == s.pane {
		return base
	}
	return paneID(i) + base
}

// useBody makes r the code view's size.
func (s *State) useBody(r layout.Rect) { s.editorBody, s.editorRows = r, r.H }

// split reports whether the workspace has more than one pane.
func (s *State) split() bool { return len(s.panes) > 1 }

func (s *State) activePane() *paneState {
	return &s.panes[s.pane]
}

func (s *State) activeTabs() []paneTab { return s.activePane().tabs }

func (s *State) setActiveTabs(tabs []paneTab) {
	p := s.activePane()
	p.tabs = tabs
	if len(tabs) == 0 {
		p.shown = -1
	} else if p.shown < 0 || p.shown >= len(tabs) {
		p.shown = min(max(p.shown, 0), len(tabs)-1)
	}
}

func (p *paneState) shownTab() paneTab {
	if t := p.shownTabRef(); t != nil {
		return *t
	}
	return paneTab{}
}

func (p *paneState) shownPath() string {
	return p.shownTab().path
}

func (p *paneState) terminal() *terminal {
	return p.shownTab().terminal
}

// hasTerminal reports a terminal among the pane's tabs.
func (p *paneState) hasTerminal() bool {
	return slices.ContainsFunc(p.tabs, func(tab paneTab) bool { return tab.terminal != nil })
}

// fileNear is the index of the file tab nearest i (before it first), or
// -1 when the pane holds none.
func (p *paneState) fileNear(i int) int {
	for d := 0; d < len(p.tabs); d++ {
		for _, j := range []int{i - d, i + d} {
			if j >= 0 && j < len(p.tabs) && p.tabs[j].terminal == nil {
				return j
			}
		}
	}
	return -1
}

// tabHidden reports whether tab is out of view: a terminal while the
// terminals are hidden, wherever it sits.
func (s *State) tabHidden(tab paneTab) bool { return tab.terminal != nil && !s.terms.open }

func (p *paneState) terminalOnly() bool {
	if len(p.tabs) == 0 {
		return false
	}
	for _, tab := range p.tabs {
		if tab.terminal == nil {
			return false
		}
	}
	return true
}

func (s *State) editorPaneIndex() int {
	if s.lastEditorView != 0 {
		for i := range s.panes {
			if s.panes[i].viewID == s.lastEditorView && paneHasFile(&s.panes[i]) {
				return i
			}
		}
	}
	for i := range s.panes {
		if paneHasFile(&s.panes[i]) {
			return i
		}
	}
	if s.pane >= 0 && s.pane < len(s.panes) && s.panes[s.pane].terminal() == nil {
		return s.pane
	}
	if s.pane >= 0 && s.pane < len(s.panes) {
		return s.pane
	}
	return 0
}

func (s *State) currentFile() *paneFileView {
	i, path, ok := s.currentTab()
	if !ok {
		return s.paneFileAt(i)
	}
	return s.paneFileForPath(i, path)
}

// currentPath is currentFile's path ("": none), for what asks only that: a
// menu asks it for each of its items, and a tab with no file (Settings, a
// diff) has its empty document made at each currentFile.
func (s *State) currentPath() string {
	_, path, _ := s.currentTab()
	return path
}

// currentTab is the pane and the path currentFile takes its file from; ok is
// false when there is no such pane.
func (s *State) currentTab() (pane int, path string, ok bool) {
	if s.pane >= 0 && s.pane < len(s.panes) && s.panes[s.pane].terminal() == nil {
		return s.pane, s.panes[s.pane].shownPath(), true
	}
	i := s.editorPaneIndex()
	if i < 0 || i >= len(s.panes) {
		return i, "", false
	}
	p := &s.panes[i]
	path = s.lastEditorPath
	if !slices.ContainsFunc(p.tabs, func(tab paneTab) bool { return tab.terminal == nil && tab.path == path }) {
		path = ""
		for _, tab := range p.tabs {
			if tab.terminal == nil {
				path = tab.path
				break
			}
		}
	}
	return i, path, true
}

func paneHasFile(p *paneState) bool {
	return slices.ContainsFunc(p.tabs, func(tab paneTab) bool { return tab.terminal == nil })
}

func (s *State) showsFile(f *openFile) bool {
	return f != nil && s.pane >= 0 && s.pane < len(s.panes) && s.panes[s.pane].terminal() == nil && s.paneFileAt(s.pane).openFile == f
}

func (s *State) paneFileAt(i int) *paneFileView {
	if i < 0 || i >= len(s.panes) {
		return &paneFileView{openFile: fileAt(""), paneState: &paneState{}}
	}
	p := &s.panes[i]
	path := p.shownPath()
	if p.terminal() != nil {
		return &paneFileView{openFile: fileAt(""), paneState: p}
	}
	return s.paneFileForPath(i, path)
}

func (s *State) paneFileForPath(i int, path string) *paneFileView {
	p := &s.panes[i]
	f := s.fileAt(path)
	doc := f.doc.View(p.viewID)
	return &paneFileView{openFile: f, paneState: p, path: path, doc: doc}
}

func (s *State) fileAt(path string) *openFile {
	if f := s.files[path]; f != nil {
		return f
	}
	return paneFile(path)
}

// viewForFile chooses the active pane's view, another pane's tab view, or
// the explicit unshown view when no pane has f.
func (s *State) viewForFile(f *openFile) *editor.View {
	if s.showsFile(f) {
		return s.currentFile().doc
	}
	for i := range s.panes {
		pane := &s.panes[i]
		if !slices.ContainsFunc(pane.tabs, func(tab paneTab) bool { return tab.path == f.path }) {
			continue
		}
		if view := f.doc.View(pane.viewID); view != nil {
			return view
		}
	}
	return f.doc.View(editor.UnshownView)
}

func (s *State) setCurrentFile(f *openFile) {
	if f == nil {
		f = fileAt("")
	}
	p := s.activePane()
	oldPath := p.shownPath()
	if f.path == "" {
		p.shown = -1
		s.placeShown(s.pane)
		s.lastEditorView = p.viewID
		s.lastEditorPath = ""
		return
	}
	i := slices.IndexFunc(p.tabs, func(tab paneTab) bool { return tab.terminal == nil && tab.path == f.path })
	if i < 0 {
		p.tabs = append(p.tabs, paneTab{path: f.path})
		i = len(p.tabs) - 1
	}
	p.shown = i
	s.lastEditorView = p.viewID
	s.lastEditorPath = f.path
	if f.path != "" && !isPage(f.path) {
		if current := s.files[f.path]; current != nil {
			f = current
		} else {
			s.files[f.path] = f
		}
		s.ensurePaneView(p, f)
	}
	s.placeShown(s.pane)
	if f.ready() && oldPath != f.path {
		f.doc.Checkpoint()
	}
}

// placeShown keeps pane i's view position with its tabs: when the file tab
// it shows is not the one the position stands in, that tab keeps it and
// the shown one gets its own back, or (shown for the first time) the top,
// scrolled to its caret in the active pane. Every switch of tab goes
// through here, at once or at the end of the event.
func (s *State) placeShown(i int) {
	if i < 0 || i >= len(s.panes) {
		return
	}
	p := &s.panes[i]
	if p.terminal() != nil {
		return // the file behind it keeps the position
	}
	path := p.shownPath()
	if path == p.posOf {
		return
	}
	if j := slices.IndexFunc(p.tabs, func(tab paneTab) bool { return tab.terminal == nil && tab.path == p.posOf }); j >= 0 && p.posOf != "" {
		pos := p.viewPos
		p.tabs[j].pos = &pos
	}
	fresh := p.posOf != "" || path == ""
	p.posOf = path
	p.acrossWheel, p.stepWheel = 0, 0
	if t := p.shownTabRef(); t != nil && t.pos != nil {
		p.viewPos = *t.pos
		if v := s.paneView(i); v.file.ready() {
			t.pos = nil
			t.restoredPos = false
			v.clampScroll()
			v.fitAcross()
		}
		return
	}
	if !fresh {
		return // the pane's first file: the position is its own (a restored one, say)
	}
	p.viewPos = viewPos{}
	if i == s.pane {
		s.ensureVisible()
	}
}

func (s *State) ensurePaneView(p *paneState, f *openFile) {
	if p == nil || f == nil || !f.ready() {
		return
	}
	if !f.doc.HasView(p.viewID) {
		f.doc.AddView(p.viewID, editor.UnshownView)
	}
}

func (s *State) ensureViewsForFile(f *openFile) {
	for i := range s.panes {
		if slices.ContainsFunc(s.panes[i].tabs, func(tab paneTab) bool { return tab.path == f.path && tab.terminal == nil }) {
			s.ensurePaneView(&s.panes[i], f)
		}
	}
}

// viewSpan is the view IDs one window has (State.viewBase).
const viewSpan = 100

// moveViews makes base where the window's view IDs start, before it runs
// (no document has its views yet).
func (s *State) moveViews(base int) {
	for i := range s.panes {
		s.panes[i].viewID += base - s.viewBase
	}
	for p := range s.keptPlaces() {
		if p.view != 0 {
			p.view += base - s.viewBase
		}
	}
	if s.lastEditorView != 0 {
		s.lastEditorView += base - s.viewBase
	}
	s.viewBase = base
}

// nextPaneViewID is a view ID no pane of the window has. A window's IDs
// start after its viewBase, so windows showing one document (shareddocs.go)
// never share a view.
func (s *State) nextPaneViewID() int {
	for id := s.viewBase + 1; id <= s.viewBase+maxPanes+maxTermPanes; id++ {
		found := false
		for _, p := range s.panes {
			found = found || p.viewID == id
		}
		if !found {
			return id
		}
	}
	return 0
}

// canSplit reports whether the editor has something to show in another
// pane, and room for it.
func (s *State) canSplit() bool {
	return s.activePane().shownPath() != "" && s.filePaneCount() < maxPanes && len(s.panes) < maxPanes+maxTermPanes
}

// splitEditor opens a pane on zone's side of the active one showing the
// same file (or page) at the same place (⌘\ right, ⇧⌘\ down).
func (s *State) splitEditor(zone dropZone) {
	if !s.canSplit() {
		return
	}
	v := *s.activePane()
	v.viewID = s.nextPaneViewID()
	clone := v
	clone.tabs, clone.tabScroll, clone.shown = []paneTab{{path: v.shownPath(), live: v.shownTab().live}}, tabScroll{}, 0
	if f := s.currentFile(); f.ready() {
		f.openFile.doc.CopyView(s.activePane().viewID, clone.viewID)
	}
	s.addPane(s.pane, clone, zone == dropTop || zone == dropBottom, zone == dropLeft || zone == dropTop)
}

// addPane puts v in a new pane next to pane at (see splitBox.insert) and
// makes it the active one. Not yet split, the editor becomes pane 0.
func (s *State) addPane(at int, v paneState, down, before bool) {
	if len(s.panes) == 0 {
		s.panes, s.pane = []paneState{{viewID: s.viewBase + 1, shown: -1}}, 0
		if s.splits.empty() {
			s.splits = leafBox(0)
		} else {
			ref := s.splits.refs()[0]
			_ = s.splits.insertRef(ref, splitRef{Pane: 0}, false, true)
		}
		at = 0
	}
	if v.viewID == 0 {
		v.viewID = s.nextPaneViewID()
	}
	n := len(s.panes)
	s.panes = append(s.panes, v)
	s.splits.insertRef(splitRef{Pane: at}, splitRef{Pane: n}, down, before)
	s.pane = n
	if f := s.currentFile(); f.ready() {
		s.ensurePaneView(s.activePane(), f.openFile)
		f.openFile.doc.Checkpoint()
	}
	s.clampScroll()
	s.focus.Select(int(PaneEditor))
	s.lastEditorView = s.activePane().viewID
	s.lastEditorPath = s.activePane().shownPath()
}

// activatePane makes pane i the active one.
func (s *State) activatePane(i int) {
	if !s.split() || i == s.pane || i < 0 || i >= len(s.panes) {
		return
	}
	s.closeDiffSymbols(s.shownDiff())
	if s.paneBodies == nil {
		s.paneBodies = map[int]layout.Rect{}
	}
	s.paneBodies[s.pane] = s.editorBody
	for _, id := range []string{idTermBody, idTermBar} { // where a terminal is: the active pane's go by their bare IDs
		was, now := paneID(s.pane)+id, paneID(i)+id
		if r, ok := s.rects[id]; ok {
			s.rects[was] = r
			delete(s.rects, id)
		}
		if r, ok := s.rects[now]; ok {
			s.rects[id] = r
			delete(s.rects, now)
		}
	}
	s.pane = i
	if r, ok := s.paneBodies[i]; ok {
		s.useBody(r) // before the load, which keeps the scroll within it
	}
	if s.stripTabs != nil { // its strip, until the next layout
		s.stripTabs[idTabs] = s.stripTabs[paneID(i)+idTabs]
	}
	if s.rects != nil { // nil before the first layout: a file opened as the app starts
		s.rects[idTabs+".content"] = s.rects[paneID(i)+idTabs+".content"]
		s.rects[idTabs+".view"] = s.rects[paneID(i)+idTabs+".view"]
	}
	if s.activePane().terminal() != nil {
		s.showTerminal(s.activePane().terminal())
	} else {
		s.lastEditorView = s.activePane().viewID
		s.lastEditorPath = s.activePane().shownPath()
		s.focus.Select(int(PaneEditor))
	}
	if f := s.paneFileAt(i); f.ready() {
		s.ensurePaneView(s.activePane(), f.openFile)
		f.openFile.doc.Checkpoint()
	}
	s.clampScroll()
}

// activateNth makes the nth pane drawn, in reading order, active (⌘1 …
// ⌘4).
func (s *State) activateNth(n int) {
	if !s.split() {
		return
	}
	if order := s.workspaceTree().leaves(); n >= 0 && n < len(order) {
		s.activatePane(order[n])
	}
}

// closeActivePane removes the active pane (its last tab closed) and shows
// the one before it in reading order; one pane left is no split.
func (s *State) closeActivePane() {
	if !s.split() {
		return
	}
	i := s.pane
	order := s.splits.leaves()
	next := order[max(slices.Index(order, i)-1, 0)]
	if next == i {
		next = order[1]
	}
	s.closeDiffSymbols(s.shownDiff())
	s.removePane(i)
	if next > i {
		next--
	}
	s.pane = next
	if s.activePane().terminal() != nil {
		s.showTerminal(s.activePane().terminal())
	} else {
		s.lastEditorView = s.activePane().viewID
		s.lastEditorPath = s.activePane().shownPath()
		s.focus.Select(int(PaneEditor))
	}
	if f := s.paneFileAt(s.pane); f.ready() {
		s.ensurePaneView(s.activePane(), f.openFile)
		f.openFile.doc.Checkpoint()
	}
	s.clampScroll()
	if len(s.panes) == 1 {
		s.pane = 0
	}
}

// removePane takes pane i out of the panes and the splits; the caller
// picks the active pane after it.
func (s *State) removePane(i int) {
	if i >= 0 && i < len(s.panes) {
		viewID := s.panes[i].viewID
		for _, f := range s.files {
			f.doc.DropView(viewID)
		}
		s.forgetPane(viewID)
	}
	if p := s.clipboardPaste; p != nil && p.file != nil {
		switch {
		case p.pane == i:
			*p = pasteTarget{}
		case p.pane > i:
			p.pane--
		}
	}
	s.splits.removeRef(splitRef{Pane: i})
	clear(s.paneBodies) // renumbered; the next layout has them
	s.panes = append(s.panes[:i], s.panes[i+1:]...)
	if len(s.panes) == 0 {
		s.pane = 0
	} else if s.pane > i {
		s.pane--
	} else if s.pane == i {
		s.pane = min(i, len(s.panes)-1)
	}
}

// tabbed reports whether path has a tab in any pane (its buffer is kept).
func (s *State) tabbed(path string) bool {
	for _, v := range s.panes {
		for _, t := range v.tabs {
			if t.terminal == nil && t.path == path {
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
	if !ok {
		// The Settings page keeps its own IDs in any pane: a press on it
		// makes its pane active all the same (its wheel scrolls it where it
		// is, mouseSettings).
		if i, on := s.settingsPaneAt(*m); on && i != s.pane && m.Action == flatte.MousePress && !isWheel(m.Button) {
			s.activatePane(i)
		}
		return false
	}
	if i < 0 || i >= len(s.panes) || i == s.pane {
		return false
	}
	if isWheel(m.Button) {
		if tm := s.panes[i].terminal(); tm != nil {
			cur := s.terms.cur
			s.terms.cur = slices.Index(s.terms.list, tm)
			m.Target = idTermBody
			s.terminalPress(*m, flatte.Effects[State]{})
			s.terms.cur = cur
			return true
		}
		lines := m.ScrollLines()
		if !m.HasPrecise {
			lines *= wheelLines
		}
		if key, isDiff := diffOf(s.panes[i].shownPath()); isDiff {
			if dv := s.diffs[key]; dv != nil && !dv.loading && dv.err == nil {
				body := s.paneBodies[i]
				s.scrollDiffAt(dv, lines, s.sideBySideAt(body.W), body.H)
			}
			return true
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
	if v := s.paneView(i); v.file.ready() {
		v.scrollBy(lines)
	}
}

// workspaceArea draws both pane kinds in their shared split tree. Hidden
// terminal panes stay in state but are removed from this frame's tree.
func (s *State) workspaceArea(g bool, p *theme.Palette) layout.Node {
	tree := s.workspaceTree()
	if tree.empty() {
		tree = leafBox(0)
	}
	return splitLayout(tree, "", nil, g, s.paneLeaf(g, p))
}

// paneLeaf draws a split's pane, with a dragged tab's drop preview.
func (s *State) paneLeaf(g bool, p *theme.Palette) func(splitRef, layout.NodeBase) layout.Node {
	return func(ref splitRef, base layout.NodeBase) layout.Node {
		hint := tabDrop{}
		if d := s.drop; s.tabDrag.hold.moved && d.pane == ref.Pane {
			hint = d
		}
		pane := s.paneView(ref.Pane).node(g, p)
		box := layout.Col{NodeBase: base, Children: []layout.Node{pane}}
		return s.dropView(hint, box, g, p)
	}
}

func (s *State) workspaceTree() splitBox {
	if s.termsInWorkspace() {
		return s.splits
	}
	return s.withoutTerminalOnly(s.splits)
}

func (s *State) hasTerminalOnlyPane() bool {
	for i := range s.panes {
		if s.panes[i].terminalOnly() {
			return true
		}
	}
	return false
}

func (s *State) withoutTerminalOnly(b splitBox) splitBox {
	return withoutPanes(b, func(i int) bool {
		return i < 0 || i >= len(s.panes) || s.panes[i].terminalOnly()
	})
}

func (s *State) terminalOnlyPanes() []int {
	var out []int
	for _, i := range s.splits.leaves() {
		if i >= 0 && i < len(s.panes) && s.panes[i].terminalOnly() {
			out = append(out, i)
		}
	}
	return out
}

func (s *State) firstTerminalPane() int {
	if panes := s.terminalOnlyPanes(); len(panes) > 0 {
		return panes[0]
	}
	return -1
}

func (s *State) topRightTerminalPane() int {
	b := withoutPanes(s.splits, func(i int) bool { return i < 0 || i >= len(s.panes) || !s.panes[i].terminalOnly() })
	for !b.leaf() {
		if b.empty() {
			return -1
		}
		if b.Down {
			b = b.Kids[0]
		} else {
			b = b.Kids[len(b.Kids)-1]
		}
	}
	return b.Pane
}

func (s *State) borderBeforeTerminal(p int) ([]int, int, bool) {
	return s.splits.borderBeforePane(p)
}

// splitLayout draws one workspace box at path, with draggable borders.
func splitLayout(b splitBox, ids string, path []int, g bool, leaf func(splitRef, layout.NodeBase) layout.Node) layout.Node {
	base := layout.NodeBase{ID: ids + splitBoxPrefix + pathString(path), W: layout.Grow(1), H: layout.Grow(1)}
	if b.leaf() {
		return leaf(refOf(b), base)
	}
	kids := make([]layout.Node, 0, 2*len(b.Kids))
	for i, k := range b.Kids {
		kp := append(slices.Clip(path), i)
		if i > 0 {
			id := ids + splitBorderPrefix + pathString(path) + ":" + strconv.Itoa(i)
			if b.Down {
				kids = append(kids, hsplit(id, g))
			} else {
				kids = append(kids, vsplit(id, g))
			}
		}
		n := splitLayout(k, ids, kp, g, leaf)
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

// paneFile is what a pane shows for path before its file is loaded: the
// page, or the file loading (nothing for no path).
func paneFile(path string) *openFile {
	if path == "" || isPage(path) {
		return fileAt(path)
	}
	return loadingFile(path)
}

// loadPanes starts loading any file a pane shows that is not loaded or
// loading: one that came back from a session, or became a pane's through
// a dropped tab or a closed one.
func (s *State) loadPanes(fx flatte.Effects[State]) {
	for i := range s.panes {
		s.placeShown(i) // a tab shown without setCurrentFile (a terminal hidden, a tab dropped)
	}
	paths := make([]string, 0, len(s.panes))
	for _, v := range s.panes {
		if v.terminal() == nil {
			paths = append(paths, v.shownPath())
		}
	}
	for _, p := range paths {
		if p == "" || isPage(p) {
			continue
		}
		if _, ok := s.files[p]; ok || s.loadFailed[p] {
			continue
		}
		f := loadingFile(p)
		s.files[p] = f
		s.loadFile(p, fx)
	}
	for i := range s.panes {
		if f := s.files[s.panes[i].shownPath()]; f != nil && s.panes[i].terminal() == nil {
			s.ensurePaneView(&s.panes[i], f)
		}
	}
	s.syncStructure(fx) // after the loads: symbols and fold regions follow the file
}
