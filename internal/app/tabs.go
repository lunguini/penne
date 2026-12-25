package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
)

// Layout IDs of the shared pane tab strip.
const (
	idEditorSplit = "tabs.split"
	idTabs        = "tabs"
	idTabsFill    = idTabs + ".fill"
	tabPrefix     = "tab:"
	tabClosPrefix = "tabx:"
)

// paneTab is either a file or terminal tab. A file preview is replaced by
// the next one until it is kept; at most one file tab is a preview.
type paneTab struct {
	path     string
	preview  bool
	terminal *terminal
	// live shows a Markdown file (isMarkdown) as it renders while it is
	// edited, instead of as plain source.
	live bool
	// pos is where the pane's view stood in the file when another tab
	// was shown (placeShown).
	pos *viewPos
	// restoredPos marks a saved position until its file load applies it.
	restoredPos bool
}

// tabIndex is path's tab, or -1.
func (s *State) tabIndex(path string) int {
	return s.paneTabIndex(s.pane, path)
}

// openTab shows path in a tab: its own when it has one (kept, when keep),
// else a new one after the current tab — taking the preview's place when
// this is a preview too. A terminal the active pane shows stays in view:
// the file goes to another pane (leaveTerminalPane).
func (s *State) openTab(path string, keep bool, fx flatte.Effects[State]) {
	if s.onboard.shown { // what is opened shows, not the welcome over it
		s.dismissWelcome(fx)
	}
	s.leaveTerminalPane(path)
	if i := s.tabIndex(path); i >= 0 {
		if keep {
			s.activeTabs()[i].preview = false
		}
		s.open(path, fx)
		return
	}
	t := paneTab{path: path, preview: !keep, live: isMarkdown(path) && !s.settings.cfg.Editor.MarkdownSource}
	s.reopened(path)
	s.takeView(&t)
	switch p := s.previewIndex(); {
	case !keep && p >= 0:
		old := s.activeTabs()[p].path
		s.keepView(s.activePane(), s.activeTabs()[p])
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
	s.settleWaits(fx) // while what the tab showed is still known
	if isPage(path) {
		s.dropDiff(path, fx)
		s.dropChanges(path, fx)
		s.dropHistory(path)
		s.dropMerge(path)
		s.dropOutput(path)
		return
	}
	if s.tabbed(path) {
		return
	}
	f, ok := s.files[path]
	if ok && s.openElsewhere(f) { // another window keeps the document, edits and all
		s.releaseViews(f.fileDoc)
	} else if ok && f.ready() && f.doc.Dirty() {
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
	if _, kept := s.restore.unsaved[path]; kept && (!ok || !f.ready()) {
		s.requestDropKept(path, fx)
		return
	}
	if ok && f.ready() && f.saveOut() && !s.openElsewhere(f) { // it goes once the save lands
		f.closeAfterSave = s.activePane().viewID
		return
	}
	if !ok || !f.ready() || !f.doc.Dirty() || s.openElsewhere(f) {
		s.closeTab(path, fx)
		return
	}
	if s.confirmingQuit {
		return
	}
	s.confirmingQuit = true
	view := s.activePane().viewID
	s.alert(fx, "tab.close", flatte.AlertDialog{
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
			f.closeAfterSave = view
			s.saveFile(f, fx)
		case button == closeDiscard:
			delete(s.files, path)
			s.closeTab(path, fx)
		}
	})
}

// requestDropKept closes the tab of edits kept from the last session that
// are not in a buffer (their file does not load, or not yet), asking
// first: closed, they are gone for good.
func (s *State) requestDropKept(path string, fx flatte.Effects[State]) {
	if s.confirmingQuit {
		return
	}
	s.confirmingQuit = true
	s.alert(fx, "tab.dropKept", flatte.AlertDialog{
		Title:   "Discard the unsaved changes to " + baseName(path) + "?",
		Message: "They were kept from the last session but could not be restored. Closing the tab discards them.",
		Buttons: []string{"Discard", "Cancel"},
	}, func(s *State, button int, err error) {
		s.confirmingQuit = false
		if err != nil || button != 0 {
			return
		}
		delete(s.restore.unsaved, path)
		s.closeTab(path, fx)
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
	s.keepView(s.activePane(), s.activeTabs()[i])
	s.noteClosed(i)
	s.setActiveTabs(append(s.activeTabs()[:i], s.activeTabs()[i+1:]...))
	s.dropFile(path, fx)
	if !wasShown {
		return
	}
	if len(s.activeTabs()) == 0 {
		s.setCurrentFile(fileAt(""))
		s.closeFind()
		s.closeActivePane() // a split pane goes with its last tab
		return
	}
	i = min(i, len(s.activeTabs())-1)
	if p := s.activePane(); !s.terms.open && p.fileNear(i) < 0 {
		// Only terminals are left, hidden: the pane keeps them for when
		// they show again and leaves the view.
		p.hidden = p.tabs[i].terminal
		s.setCurrentFile(fileAt(""))
		s.closeFind()
		s.leaveHiddenPane()
		return
	}
	if !s.terms.open {
		i = s.activePane().fileNear(i)
	}
	s.showPaneTab(s.pane, i, fx)
}

// closeSavedTabs closes the tabs whose save before closing has landed, in
// the active pane, asking about what was typed since; one asked in a pane
// the user has left since stays open.
func (s *State) closeSavedTabs(fx flatte.Effects[State]) {
	for _, f := range s.files {
		if f.closeAfterSave == 0 || f.saveOut() {
			continue
		}
		view := f.closeAfterSave
		f.closeAfterSave = 0
		if f.saveErr == nil && f.ready() && view == s.activePane().viewID {
			s.requestCloseTab(s.tabIndex(f.path), fx)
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

// showPaneTab shows pane p's tab i and makes the pane active; a tab
// hidden with the terminals stays hidden.
func (s *State) showPaneTab(p, i int, fx flatte.Effects[State]) {
	if p < 0 || p >= len(s.panes) || i < 0 || i >= len(s.panes[p].tabs) || s.tabHidden(s.panes[p].tabs[i]) {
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
	if m.Target == idEditorSplit {
		s.splitEditor(dropRight)
		return true
	}
	if !strings.HasPrefix(m.Target, tabPrefix) && !strings.HasPrefix(m.Target, tabClosPrefix) {
		return m.Target == idTabs || m.Target == idTabs+".view" || m.Target == idTabs+".content"
	}
	// Let TabStrip interpret a press on a visible tab. The pane owns selection
	// and document lifetime; Penne's pointer hold handles cross-pane drags.
	tabs, indices, active := s.paneView(s.pane).visibleTabs()
	control := flatui.TabStrip{Active: active}
	control.SetTabs(tabs)
	change, used := control.Handle(m)
	if !used {
		return true
	}
	if change.Kind == flatui.TabClose {
		i := indices[change.Index]
		s.pointerClose(i, func() { s.requestCloseTab(i, fx) })
		return true
	}
	i := indices[control.Active]
	tab := s.activeTabs()[i]
	if m.Clicks == 2 && tab.terminal == nil {
		s.activeTabs()[i].preview = false
	}
	s.showPaneTab(s.pane, i, fx)
	if tab.terminal == nil {
		s.follow(tab.path)
	}
	x, y := m.Point()
	s.tabDrag = tabDrag{at: i, rect: m.TargetRect, x: x, y: y}
	s.tabDrag.hold.press(m, moveDragThreshold)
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

// tabDrag is a tab held on the strip: which one, the tab as it was pressed
// (the ghost's size), and where the pointer is; moved once it has gone far
// enough to be a drag.
type tabDrag struct {
	hold   pointerHold
	at     int
	rect   layout.Rect // the tab at press: the ghost's size
	x, y   float64     // the pointer, in cells
	settle pause       // the wait for the split preview
}

// dragTab follows a held tab: where it would land (a slot in a strip, or a
// pane zone) is recomputed from the pointer on every move. The tabs stay
// put until the drop, so the rects the drag began with stay true.
func (s *State) dragTab(m flatte.MouseEvent, fx flatte.Effects[State]) {
	g := &s.tabDrag
	if !g.hold.move(m) {
		return
	}
	x, y := m.Point()
	g.x, g.y = x, y
	s.drop = s.dropAt(x, y)
	s.settleDrop(fx)
}

// cancelTabDrag ends a drag without dropping anything.
func (s *State) cancelTabDrag() {
	s.cancelDropSettle()
	s.tabDrag, s.drop = tabDrag{}, tabDrop{}
}

// tabFace is a tab's label and whether it is a preview.
func (s *State) tabFace(t paneTab, tabs []paneTab) (string, bool) {
	if t.terminal != nil {
		return s.termTabName(t.terminal), false
	}
	return s.tabNameAt(t.path, tabs), t.preview
}

// tabIcon is a tab's icon: a terminal's, a page's, or a file's.
func (s *State) tabIcon(t paneTab) layout.IconName {
	if t.terminal != nil {
		return layout.IconTerminal
	}
	switch {
	case t.path == settingsTab:
		return layout.IconGear
	case t.path == outputTab, t.path == serverLogTab:
		return layout.IconTerminal
	case strings.HasPrefix(t.path, historyPrefix+"\x01"), localDiffTab(t.path):
		return layout.IconClock // Penne's kept versions, not version control's
	case strings.HasPrefix(t.path, diffPrefix), strings.HasPrefix(t.path, changesPrefix), strings.HasPrefix(t.path, historyPrefix), strings.HasPrefix(t.path, mergePrefix):
		return layout.IconBranch // its changes in version control; a magnifier is Find in Files
	}
	return fileIcon(t.path)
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
	// AutoFill reports the branch selected for this frame. A pointer close
	// hold preserves it until the next leave event.
	_, ok := v.state.rects[v.id(idTabsFill)]
	return ok
}

// visibleTabs projects the pane's tabs onto the shared UI strip. The indices
// map its visible order back to the pane, where hidden terminals still live.
func (v paneView) visibleTabs() (tabs []kit.Tab, indices []int, active int) {
	active = -1
	for i, t := range v.pane.tabs {
		if v.state.tabHidden(t) {
			continue
		}
		if i == v.pane.shown {
			active = len(tabs)
		}
		tabs = append(tabs, kit.Tab{ID: v.id(tabPrefix) + strconv.Itoa(i), Close: v.id(tabClosPrefix) + strconv.Itoa(i)})
		indices = append(indices, i)
	}
	return tabs, indices, active
}

// tabStrip is kit.Tabs for both kinds: file names and previews, or terminal
// titles and numbers; the shown tab is active.
func (s *State) tabStrip(g bool) layout.Node {
	return s.paneView(s.pane).tabStrip(g)
}

func (v paneView) tabStrip(g bool) layout.Node {
	hold := v.pane.tabScroll.hold
	if !hold.of(len(v.pane.tabs)) {
		hold = nil
	}
	return v.tabStripLayout(g, hold)
}

func (v paneView) tabStripLayout(g bool, hold *tabHold) layout.Node {
	s := v.state
	crowded := hold != nil && hold.crowded
	// Only the pane with focus accents its active tab: other panes, and the
	// editor while focus is in the files or a terminal, mark it neutrally.
	tabs, indices, active := v.visibleTabs()
	strip := kit.Tabs{ID: v.id(idTabs), Tabs: tabs, Active: active, AutoFill: hold == nil, Unfocused: !v.focused(), Scroll: hold != nil, Offset: v.pane.tabScroll.off, Ground: v.state.paneFill()}
	if hold != nil {
		strip.Held = hold.cols
	}
	if d := s.drop; s.tabDrag.hold.moved && d.zone == dropStrip && d.pane == v.index {
		slot := d.slot
		strip.InsertAt = &slot // the dragged tab's insertion line
	}
	open := s.allTabs()
	for j, i := range indices {
		t, tab := v.pane.tabs[i], &strip.Tabs[j]
		if t.terminal != nil {
			chip := s.termNumber(t.terminal).(layout.Label)
			if !g || crowded { // no terminal icon: a prompt before its number says it is a terminal, not a file
				chip.Text = "›" + chip.Text
			}
			tab.Leading = []layout.Node{chip}
			if t.terminal.exited && t.terminal.err == nil {
				tab.Leading = append(tab.Leading, kit.Badge{Text: "!", Tone: kit.ToneWarning}.Layout())
				tab.KeepEnd = len(" (exited)")
			}
		}
		tab.Label, tab.Italic = s.tabFace(t, open)
		if tab.KeepEnd == 0 {
			tab.KeepEnd = nameEnd(tab.Label)
		}
		if hold != nil {
			tab.W = s.tabW(hold.widths[i])
		}
		if f, ok := s.files[t.path]; t.terminal == nil && ok && f.ready() && f.doc.Dirty() {
			tab.Modified = true
		}
		if g && !crowded { // crowded tabs keep the room for their names
			tab.Icon = s.tabIcon(t)
			if t.terminal == nil && !isPage(t.path) {
				tab.IconColor = s.fileIconColor(t.path)
			}
		}
	}
	if hold == nil && len(strip.Tabs) > 0 {
		strip.Scroll = true // AutoFill uses it only for its equal-width branch.
	}
	// After the tabs, in what they leave: in a terminal without breadcrumbs,
	// the shown file's folder (a window has it in the status bar); at the
	// strip's far end, the split action. AutoFill measures the folder with the natural tabs
	// and drops it when the filled branch is selected.
	if t := v.pane.shownTab(); !g && t.terminal == nil && t.path != "" && !crowded {
		above, below := s.crumbsAt()
		if dir := s.trail(t.path); dir != "" && !isPage(t.path) && !above && !below {
			strip.Rest = stripFolder(dir, baseName(t.path))
		}
	}
	if v.pane.hasTerminal() {
		strip.Trailing = []layout.Node{kit.Action{ID: v.id(idTermNew), Icon: layout.IconPlus, Glyph: "+", Tooltip: s.tip("New Terminal Here", mNewTerm)}.Layout()}
	}
	strip.End = append(strip.End, v.problemsWidget()...)
	if v.liveable() {
		strip.End = append(strip.End, v.markdownToggle())
	}
	if g && v.pane.terminal() == nil && v.file.path != "" && s.filePaneCount() < maxPanes && len(s.panes) < maxPanes+maxTermPanes {
		strip.End = append(strip.End, kit.Action{ID: v.id(idEditorSplit), Icon: layout.IconSidebarRight, Glyph: "◫", Tooltip: s.splitTip()}.Layout())
	}
	return strip.Layout()
}

// stripFolder is a file's folder, at the end of the room its tab strip's
// tabs leave: left out when that is too little to read, so it never takes
// the tabs' room.
func stripFolder(dir, file string) layout.Node {
	folder := []layout.Node{&layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1)}}}
	folder = append(folder, layout.Label{Text: strings.ReplaceAll(dir, "/", " › "), Style: layout.TextStyle{Role: layout.TextMeta}, Truncate: true})
	return layout.Fit{
		Preferred: layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1, Tooltip: "The folder of " + file}, Align: layout.AlignCenter, Children: folder},
		Fallback:  &layout.Spacer{},
		MinWidth:  layout.Points(80).Cells(10),
	}
}

// tabName is a tab's label: the file name, after the folder that tells it
// from the others open with that name, in any pane (distinctName).
func (s *State) tabName(path string) string {
	return s.tabNameAt(path, s.allTabs())
}

// allTabs are every pane's tabs.
func (s *State) allTabs() []paneTab {
	if len(s.panes) == 1 {
		return s.panes[0].tabs
	}
	var out []paneTab
	for _, p := range s.panes {
		out = append(out, p.tabs...)
	}
	return out
}

// tabFiles are the files that tabs show, a page's (a diff, a history, a
// merge) by the file it is about.
func tabFiles(tabs []paneTab) []string {
	var out []string
	for _, t := range tabs {
		p := t.path
		if key, ok := diffOf(p); ok {
			p, _ = splitDiffKey(key)
		} else if key, ok := historyOf(p); ok {
			p, _, _ = strings.Cut(strings.TrimPrefix(key, "\x01"), "\x00")
		} else if of, ok := strings.CutPrefix(p, mergePrefix); ok {
			p = of
		} else if isPage(p) {
			continue
		}
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// distinctName is path's name, after the nearest folder that tells it from
// every other of files with that name: "login/index.vue", "api/…/index.ts",
// or more of the path where no one folder does.
func distinctName(path string, files []string) string {
	name := baseName(path)
	folders := func(p string) []string { // the nearest first
		dirs := strings.Split(strings.Trim(parentPath(p), "/"), "/")
		slices.Reverse(dirs)
		return dirs
	}
	var others [][]string
	for _, f := range files {
		if f != path && baseName(f) == name {
			others = append(others, folders(f))
		}
	}
	dirs := folders(path)
	if len(others) == 0 || dirs[0] == "" {
		return name
	}
	for i, dir := range dirs {
		if slices.ContainsFunc(others, func(o []string) bool { return i < len(o) && o[i] == dir }) {
			continue
		}
		if i > 0 {
			dir += "/…"
		}
		return dir + "/" + name
	}
	n := len(dirs)
	for i := 1; i < len(dirs); i++ {
		if !slices.ContainsFunc(others, func(o []string) bool { return i <= len(o) && slices.Equal(o[:i], dirs[:i]) }) {
			n = i
			break
		}
	}
	dirs = dirs[:n]
	slices.Reverse(dirs)
	return strings.Join(dirs, "/") + "/" + name
}

// distinctNames is distinctName for each of files among them all.
func distinctNames(files []string) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = distinctName(f, files)
	}
	return out
}

// nameEnd is what a cut-off tab label keeps at its end: the extension, but
// not after a folder, which is what tells the tab from another.
func nameEnd(label string) int {
	if strings.Contains(label, "/") {
		return 0
	}
	return kit.NameEnd(label)
}

func (s *State) tabNameAt(path string, tabs []paneTab) string {
	if path == settingsTab {
		return "Settings"
	}
	if path == outputTab {
		return "Commit Output"
	}
	if path == serverLogTab {
		return s.serverLog.name + " Log"
	}
	if key, ok := diffOf(path); ok {
		p, rev := splitDiffKey(key)
		name := distinctName(p, tabFiles(tabs))
		if _, _, ok := filesOf(rev); ok || strings.HasPrefix(rev, clipRevPrefix) {
			return name + " (diff)"
		}
		switch rev {
		case indexRev:
			return name + " (unstaged)"
		case stagedRev:
			return name + " (staged)"
		}
		if c := commitOf(rev); c != "" {
			return name + " @ " + shortRev(c)
		}
		_, plain, reviewed := branchRevOf(rev)
		switch from, to, pair := revPair(rev); { // versions compared (history.go, compare.go)
		case reviewed:
		case pair:
			return name + " @ " + shortRev(from) + " ↔ " + shortRev(to)
		case strings.HasPrefix(plain, "refs/"):
			return name + " ↔ " + shortRef(plain)
		case len(plain) >= 40 && !strings.ContainsAny(plain, ":/") && !s.listedAgainst(plain):
			return name + " ↔ " + shortRev(plain)
		}
		if t, _, ok := localOf(rev); ok {
			return name + " · Local " + t.Local().Format("15:04")
		}
		what := " (changes)"
		_, _, session := sessionOf(rev)
		if _, _, branch := branchRevOf(rev); session || branch {
			what = " (review)"
		}
		if from := s.originName(p); from != "" {
			what += " · " + from
		}
		return name + what
	}
	if key, ok := historyOf(path); ok {
		return historyName(key, tabFiles(tabs))
	}
	if p, ok := strings.CutPrefix(path, mergePrefix); ok {
		return "Merge · " + distinctName(p, tabFiles(tabs))
	}
	if key, ok := changesOf(path); ok {
		if _, id, ok := strings.Cut(key, reviewSep); ok {
			return "Review · " + branchReviewName(id)
		}
		if _, ref, ok := strings.Cut(key, againstSep); ok {
			if cl := s.changes[key]; cl != nil && cl.name != "" {
				ref = cl.name
			}
			return "Compare · " + ref
		}
		dir, session, _ := strings.Cut(key, "\x00")
		if dir == s.rootAbs() && session == "" {
			return "Changes"
		}
		return "Changes · " + baseName(dir)
	}
	from := s.originName(path)
	if from == "" {
		return distinctName(path, tabFiles(tabs))
	}
	var near []string // of the same place
	twin := false     // one of another place has the name
	for _, p := range tabFiles(tabs) {
		switch {
		case baseName(p) != baseName(path) || p == path:
		case s.originName(p) == from:
			near = append(near, p)
		default:
			twin = true
		}
	}
	name := distinctName(path, near)
	if twin {
		return from + " · " + name
	}
	return name + " · " + from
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
