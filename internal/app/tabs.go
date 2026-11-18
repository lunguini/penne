package app

import (
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// Layout IDs of the editor's tab strip.
const (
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
		s.dropFile(old)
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
func (s *State) dropFile(path string) {
	if isPage(path) {
		s.dropDiff(path)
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
	s.dropFile(path)
	if s.file.path != path {
		return
	}
	if len(s.tabs) == 0 {
		s.file = &openFile{}
		s.find.open = false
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
			s.requestCloseTab(i, fx)
		}
		return true
	}
	rest, ok := strings.CutPrefix(m.Target, tabPrefix)
	if !ok {
		return m.Target == idTabs
	}
	i, err := strconv.Atoi(rest)
	if err != nil || i >= len(s.tabs) {
		return true
	}
	switch {
	case m.Button == flatte.MouseMiddle:
		s.requestCloseTab(i, fx)
	case m.Button == flatte.MouseLeft:
		if m.Clicks == 2 {
			s.tabs[i].preview = false
		}
		s.open(s.tabs[i].path, fx)
		s.reveal(s.tabs[i].path)
	}
	return true
}

// tabStrip is the editor's tabs: the file name (italic while a preview),
// ● when unsaved or ✕ to close, the shown one selected.
func (s *State) tabStrip(g bool) layout.Node {
	h := layout.Fixed(1)
	if g {
		h = layout.Points(34)
	}
	kids := make([]layout.Node, 0, len(s.tabs)+1)
	crowded := s.tabNameWidth() > 0 // more tabs than fit at their names' width
	for i, t := range s.tabs {
		cur := t.path == s.file.path
		st := subtle
		if cur {
			st = strong
		}
		st.Italic = t.preview
		var mark layout.Node = layout.Icon{NodeBase: layout.NodeBase{ID: s.id(tabClosPrefix) + strconv.Itoa(i), W: layout.Fixed(2), Box: layout.Box{Round: true, Interactive: true}}, Name: layout.IconClose, Text: "✕ ", Style: subtle}
		if f, ok := s.files[t.path]; ok && f.ready() && f.doc.Dirty() {
			mark = layout.Label{NodeBase: layout.NodeBase{ID: s.id(tabClosPrefix) + strconv.Itoa(i), W: layout.Fixed(2)}, Text: "● ", Style: subtle}
		}
		tabKids := []layout.Node{}
		if g && !crowded { // crowded tabs keep the room for their names
			icon := layout.IconFile
			switch {
			case t.path == settingsTab:
				icon = layout.IconGear
			case strings.HasPrefix(t.path, diffPrefix), strings.HasPrefix(t.path, changesPrefix):
				icon = layout.IconSearch
			}
			tabKids = append(tabKids, layout.Icon{NodeBase: layout.NodeBase{W: layout.Fixed(2)}, Name: icon, Style: subtle})
		}
		label := layout.Label{Text: s.tabName(t.path), Style: st, Truncate: true}
		tabW := layout.Auto()
		if crowded { // the tabs share the strip equally; long names end in …
			label.W, tabW = layout.Grow(1), layout.Grow(1)
		}
		tabKids = append(tabKids, label, mark)
		kids = append(kids, layout.Row{
			NodeBase: layout.NodeBase{ID: s.id(tabPrefix) + strconv.Itoa(i), W: tabW, H: h, PadLeft: 1, Gap: 1, Box: layout.Box{Selected: cur && s.idp == "", Round: true, Interactive: true}}, // only the active pane's shows selected
			Align:    layout.AlignCenter,
			Children: tabKids,
		})
	}
	// The shown file's folder, as a breadcrumb after the tabs.
	crumb := ""
	if dir := parentPath(s.file.path); dir != "" && !isPage(s.file.path) && !crowded {
		crumb = strings.ReplaceAll(dir, "/", " › ")
	}
	if !crowded {
		kids = append(kids, layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 2}, Text: crumb, Style: subtle, Truncate: true})
	}
	return layout.Row{NodeBase: layout.NodeBase{ID: s.id(idTabs), H: h, PadLeft: 1, PadRight: 1, Gap: 1}, Align: layout.AlignCenter, Children: kids}
}

// tabName is a tab's label: the file name, with its folder when another
// tab has the same name.
func (s *State) tabName(path string) string {
	if path == settingsTab {
		return "Settings"
	}
	if key, ok := diffOf(path); ok {
		p, _ := splitDiffKey(key)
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

// tabOverhead is a tab's cells besides its name: padding, icon, gaps, and
// its ✕ (or ●).
const tabOverhead = 7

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
