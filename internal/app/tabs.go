package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
)

// Layout IDs of the shared pane tab strip.
const (
	idEditorSplit = "tabs.split"
	idTabs        = "tabs"
	idTabsFill    = "tabs.fill"
	tabPrefix     = "tab:"
	tabClosPrefix = "tabx:"
)

// paneTab is either a file or terminal tab. A file preview is replaced by
// the next one until it is kept; at most one file tab is a preview.
type paneTab struct {
	path     string
	preview  bool
	terminal *terminal
	// rendered shows a Markdown file as it reads (isMarkdown), scrolled to
	// mdScroll, instead of its source.
	rendered bool
	mdScroll glide
	mdAcross map[int]mdBlockScroll // code fences and tables, by source line
}

type mdBlockScroll struct {
	at    int
	wheel float64
}

// tabIndex is path's tab, or -1.
func (s *State) tabIndex(path string) int {
	for i, t := range s.activeTabs() {
		if t.terminal == nil && t.path == path {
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
	t := paneTab{path: path, preview: !keep, rendered: isMarkdown(path) && s.settings.cfg.Editor.MarkdownPreview}
	switch p := s.previewIndex(); {
	case !keep && p >= 0:
		old := s.activeTabs()[p].path
		s.activeTabs()[p] = t
		s.dropFile(old, fx)
	default:
		at := len(s.activeTabs())
		if p := s.activePane(); p.shown >= 0 && p.shown < len(p.tabs) {
			at = p.shown + 1
		}
		s.setActiveTabs(append(s.activeTabs()[:at], append([]paneTab{t}, s.activeTabs()[at:]...)...))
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
	if tm := s.activeTabs()[i].terminal; tm != nil {
		if n := slices.Index(s.terms.list, tm); n >= 0 {
			s.requestCloseTerminal(n, fx)
		}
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
			s.notice = "Unsaved changes — save them (" + s.chord(mSave) + ") before closing."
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
	wasShown := s.activePane().shown == i
	s.setActiveTabs(append(s.activeTabs()[:i], s.activeTabs()[i+1:]...))
	s.dropFile(path, fx)
	if !wasShown {
		return
	}
	if len(s.activeTabs()) == 0 {
		s.setCurrentFile(&openFile{})
		s.closeFind()
		s.closeActivePane() // a split pane goes with its last tab
		return
	}
	s.showPaneTab(s.pane, min(i, len(s.activeTabs())-1), fx)
}

// closeSavedTabs closes the tabs whose "Save" before closing has landed.
func (s *State) closeSavedTabs(fx flatte.Effects[State]) {
	for _, t := range append([]paneTab(nil), s.activeTabs()...) {
		if t.terminal != nil {
			continue
		}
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
	tabs := s.activeTabs()
	n := len(tabs)
	i := max(s.activePane().shown, 0)
	for range n { // past tabs hidden with the terminals
		i = ((i+d)%n + n) % n
		if !s.tabHidden(tabs[i]) {
			break
		}
	}
	if i != s.activePane().shown {
		s.showPaneTab(s.pane, i, fx)
	}
}

func (s *State) showPaneTab(p, i int, fx flatte.Effects[State]) {
	if p < 0 || p >= len(s.panes) || i < 0 || i >= len(s.panes[p].tabs) {
		return
	}
	tab := s.panes[p].tabs[i]
	s.pane = p
	s.panes[p].shown = i
	if tab.terminal != nil {
		s.showTerminal(tab.terminal)
		return
	}
	s.lastEditorView = s.panes[p].viewID
	s.lastEditorPath = tab.path
	s.open(tab.path, fx)
}

func (s *State) activateShownTab(p int) {
	if p < 0 || p >= len(s.panes) {
		return
	}
	if tm := s.panes[p].terminal(); tm != nil {
		s.showTerminal(tm)
		return
	}
	s.lastEditorView = s.panes[p].viewID
	s.lastEditorPath = s.panes[p].shownPath()
	s.focus.Select(int(PaneEditor))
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
		tab := s.activeTabs()[i]
		if m.Clicks == 2 && tab.terminal == nil {
			s.activeTabs()[i].preview = false
		}
		s.showPaneTab(s.pane, i, fx)
		if tab.terminal == nil {
			s.reveal(tab.path)
		}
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
	pane := s.activePane()
	shown := pane.tabs[pane.shown]
	t := s.activeTabs()[g.at]
	s.setActiveTabs(slices.Delete(s.activeTabs(), g.at, g.at+1))
	s.setActiveTabs(slices.Insert(s.activeTabs(), to, t))
	pane.shown = slices.IndexFunc(pane.tabs, func(tab paneTab) bool {
		return tab.path == shown.path && tab.terminal == shown.terminal
	})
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
	// Fit selects this branch while laying out the current frame. Keep its
	// marker only for a close hold, which must preserve the strip under the
	// pointer until the next leave event.
	_, ok := v.state.rects[v.id(idTabsFill)]
	return ok
}

// tabStrip is kit.Tabs for both kinds: file names and previews, or terminal
// titles and numbers; the shown tab is active.
func (s *State) tabStrip(g bool) layout.Node {
	return s.paneView(s.pane).tabStrip(g)
}

func (v paneView) tabStrip(g bool) layout.Node {
	hold := v.pane.tabScroll.hold
	if hold.of(len(v.pane.tabs)) {
		return v.tabStripLayout(g, hold.crowded, hold)
	}
	return layout.Fit{
		Preferred: v.tabStripLayout(g, false, nil),
		Fallback:  v.fillTabStrip(g),
	}
}

// fillTabStrip keeps kit.Tabs' equal-width variant in the frame only when
// the measured, natural-width strip no longer fits. Its marker tells close
// holds which policy was visible in the frame that received the click.
func (v paneView) fillTabStrip(g bool) layout.Node {
	return layout.Col{
		NodeBase: layout.NodeBase{ID: v.id(idTabsFill), W: layout.Grow(1), H: layout.BarSize(), NoPadding: true},
		Align:    layout.AlignStretch,
		Children: []layout.Node{v.tabStripLayout(g, true, nil)},
	}
}

func (v paneView) tabStripLayout(g, crowded bool, hold *tabHold) layout.Node {
	s := v.state
	// Only the pane with focus accents its active tab: other panes, and the
	// editor while focus is in the files or a terminal, mark it neutrally.
	strip := kit.Tabs{ID: v.id(idTabs), Active: -1, Fill: crowded, Unfocused: !v.focused(), Scroll: crowded || hold != nil, Offset: v.pane.tabScroll.off, Ground: v.state.paneFill(), Plain: g}
	if hold.of(len(v.pane.tabs)) {
		strip.Held = hold.cols
	}
	for i, t := range v.pane.tabs {
		if s.tabHidden(t) {
			continue // hidden with the terminals; IDs keep the tab's own index
		}
		if i == v.pane.shown {
			strip.Active = len(strip.Tabs)
		}
		tab := kit.Tab{ID: v.id(tabPrefix) + strconv.Itoa(i), Close: v.id(tabClosPrefix) + strconv.Itoa(i)}
		if t.terminal != nil {
			tab.Label = s.termTabName(t.terminal)
			chip := s.termNumber(t.terminal).(layout.Label) // a prompt before its number: a terminal, not a file
			chip.Text = "›" + chip.Text
			tab.Leading = []layout.Node{chip}
			if t.terminal.exited && t.terminal.err == nil {
				tab.Leading = append(tab.Leading, kit.Badge{Text: "!", Tone: kit.ToneWarning}.Layout())
				tab.KeepEnd = len(" (exited)")
			}
		} else {
			tab.Label, tab.Italic = s.tabNameAt(t.path, v.pane.tabs), t.preview
		}
		if tab.KeepEnd == 0 {
			tab.KeepEnd = kit.NameEnd(tab.Label)
		}
		if hold != nil {
			tab.W = s.tabW(hold.widths[i])
		}
		if f, ok := s.files[t.path]; t.terminal == nil && ok && f.ready() && f.doc.Dirty() {
			tab.Modified = true
		}
		if g && !crowded { // crowded tabs keep the room for their names
			if t.terminal != nil {
				tab.Icon = layout.IconTerminal
			} else {
				tab.Icon = layout.IconFile
				switch {
				case t.path == settingsTab:
					tab.Icon = layout.IconGear
				case strings.HasPrefix(t.path, diffPrefix), strings.HasPrefix(t.path, changesPrefix):
					tab.Icon = layout.IconSearch
				}
			}
		}
		strip.Tabs = append(strip.Tabs, tab)
	}
	// After the tabs, in what they leave: the shown file's folder; at the
	// strip's far end, the split action. The unfilled Fit branch is measured
	// with this room in place and drops it when the tabs need the width.
	if t := v.pane.shownTab(); t.terminal == nil && t.path != "" && !crowded {
		if dir := s.trail(t.path); dir != "" && !isPage(t.path) {
			strip.Rest = stripFolder(dir, baseName(t.path), g)
		}
	}
	if v.pane.hasTerminal() {
		strip.Trailing = []layout.Node{kit.Action{ID: v.id(idTermNew), Icon: layout.IconPlus, Glyph: "+", Tooltip: "New Terminal Here"}.Layout()}
	}
	if t := v.pane.shownTab(); t.terminal == nil && isMarkdown(t.path) && v.file.ready() {
		strip.End = append(strip.End, v.markdownToggle())
	}
	if g && v.pane.terminal() == nil && v.file.path != "" && s.filePaneCount() < maxPanes && len(s.panes) < maxPanes+maxTermPanes {
		strip.End = append(strip.End, kit.Action{ID: v.id(idEditorSplit), Icon: layout.IconSidebarRight, Glyph: "◫", Tooltip: "Split right  " + s.chord(mSplit) + "  (down: " + s.chord(mSplitDown) + ")"}.Layout())
	}
	return strip.Layout()
}

// stripFolder is a file's folder, at the end of the room its tab strip's
// tabs leave: left out when that is too little to read, so it never takes
// the tabs' room.
func stripFolder(dir, file string, g bool) layout.Node {
	folder := []layout.Node{&layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1)}}}
	if g {
		folder = append(folder, kit.Icon(layout.IconFolder, layout.ColorSecondary))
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

func (s *State) tabNameAt(path string, tabs []paneTab) string {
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
			if t.terminal == nil && t.path != path && baseName(t.path) == baseName(path) && s.originName(t.path) == from {
				return name + "/" + baseName(parentPath(path))
			}
		}
		return name
	}
	for _, t := range tabs {
		if t.terminal == nil && t.path != path && baseName(t.path) == name {
			if dir := baseName(parentPath(path)); dir != "" {
				return name + " · " + dir
			}
			return name
		}
	}
	return name
}

func (s *State) filePaneCount() int {
	n := 0
	for _, pane := range s.panes {
		if slices.ContainsFunc(pane.tabs, func(tab paneTab) bool { return tab.terminal == nil }) {
			n++
		}
	}
	return n
}
