package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
)

// Layout IDs of the editor's tab strip.
const (
	idEditorSplit = "tabs.split"
	idTabs        = "tabs"
	tabPrefix     = "tab:"
	tabClosPrefix = "tabx:"
)

// editorTab is an open file's tab. A preview tab (a file looked at with a
// single click) is replaced by the next one; it is kept once the file is
// opened deliberately (double click, Enter, quick open), edited, or its tab
// double-clicked. At most one tab is a preview.
type editorTab struct {
	path    string
	preview bool
}

// tabIndex is path's tab, or -1.
func (s *State) tabIndex(path string) int {
	for i, t := range s.activeTabs() {
		if t.path == path {
			return i
		}
	}
	return -1
}

// openTab shows path in a tab: its own when it has one (kept, when keep),
// else a new one after the current tab — taking the preview's place when
// this is a preview too.
func (s *State) openTab(path string, keep bool, fx flatte.Effects[State]) {
	if i := s.tabIndex(path); i >= 0 {
		if keep {
			s.activeTabs()[i].preview = false
		}
		s.open(path, fx)
		return
	}
	t := editorTab{path: path, preview: !keep}
	switch p := s.previewIndex(); {
	case !keep && p >= 0:
		old := s.activeTabs()[p].path
		s.activeTabs()[p] = t
		s.dropFile(old, fx)
	default:
		at := len(s.activeTabs())
		if c := s.tabIndex(s.currentFile().path); c >= 0 {
			at = c + 1
		}
		s.setActiveTabs(append(s.activeTabs()[:at], append([]editorTab{t}, s.activeTabs()[at:]...)...))
	}
	s.open(path, fx)
}

// previewIndex is the preview tab, or -1.
func (s *State) previewIndex() int {
	for i, t := range s.activeTabs() {
		if t.preview {
			return i
		}
	}
	return -1
}

// keepTab makes path's tab a kept one (it was edited, say).
func (s *State) keepTab(path string) {
	if i := s.tabIndex(path); i >= 0 {
		s.activeTabs()[i].preview = false
	}
}

// dropFile forgets an open file's buffer (its tab went away), unless
// another pane has it open. Unsaved files are never dropped silently:
// closing asks first.
func (s *State) dropFile(path string, fx flatte.Effects[State]) {
	if p := s.clipboardPaste; p != nil && p.file != nil && p.pane == s.pane && p.file.path == path {
		*p = pasteTarget{}
	}
	if isPage(path) {
		s.dropDiff(path, fx)
		s.dropChanges(path)
		return
	}
	if f, ok := s.files[path]; ok && f.ready() && f.doc.Dirty() || s.tabbed(path) {
		return
	}
	delete(s.files, path)
}

// Close-tab alert buttons, as the quit alert's.
const (
	closeSave = iota
	closeDiscard
	closeCancel
)

// requestCloseTab closes tab i, first asking to save unsaved changes.
func (s *State) requestCloseTab(i int, fx flatte.Effects[State]) {
	if i < 0 || i >= len(s.activeTabs()) {
		return
	}
	path := s.activeTabs()[i].path
	f, ok := s.files[path]
	if !ok || !f.ready() || !f.doc.Dirty() {
		s.closeTab(path, fx)
		return
	}
	if s.confirmingQuit {
		return
	}
	s.confirmingQuit = true
	flatte.Alert(fx, "tab.close", flatte.AlertDialog{
		Title:   "Save changes to " + baseName(path) + " before closing?",
		Message: "Your changes will be lost if you don't save them.",
		Buttons: []string{"Save", "Don't Save", "Cancel"},
	}, func(s *State, button int, err error) {
		s.confirmingQuit = false
		f, ok := s.files[path]
		switch {
		case err != nil:
			s.notice = "Unsaved changes — save them (⌘S) before closing."
		case !ok:
		case button == closeSave:
			f.closeAfterSave = true
			s.saveFile(f, fx)
		case button == closeDiscard:
			delete(s.files, path)
			s.closeTab(path, fx)
		}
	})
}

// closeTab removes path's tab and buffer; the editor shows the tab beside
// it, or nothing when it was the last.
func (s *State) closeTab(path string, fx flatte.Effects[State]) {
	i := s.tabIndex(path)
	if i < 0 {
		return
	}
	s.setActiveTabs(append(s.activeTabs()[:i], s.activeTabs()[i+1:]...))
	s.dropFile(path, fx)
	if s.currentFile().path != path {
		return
	}
	if len(s.activeTabs()) == 0 {
		s.setCurrentFile(&openFile{})
		s.closeFind()
		s.closeActivePane() // a split pane goes with its last tab
		return
	}
	s.open(s.activeTabs()[min(i, len(s.activeTabs())-1)].path, fx)
}

