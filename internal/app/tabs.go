package app

import (
	"math"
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
	for i, t := range s.tabs {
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
			s.tabs[i].preview = false
		}
		s.open(path, fx)
		return
	}
	t := editorTab{path: path, preview: !keep}
	switch p := s.previewIndex(); {
	case !keep && p >= 0:
		old := s.tabs[p].path
		s.tabs[p] = t
		s.dropFile(old, fx)
	default:
		at := len(s.tabs)
		if c := s.tabIndex(s.file.path); c >= 0 {
			at = c + 1
		}
		s.tabs = append(s.tabs[:at], append([]editorTab{t}, s.tabs[at:]...)...)
	}
	s.open(path, fx)
}

// previewIndex is the preview tab, or -1.
func (s *State) previewIndex() int {
	for i, t := range s.tabs {
		if t.preview {
			return i
		}
	}
	return -1
}

// keepTab makes path's tab a kept one (it was edited, say).
func (s *State) keepTab(path string) {
	if i := s.tabIndex(path); i >= 0 {
		s.tabs[i].preview = false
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
	if i < 0 || i >= len(s.tabs) {
		return
	}
	path := s.tabs[i].path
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
	s.tabs = append(s.tabs[:i], s.tabs[i+1:]...)
	s.dropFile(path, fx)
	if s.file.path != path {
		return
	}
	if len(s.tabs) == 0 {
		s.file = &openFile{}
		s.closeFind()
		s.closeActivePane() // a split pane goes with its last tab
		return
	}
	s.open(s.tabs[min(i, len(s.tabs)-1)].path, fx)
}

// closeSavedTabs closes the tabs whose "Save" before closing has landed.
func (s *State) closeSavedTabs(fx flatte.Effects[State]) {
	for _, t := range append([]editorTab(nil), s.tabs...) {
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
	n := len(s.tabs)
	if n < 2 {
		return
	}
	i := max(s.tabIndex(s.file.path), 0)
	s.open(s.tabs[((i+d)%n+n)%n].path, fx)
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
	if err != nil || i >= len(s.tabs) {
		return true
	}
	switch {
	case m.Button == flatte.MouseMiddle:
		s.pointerClose(i, func() { s.requestCloseTab(i, fx) })
	case m.Button == flatte.MouseLeft:
		if m.Clicks == 2 {
			s.tabs[i].preview = false
		}
		s.open(s.tabs[i].path, fx)
		s.reveal(s.tabs[i].path)
		x, _ := m.Point()
		s.tabDrag = tabDrag{held: true, at: i, x: x, top: float64(m.TargetRect.Y), bottom: float64(m.TargetRect.Y + m.TargetRect.H)}
	}
	return true
}

// tabDrag is a tab held on the strip: where it is now and where the press
// was, in columns; moved once the pointer has gone far enough to be a drag.
type tabDrag struct {
	held, moved bool
	at          int
	x           float64
	top, bottom float64 // the strip's lines
}

// tabDragStart is how far, in columns, a held tab moves before it drags.
const tabDragStart = 0.5

// dragTab follows a held tab: past the middle of a neighbour, the tab
// takes its place (the tabs reorder live, as a browser's do).
func (s *State) dragTab(m flatte.MouseEvent) {
	g := &s.tabDrag
	x, _ := m.Point()
	if !g.moved && math.Abs(x-g.x) < tabDragStart {
		return
	}
	g.moved = true
	s.tabScroll.hold = nil
	// Off the strip, the tab is headed for a pane or a new split.
	if _, y := m.Point(); y < g.top || y >= g.bottom {
		s.drop = s.dropAt(x, y)
		return
	}
	s.drop = tabDrop{}
	// The rects are the last layout's; after a move they are stale until
	// the next one, so a move waits for it.
	if g.at >= len(s.tabs) || len(s.tabRects) != len(s.tabs) {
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
	t := s.tabs[g.at]
	s.tabs = slices.Delete(s.tabs, g.at, g.at+1)
	s.tabs = slices.Insert(s.tabs, to, t)
	g.at = to
	s.tabRects = s.tabRects[:0] // stale until the next layout
}

// tabsCrowded reports more tabs than fit at their names' width (as they
// were drawn, while held).
func (s *State) tabsCrowded() bool {
	if h := s.tabScroll.hold; h.of(len(s.tabs)) {
		return h.crowded
	}
	return s.tabNameWidth() > 0
}

// tabStrip is the editor's tabs (kit.Tabs): the file name (italic while a
// preview), a close action or the unsaved dot in its place, the shown one
// active; the shown file's folder is at the far end.
func (s *State) tabStrip(g bool) layout.Node {
	crowded := s.tabsCrowded()
	// Only the pane with focus accents its active tab: other panes, and the
	// editor while focus is in the files or a terminal, mark it neutrally.
	strip := kit.Tabs{ID: s.id(idTabs), Active: -1, Fill: crowded, Unfocused: s.focused() != PaneEditor, Scroll: true, Offset: s.tabScroll.off, Ground: paneBox.Fill, Plain: g}
	hold := s.tabScroll.hold
	if hold.of(len(s.tabs)) {
		strip.Held = hold.cols
	} else {
		hold = nil
	}
	for i, t := range s.tabs {
		if t.path == s.file.path {
			strip.Active = i
		}
		tab := kit.Tab{
			ID: s.id(tabPrefix) + strconv.Itoa(i), Label: s.tabName(t.path), Italic: t.preview,
			Close: s.id(tabClosPrefix) + strconv.Itoa(i),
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
	// At the strip's far end, apart from the tabs: the shown file's folder,
	// and the split action.
	if dir := s.trail(s.file.path); dir != "" && !isPage(s.file.path) && !crowded {
		if w, fits := s.folderRoom(); fits {
			folder := []layout.Node{&layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1)}}}
			if g {
				folder = append(folder, layout.Icon{NodeBase: layout.NodeBase{W: layout.Points(14)}, Name: layout.IconFolder, Style: subtle})
			}
			folder = append(folder, layout.Label{Text: strings.ReplaceAll(dir, "/", " › "), Style: layout.TextStyle{Role: layout.TextMeta}, Truncate: true})
			strip.End = append(strip.End, layout.Row{NodeBase: layout.NodeBase{W: w, Gap: 1, Tooltip: "The folder of " + baseName(s.file.path)}, Align: layout.AlignCenter, Children: folder})
		}
	}
	if g && s.canSplit() {
		strip.End = append(strip.End, kit.Action{ID: s.id(idEditorSplit), Icon: layout.IconSidebarRight, Glyph: "◫", Tooltip: "Split right  ⌘\\  (down: ⇧⌘\\)"}.Layout())
	}
	return strip.Layout()
}

// folderRoom is the width the shown file's folder may take at the strip's
// far end: what the tabs and the split action leave of the last layout,
// so the folder never takes the tabs' room (a tab it squeezed out of the
// strip's view could not be clicked). It does not fit when what is left is
// too little to read; before any layout, it takes what it needs.
func (s *State) folderRoom() (layout.Size, bool) {
	room, ok := s.stripRoom[s.id(idTabs)]
	if !ok {
		return layout.Size{}, true
	}
	if s.tabPoints {
		room -= 28 // the far end's padding and gap, and a margin
		return layout.Points(int(room)), room >= 80
	}
	room -= 4
	return layout.Fixed(int(room)), room >= 10
}

// tabName is a tab's label: the file name, with its folder when another
// tab has the same name.
func (s *State) tabName(path string) string {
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
		for _, t := range s.tabs {
			if t.path != path && baseName(t.path) == baseName(path) && s.originName(t.path) == from {
				return name + "/" + baseName(parentPath(path))
			}
		}
		return name
	}
	for _, t := range s.tabs {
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
	avail := s.editorBody.W - 2
	if avail <= 0 || len(s.tabs) == 0 {
		return 0
	}
	need := 0
	for _, t := range s.tabs {
		need += len([]rune(s.tabName(t.path))) + tabOverhead
	}
	if need <= avail {
		return 0
	}
	return max(avail/len(s.tabs)-tabOverhead, 6)
}