// closeSavedTabs closes the tabs whose "Save" before closing has landed.
func (s *State) closeSavedTabs(fx flatte.Effects[State]) {
	for _, t := range append([]editorTab(nil), s.activeTabs()...) {
		f, ok := s.files[t.path]
		if !ok || !f.closeAfterSave || f.saving {
			continue
		}
		f.closeAfterSave = false
		if f.saveErr == nil && !f.doc.Dirty() {
			s.closeTab(t.path, fx)
		}
	}
}

// stepTab shows the tab d tabs along, wrapping.
func (s *State) stepTab(d int, fx flatte.Effects[State]) {
	n := len(s.activeTabs())
	if n < 2 {
		return
	}
	i := max(s.tabIndex(s.currentFile().path), 0)
	s.open(s.activeTabs()[((i+d)%n+n)%n].path, fx)
}

// tabClick handles a press on the tab strip; it reports whether it was one.
func (s *State) tabClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if rest, ok := strings.CutPrefix(m.Target, tabClosPrefix); ok {
		if i, err := strconv.Atoi(rest); err == nil {
			s.pointerClose(i, func() { s.requestCloseTab(i, fx) })
		}
		return true
	}
	if m.Target == idEditorSplit {
		s.splitEditor(dropRight)
		return true
	}
	rest, ok := strings.CutPrefix(m.Target, tabPrefix)
	if !ok {
		return m.Target == idTabs || m.Target == idTabs+".view" || m.Target == idTabs+".content"
	}
	i, err := strconv.Atoi(rest)
	if err != nil || i >= len(s.activeTabs()) {
		return true
	}
	switch m.Button {
	case flatte.MouseMiddle:
		s.pointerClose(i, func() { s.requestCloseTab(i, fx) })
	case flatte.MouseLeft:
		if m.Clicks == 2 {
			s.activeTabs()[i].preview = false
		}
		s.open(s.activeTabs()[i].path, fx)
		s.reveal(s.activeTabs()[i].path)
		s.tabDrag = tabDrag{at: i, top: float64(m.TargetRect.Y), bottom: float64(m.TargetRect.Y + m.TargetRect.H)}
		s.tabDrag.hold.press(m, moveDragThreshold)
	}
	return true
}

func (s *State) mouseTab(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Button != flatte.MouseLeft && m.Button != flatte.MouseMiddle {
		return false
	}
	if !s.tabClick(m, fx) {
		return false
	}
	s.focus.Select(int(PaneEditor))
	return true
}

// tabDrag is a tab held on the strip: where it is now and where the press
// was, in columns; moved once the pointer has gone far enough to be a drag.
type tabDrag struct {
	hold        pointerHold
	at          int
	top, bottom float64 // the strip's lines
}

// dragTab follows a held tab: past the middle of a neighbour, the tab
// takes its place (the tabs reorder live, as a browser's do).
func (s *State) dragTab(m flatte.MouseEvent) {
	g := &s.tabDrag
	x, _ := m.Point()
	if !g.hold.move(m) {
		return
	}
	s.activePane().tabScroll.hold = nil
	// Off the strip, the tab is headed for a pane or a new split.
	if _, y := m.Point(); y < g.top || y >= g.bottom {
		s.drop = s.dropAt(x, y)
		return
	}
	s.drop = tabDrop{}
	// The rects are the last layout's; after a move they are stale until
	// the next one, so a move waits for it.
	if g.at >= len(s.activeTabs()) || len(s.tabRects) != len(s.activeTabs()) {
		return
	}
	to := g.at
	for j, r := range s.tabRects {
		mid := float64(r.X) + float64(r.W)/2
		if j < g.at && x < mid && j < to {
			to = j
		}
		if j > g.at && x > mid {
			to = j
		}
	}
	if to == g.at {
		return
	}
	t := s.activeTabs()[g.at]
	s.setActiveTabs(slices.Delete(s.activeTabs(), g.at, g.at+1))
	s.setActiveTabs(slices.Insert(s.activeTabs(), to, t))
	g.at = to
	s.tabRects = s.tabRects[:0] // stale until the next layout
}

// tabsCrowded reports more tabs than fit at their names' width (as they
// were drawn, while held).
func (s *State) tabsCrowded() bool {
	return s.paneView(s.pane).tabsCrowded()
}

func (v paneView) tabsCrowded() bool {
	if h := v.pane.tabScroll.hold; h.of(len(v.pane.tabs)) {
		return h.crowded
	}
	return v.tabNameWidth() > 0
}

// tabStrip is the editor's tabs (kit.Tabs): the file name (italic while a
// preview), a close action or the unsaved dot in its place, the shown one
// active; the shown file's folder is at the far end.
func (s *State) tabStrip(g bool) layout.Node {
	return s.paneView(s.pane).tabStrip(g)
}

func (v paneView) tabNameWidth() int {
	avail := v.body.W - 2
	if avail <= 0 || len(v.pane.tabs) == 0 {
		return 0
	}
	need := 0
	for _, t := range v.pane.tabs {
		need += len([]rune(v.state.tabNameAt(t.path, v.pane.tabs))) + tabOverhead
	}
	if need <= avail {
		return 0
	}
	return max(avail/len(v.pane.tabs)-tabOverhead, 6)
}

func (v paneView) tabStrip(g bool) layout.Node {
	s := v.state
	crowded := v.tabsCrowded()
	// Only the pane with focus accents its active tab: other panes, and the
	// editor while focus is in the files or a terminal, mark it neutrally.
	strip := kit.Tabs{ID: v.id(idTabs), Active: -1, Fill: crowded, Unfocused: !v.focused(), Scroll: true, Offset: v.pane.tabScroll.off, Ground: paneBox.Fill, Plain: g}
	hold := v.pane.tabScroll.hold
	if hold.of(len(v.pane.tabs)) {
		strip.Held = hold.cols
	} else {
		hold = nil
	}
	for i, t := range v.pane.tabs {
		if t.path == v.file.path {
			strip.Active = i
		}
		tab := kit.Tab{
			ID: v.id(tabPrefix) + strconv.Itoa(i), Label: s.tabNameAt(t.path, v.pane.tabs), Italic: t.preview,
			Close: v.id(tabClosPrefix) + strconv.Itoa(i),
		}
		tab.KeepEnd = kit.NameEnd(tab.Label)
		if hold != nil {
			tab.W = s.tabW(hold.widths[i])
		}
		if f, ok := s.files[t.path]; ok && f.ready() && f.doc.Dirty() {
			tab.Modified = true
		}
		if g && !crowded { // crowded tabs keep the room for their names
			tab.Icon = layout.IconFile
			switch {
			case t.path == settingsTab:
				tab.Icon = layout.IconGear
			case strings.HasPrefix(t.path, diffPrefix), strings.HasPrefix(t.path, changesPrefix):
				tab.Icon = layout.IconSearch
			}
		}
		strip.Tabs = append(strip.Tabs, tab)
	}
	// After the tabs, in what they leave: the shown file's folder; at the
	// strip's far end, the split action.
	if dir := s.trail(v.file.path); dir != "" && !isPage(v.file.path) && !crowded {
		strip.Rest = stripFolder(dir, baseName(v.file.path), g)
	}
	if g && v.file.path != "" && len(s.panes) < maxPanes {
		strip.End = append(strip.End, kit.Action{ID: v.id(idEditorSplit), Icon: layout.IconSidebarRight, Glyph: "◫", Tooltip: "Split right  ⌘\\  (down: ⇧⌘\\)"}.Layout())
	}
	return strip.Layout()
}

// stripFolder is a file's folder, at the end of the room its tab strip's
// tabs leave: left out when that is too little to read, so it never takes
// the tabs' room.
func stripFolder(dir, file string, g bool) layout.Node {
	folder := []layout.Node{&layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1)}}}
	if g {
		folder = append(folder, layout.Icon{NodeBase: layout.NodeBase{W: layout.Points(14)}, Name: layout.IconFolder, Style: subtle})
	}
	folder = append(folder, layout.Label{Text: strings.ReplaceAll(dir, "/", " › "), Style: layout.TextStyle{Role: layout.TextMeta}, Truncate: true})
	return layout.Fit{
		Preferred: layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1, Tooltip: "The folder of " + file}, Align: layout.AlignCenter, Children: folder},
		Fallback:  &layout.Spacer{},
		MinWidth:  layout.Points(80).Cells(10),
	}
}

// tabName is a tab's label: the file name, with its folder when another
// tab has the same name.
func (s *State) tabName(path string) string {
	return s.tabNameAt(path, s.activeTabs())
}

func (s *State) tabNameAt(path string, tabs []editorTab) string {
	if path == settingsTab {
		return "Settings"
	}
	if key, ok := diffOf(path); ok {
		p, _ := splitDiffKey(key)
		if from := s.originName(p); from != "" {
			return baseName(p) + " (changes) · " + from
		}
		return baseName(p) + " (changes)"
	}
	if key, ok := changesOf(path); ok {
		dir, session, _ := strings.Cut(key, "\x00")
		if dir == s.rootAbs() && session == "" {
			return "Changes"
		}
		return "Changes · " + baseName(dir)
	}
	name := baseName(path)
	if from := s.originName(path); from != "" {
		name += " · " + from
		for _, t := range tabs {
			if t.path != path && baseName(t.path) == baseName(path) && s.originName(t.path) == from {
				return name + "/" + baseName(parentPath(path))
			}
		}
		return name
	}
	for _, t := range tabs {
		if t.path != path && baseName(t.path) == name {
			if dir := baseName(parentPath(path)); dir != "" {
				return name + " · " + dir
			}
			return name
		}
	}
	return name
}

// tabOverhead is a tab's cells besides its name in a terminal: its left
// padding, the gaps, and its close action (or ●).
const tabOverhead = 6

// tabNameWidth is the most cells a tab's name gets so every tab fits the
// strip (0: they fit as they are), at least a few characters each.
func (s *State) tabNameWidth() int {
	return s.paneView(s.pane).tabNameWidth()
}
