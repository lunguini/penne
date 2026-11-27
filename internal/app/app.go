// Package app is Penne's single Flatte application: one State, Handle, and a
// pure View. Services report back through named StateUpdates.
package app

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// Pane identifies a focusable region, in focus-ring order.
type Pane int

const (
	PaneTree Pane = iota
	PaneEditor
	PaneSessions
	PaneTerminal // the terminal panel; skipped by Tab while it is hidden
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
	case PaneTerminal:
		return "terminal"
	}
	return "?"
}

// State is the whole application state.
type State struct {
	root                  string
	autoSaving            autoSave // the pending auto-save after a delay
	appearance            flatte.Appearance
	focus                 flatui.FocusRing
	editorRows            int                 // visible code lines, from the last LayoutEvent
	editorBody            layout.Rect         // the code view's rect, from the last LayoutEvent
	folders               []*folder           // other projects' folders in the tree
	checking              bool                // files on disk are being looked at
	reloadCleanAfterCheck bool                // a branch was switched during that: look again
	treeEpoch             uint64              // folder reads made before a file operation are stale
	jumps                 map[string]place    // where files being opened are to show, by path
	paneBodies            map[int]layout.Rect // the other panes' code views, by pane, likewise
	dragging              bool                // a selection drag in the code view is in progress
	fieldDrag             *flatui.TextField   // the field where a selection drag began
	barDrag               bool                // the editor's scroll bar is held
	barXDrag              bool                // its sideways one is
	acrossWheel           float64             // sideways scrolling not yet a column
	tabDrag               tabDrag             // a tab held to reorder the strip
	tabScroll             tabScroll           // and how far its strip is scrolled
	termDrag              termDrag            // a terminal's tab held
	// stripTabs is each tab strip's tabs' widths in the last layout, by the
	// strip's ID: points (tabPoints) or cells.
	stripTabs map[string][]float64
	tabPoints bool
	// stripRoom is each editor tab strip's width besides its tabs and split
	// action in the last layout, in the same units: the folder's room.
	stripRoom  map[string]float64
	tabRects   []layout.Rect                   // the active pane's tabs, from the last layout
	treeWheel  float64                         // trackpad scrolling over the tree not yet a whole row
	treeFrac   float64                         // and how far past its top row the tree is, 0 ≤ treeFrac < 1 (a window)
	treeRowPts float64                         // a tree row's height in points (a window)
	line       float64                         // a window's line height in points; 0 in a terminal
	faces      map[layout.Face]layout.CellSize // each grid face's cell in points (a window); nil in a terminal
	pointRects map[string]layout.PointRect     // the rects of rects, in points (a window)
	stepWheel  float64                         // the same over the code, with line-by-line scrolling
	termMouse  flatte.MouseButton              // a button pressed over a terminal that asked for the mouse, until released
	// termSelecting: a text selection drag in the terminal; termBarDrag: its
	// scroll bar is held.
	termSelecting, termBarDrag bool
	treeRows                   int // visible tree rows, from the last LayoutEvent

	scanning    bool
	scanRunning bool // a workspace tree scan is in flight, including manual refresh
	scanErr     error
	tree        flatui.Tree
	entries     workspace.Entry          // scanned tree: the source the tree widget is built from
	dirs        map[string]bool          // tree IDs that are directories
	expandable  map[string]bool          // tree directories with children
	ignored     map[string]bool          // tree IDs gitignore rules exclude (shown dimmed)
	repos       map[string]bool          // tree IDs that are the top of a git repository
	gitStates   map[string]vcs.FileState // tree IDs changed in git, folders the strongest inside
	pending     map[string]bool          // ignored folders whose children are not read yet
	loading     map[string]bool          // pending folders being read now
	fileCount   int
	truncated   bool
	treeWatch   treeWatchState

	file              *openFile              // the file in the editor; an empty placeholder when none
	files             map[string]*openFile   // every open file by path, so edits survive switching
	wraps             *wrapCache             // wrapped lines' rows (soft wrap), shared by every pane
	tabs              []editorTab            // the editor's tabs, in order; s.file is one of them
	agents            agentState             // agent sessions reported by their hooks
	settings          settingsState          // the user's settings and the Settings page
	diffs             map[string]*diffView   // open diff tabs by the file they show
	changes           map[string]*changeList // open changes tabs by the folder they list
	branches          branchesState
	branchesSeen      map[string]vcs.BranchState // by project, as last listed
	branchWriteActive bool
	// active is the project the window is about ("": the workspace); seen
	// are the tree row and file it last followed.
	active, seenCursor, seenFile string
	treeEdit                     *treeEdit       // a file or folder name being edited in the tree
	fileOp                       *treeOperation  // the one tree file operation in progress
	emptyDirs                    map[string]bool // empty folders created in this session stay expandable
	// diffUnified: diffs show unified even where side by side fits.
	diffUnified bool
	// diffText: show only the line diff (semantic display is the default).
	diffText bool
	// panes are the editor's split panes (none: not split), arranged by
	// splits; pane is the active one, whose live state is s.tabs and
	// s.file (its entry is stale until another pane becomes active).
	panes  []editorView
	pane   int
	splits splitBox
	// splitDrag is a border between split panes held; splitRects are the
	// split boxes' rects from the last layout, by ID.
	splitDrag  splitDrag
	splitRects map[string]layout.Rect
	drop       tabDrop         // where a tab dragged off the strip would land
	loadFailed map[string]bool // files whose last load failed: opened again only on request
	idp        string          // the layout ID prefix of the pane being drawn ("" the active one)

	confirmingQuit bool // the unsaved-changes alert is up
	quitAfterSave  bool // "Save All" chosen: quit once every save lands
	// switchAfterSave: "Save All" chosen before opening another folder,
	// opened once every save lands.
	switchAfterSave *switchTarget
	openOnScan      string // a file to open once the workspace scan lands
	notice          string // a one-line message for the status bar; cleared by the next key
	find            findState
	quick           quickOpen
	language        languagePicker
	terms           terminals
	clipboardPaste  *pasteTarget

	hideTree, hideSessions bool                // panes the user hid (View menu, toolbar)
	toolSides              map[string]toolSide // side panes the user moved, by tool ID
	railDrag               railDrag            // a side bar button held
	wide                   bool                // the frame is wide enough for the sessions pane
	frameW, frameH         int                 // the frame, in cells (columns and lines)
	sizes                  sizes
	restore                restoring              // the workspace's state, kept and put back
	panics                 panicState             // the caught-error alert
	rects                  map[string]layout.Rect // laid-out panes the splitters measure
	recent                 []string               // opened files, most recent first (quick open)
}

// New returns the state for a workspace rooted at root.
func New(root string) *State {
	s := &State{root: root, appearance: flatte.AppearanceDark, dirs: map[string]bool{}, scanning: true, file: &openFile{}, files: map[string]*openFile{}, wraps: &wrapCache{}, diffs: map[string]*diffView{}, changes: map[string]*changeList{}, wide: true}
	s.focus.SetCount(int(paneCount))
	return s
}

// NewScanned returns the state for root with the scan and current branch
// already applied and, when open is not empty, that file loaded — synchronously,
// for snapshots and screenshots that render a single first frame.
func NewScanned(root, open string) *State {
	s := New(root)
	s.applyScan(workspace.Scan(root, 0))
	if branch, err := vcs.Head(context.Background(), root); err == nil {
		s.branches = branchesState{workspace: root, info: branch}
	}
	if open != "" {
		lang, _ := s.languageFor(open)
		l, err := loadFile(context.Background(), root, open, lang)
		s.file = l.openFile(open, err, s.tabStops())
		if err == nil {
			s.files[open] = s.file
			s.tabs = []editorTab{{path: open}}
		}
		s.focus.Select(int(PaneEditor))
		s.reveal(open)
	}
	return s
}

// reveal expands path's folders and puts the tree cursor on it.
func (s *State) reveal(path string) {
	// Expand ancestors top-down: a folder is only visible (and
	// expandable) once its parent is open.
	var ancestors []string
	for p := parentPath(path); p != ""; p = parentPath(p) {
		ancestors = append(ancestors, p)
	}
	if len(s.folders) > 0 && !filepath.IsAbs(path) {
		ancestors = append(ancestors, rootID)
	}
	for i := len(ancestors) - 1; i >= 0; i-- {
		s.expand(ancestors[i])
	}
	s.selectTreeID(path)
}

func (s *State) expand(id string) {
	for _, r := range s.tree.VisibleRows() {
		if r.ID == id && r.Expandable && !r.Expanded {
			s.tree.Toggle(id)
		}
	}
}

// App wires the state into a Flatte application.
func App(s *State) flatte.App[State] {
	return flatte.App[State]{State: s, Init: Init, Handle: Handle, View: View, Menus: Menus, ContextMenu: ContextMenu,
		Panic: func(s *State, p flatte.Panic, fx flatte.Effects[State]) { s.onPanic(p, fx) }}
}

// Init starts the workspace scan.
func Init(s *State, fx flatte.Effects[State]) {
	s.scan(fx)
	s.loadSettings(fx)
	s.startAgents(fx)
	s.watchDisk(fx)
	s.watchBranches(fx)
	s.watchTree(fx)
	s.watchGitStatus(fx)
}

func (s *State) applyScan(t workspace.Tree, err error) {
	s.scanning = false
	s.scanErr = err
	if err != nil {
		return
	}
	s.entries = t.Root
	s.rebuildTree()
	s.fileCount, s.truncated = t.Count, t.Truncated
}

// rebuildTree derives the tree widget and its lookup maps from s.entries,
// the one source of truth for the file tree. Expansion and the cursor's
// item survive.
func (s *State) rebuildTree() {
	s.cancelTreeWatch()
	s.treeWatch.revision++
	cursor := s.tree.CursorID()
	rows := s.tree.VisibleRows()
	expanded := map[string]bool{}
	for _, row := range rows {
		if row.Expanded {
			expanded[row.ID] = true
		}
	}
	for id := range s.treeWatch.pendingExpanded {
		expanded[id] = true
	}
	anchor := ""
	if len(rows) > 0 {
		anchor = rows[min(s.tree.Offset()+len(s.tree.Pinned()), len(rows)-1)].ID
	}
	s.dirs, s.expandable, s.ignored, s.pending = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	s.repos = map[string]bool{}
	s.tree.SetSticky(true) // a scrolled file's folders stay at the top
	s.tree.SetNodes(s.rootNodes())
	if cursor != "" {
		s.selectTreeID(cursor)
	}
	pending := map[string]bool{}
	currentExpanded := map[string]bool{}
	for _, row := range s.tree.VisibleRows() {
		currentExpanded[row.ID] = row.Expanded
	}
	for id := range expanded {
		if !s.dirs[id] {
			continue
		}
		if !s.expandable[id] {
			pending[id] = true
			continue
		}
		if !currentExpanded[id] {
			s.tree.Toggle(id)
		}
	}
	if anchor != "" {
		for i, row := range s.tree.VisibleRows() {
			if row.ID == anchor {
				desired := max(i-len(s.tree.Pinned()), 0)
				s.tree.Scroll(desired - s.tree.Offset())
				break
			}
		}
	}
	s.treeWatch.pendingExpanded = pending
}

func (s *State) treeNodes(es []workspace.Entry) []flatui.TreeNode {
	nodes := make([]flatui.TreeNode, 0, len(es))
	for _, e := range es {
		if e.Ignored {
			s.ignored[e.Path] = true // Go to File's recent files dim it, or leave it out
		}
		if s.hiddenEntry(e) {
			continue
		}
		n := flatui.TreeNode{ID: e.Path, Label: e.Name}
		if e.Repo {
			s.repos[e.Path] = true
		}
		switch {
		case e.Dir && e.Pending:
			// A placeholder child makes the folder expandable; expanding it
			// loads the real children (see toggle).
			s.dirs[e.Path], s.expandable[e.Path], s.pending[e.Path] = true, true, true
			n.Children = []flatui.TreeNode{{ID: e.Path + placeholderSuffix, Label: "Loading…"}}
		case e.Dir:
			s.dirs[e.Path] = true
			s.expandable[e.Path] = len(e.Children) > 0
			n.Children = s.treeNodes(e.Children)
			if len(e.Children) == 0 && s.emptyDirs[e.Path] {
				s.expandable[e.Path] = true
				n.Children = []flatui.TreeNode{{ID: e.Path + placeholderSuffix, Label: "Empty folder"}}
			}
			if len(e.Children) > 0 {
				delete(s.emptyDirs, e.Path)
			}
		}
		nodes = append(nodes, n)
	}
	return nodes
}

// Handle applies one input event.
func Handle(s *State, ev flatte.Event, fx flatte.Effects[State]) {
	left, wasEditor := s.file, s.focused() == PaneEditor
	defer func() { s.autoSaveLeft(left, wasEditor, fx) }() // auto-save on focus change, once the event is done

	defer s.requestFind(false, fx)            // edits and file switches keep the matches current
	defer func() { s.colorize(s.file, fx) }() // scrolling colors what comes into view (the file as of the end)
	defer s.colorizeDiff(fx)                  // and so does the shown diff (after the refresh below)
	defer s.refreshDiffs(fx)                  // diffs follow edits to their files
	defer s.followProject(fx)                 // the window turns to the project chosen
	defer s.revealTabs()                      // the shown tabs stay in view
	defer s.loadPanes(fx)                     // every pane's file loads, however it came to show
	switch e := ev.(type) {
	case flatte.AppearanceEvent:
		s.setAppearance(e.Appearance)
	case flatte.FocusEvent:
		s.windowFocus(e, fx)
	case flatte.LayoutEvent:
		s.line, s.faces = e.Line, e.Faces
		s.adoptLayout(e.Rects, e.PointRects)
		if s.terms.reflowDue {
			s.reflowLater(fx)
		}
		if e.Line > 0 {
			s.sizes.inWindow()
		}
		s.fitRestored()
	case flatte.LeaveEvent:
		s.releaseTabs(e.ID)
		if dv := s.shownDiff(); dv != nil {
			dv.noteHovered = false
		}
	case flatte.KeyEvent:
		s.releaseTabs("")
		s.key(e, fx)
	case flatte.QuitRequest:
		s.requestQuit(fx)
	case flatte.ResizeEvent:
		s.releaseTabs("")
		s.settings.choiceOpen = ""
		s.frameW, s.frameH = e.Width, e.Height
		s.wide = e.Width >= sessionsHideBelow
		s.leaveHidden()
	case flatte.MenuEvent:
		if s.inputMenu(e, fx) {
			return
		}
		if overlay := s.activeOverlay(); e.Target != "" && overlay != overlayNone &&
			(overlay != overlayBranches || !strings.HasPrefix(e.Target, branchRowPrefix)) {
			return
		}
		s.contextChoice(e)
		if !s.act(e.ID, fx) {
			s.menu(e.ID, fx)
		}
	case flatte.ClipboardEvent: // Edit ▸ Paste read the clipboard
		s.pasteClipboard(e.Text, fx)
	case flatte.PasteEvent:
		s.pasteText(e.Text, fx)
	case flatte.ModifiersEvent:
		s.terminalModifiers(e)
	case flatte.MouseEvent:
		s.mouse(e, fx)
	}
}

// adoptLayout takes pane geometry from the solved frame, so scroll windows
// match what is drawn on every surface (cells in a terminal, lines of the
// window's font in the GUI). A rect absent from the layout (pane hidden)
// leaves the old size in place.
func (s *State) adoptLayout(rects map[string]layout.Rect, points map[string]layout.PointRect) {
	if s.rects == nil {
		s.rects = map[string]layout.Rect{}
	}
	for _, id := range []string{idTreePane, idSessionsPane, idTermPanel, idEditorBar, idTabs + ".view", idTabs + ".content", idSettingsView, idSettingsContent, idSettingsGroups, idSideLeft, idSideRight, idRailLeft, idRailRight, idChangesView, idChangesContent, idAgentsView, idAgentsContent} {
		if r, ok := rects[id]; ok {
			s.rects[id] = r
		}
		if r, ok := points[id]; ok {
			if s.pointRects == nil {
				s.pointRects = map[string]layout.PointRect{}
			}
			s.pointRects[id] = r
		}
	}
	clear(s.splitRects)
	for id, r := range rects {
		if strings.HasPrefix(id, splitBoxPrefix) || strings.HasPrefix(id, termSplitIDs+splitBoxPrefix) {
			if s.splitRects == nil {
				s.splitRects = map[string]layout.Rect{}
			}
			s.splitRects[id] = r
		}
	}
	s.tabRects = s.tabRects[:0]
	for i := 0; ; i++ {
		r, ok := rects[tabPrefix+strconv.Itoa(i)]
		if !ok {
			break
		}
		s.tabRects = append(s.tabRects, r)
	}
	if r, ok := rects[idTreeBody]; ok {
		n := r.H
		if rows, ok := s.treeRowsIn(points); ok {
			n = rows
		}
		s.tree.SetHeight(n)
		s.treeRows = n
	}
	clear(s.paneBodies)
	for i := range s.panes {
		if r, ok := rects[paneID(i)+idEditorBody]; ok {
			if s.paneBodies == nil {
				s.paneBodies = map[int]layout.Rect{}
			}
			s.paneBodies[i] = r
		}
		for _, id := range []string{paneID(i) + idTabs + ".view", paneID(i) + idTabs + ".content"} {
			if r, ok := rects[id]; ok {
				s.rects[id] = r
			}
		}
	}
	if r, ok := rects[idEditorBody]; ok {
		s.useBody(r)
		s.clampScroll()
	}
	s.adoptTerms(rects, points)
	s.adoptTabs(rects, points)
}

// treeRowsIn is how many whole tree rows fit the tree's body in a window,
// from point geometry: a row is the theme's row height, not a line of the
// font, so the body's line count would overstate it. ok is false without
// points (a terminal, where a row is one line) or without a drawn row.
func (s *State) treeRowsIn(points map[string]layout.PointRect) (int, bool) {
	body, ok := points[idTreeBody]
	if !ok {
		return 0, false
	}
	// The rows start the body's inset below its top (the pinned folders,
	// else the rows' Scroll, whose top stays put as the rows glide); the
	// same inset is kept free at the bottom.
	top, rowH := math.Inf(1), 0.0
	if r, ok := points[idTreeRows]; ok {
		top = r.Y
	}
	for _, row := range s.tree.Pinned() {
		if r, ok := points[treePinPrefix+row.ID]; ok {
			top, rowH = min(top, r.Y), r.H
		}
	}
	for _, row := range s.tree.VisibleRows() {
		if rowH > 0 && !math.IsInf(top, 1) {
			break
		}
		if r, ok := points[treeRowPrefix+row.ID]; ok && r.H > 0 {
			if _, gliding := points[idTreeRows]; !gliding {
				top = min(top, r.Y) // a gliding row is above its Scroll's top
			}
			rowH = r.H
		}
	}
	if rowH <= 0 {
		return 0, false
	}
	s.treeRowPts = rowH
	inset := max(top-body.Y, 0)
	return max(int((body.H-2*inset)/rowH), 1), true
}

// wheelLines is how far one wheel notch scrolls.
const wheelLines = 3

// scrollTree scrolls the file tree's rows under the wheel, leaving the
// selection where it is (as Finder and other editors do). A trackpad's
// fractions add up to whole rows.
func (s *State) scrollTree(m flatte.MouseEvent) {
	lines := wheelBy(m)
	if s.smooth(m) && s.treeRowPts > 0 {
		pos := float64(s.tree.Offset()) + s.treeFrac + lines
		whole := math.Floor(pos)
		s.tree.Scroll(int(whole) - s.tree.Offset())
		s.treeFrac = pos - whole
		if float64(s.tree.Offset()) != whole || s.treeAtEnd() {
			s.treeFrac = 0 // stopped at the top or the end
		}
		return
	}
	s.treeFrac = 0
	s.treeWheel += lines
	rows := int(s.treeWheel) // toward zero, keeping the remainder's sign
	s.treeWheel -= float64(rows)
	if rows != 0 {
		s.tree.Scroll(rows)
	}
}

func (s *State) mouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	if s.dragField(m, fx) {
		return
	}
	if s.settingsShown() && s.settings.choiceOpen != "" && m.Action == flatte.MousePress && m.Button == flatte.MouseLeft {
		id := setPrefix + s.settings.choiceOpen
		if m.Target != id && !strings.HasPrefix(m.Target, id+":") {
			s.settings.choiceOpen = ""
		}
	}
	// A selection drag follows the pointer wherever it goes, until release.
	switch m.Action {
	case flatte.MouseRelease:
		if s.railDrag.id != "" {
			s.dropRailButton(m, fx)
		}
		if s.termMouse != flatte.MouseNone {
			s.terminalMouse(m, s.termMouse)
		}
		s.dragging, s.barDrag, s.barXDrag, s.termMouse, s.termBarDrag = false, false, false, flatte.MouseNone, false
		if s.tabDrag.moved {
			s.dropTab()
		}
		s.dropTermTab()
		resized := s.splitDrag.held || s.sizes.dragging != splitNone
		s.tabDrag, s.drop, s.splitDrag, s.termDrag = tabDrag{}, tabDrop{}, splitDrag{}, termDrag{}
		s.termSelecting = false
		s.sizes.dragging = splitNone
		if resized {
			s.writeState(fx) // the new sizes are kept now, not at the next autosave
		}
		return
	case flatte.MouseMotion:
		s.terminalHover(m)
		if s.activeOverlay() != overlayNone {
			return
		}
		switch {
		case s.termMouse != flatte.MouseNone:
			s.terminalMouse(m, s.termMouse)
			return
		case s.termSelecting:
			s.dragTermSelection(m)
			return
		case s.termBarDrag:
			s.termBarTo(m)
			return
		}
		if s.sizes.dragging != splitNone {
			s.dragSplit(m)
			return
		}
		if s.railDrag.id != "" {
			s.dragRailButton(m)
			return
		}
		if s.tabDrag.held {
			if m.Button == flatte.MouseLeft {
				s.dragTab(m)
			} else {
				s.tabDrag, s.drop = tabDrag{}, tabDrop{} // released outside the window
			}
			return
		}
		if s.termDrag.tm != nil {
			if m.Button == flatte.MouseLeft {
				s.dragTermTab(m)
			} else {
				s.termDrag = termDrag{}
			}
			return
		}
		if s.splitDrag.held {
			s.dragSplitBorder(m)
			return
		}
		if s.barXDrag {
			s.scrollToBarX(m)
			return
		}
		if s.barDrag {
			if dv := s.shownDiff(); dv != nil {
				s.diffToBar(dv, m)
			} else {
				s.scrollToBar(m)
			}
			return
		}
		if s.dragging {
			_, py := m.Point()
			s.dragCode(m.X-s.editorBody.X, s.codeY(py-float64(s.editorBody.Y)))
		}
		s.hoverDiffNote(m)
		return
	}
	switch s.activeOverlay() {
	case overlayDiffOverflow:
		s.diffOverflowMouse(m)
		return
	case overlayLanguage:
		s.languageMouse(m, fx)
		return
	case overlayFont:
		s.fontMouse(m, fx)
		return
	case overlaySymbols:
		s.diffSymbolsMouse(s.shownDiff(), m, fx)
		return
	case overlayQuick:
		s.quickMouse(m, fx)
		return
	case overlayBranches:
		s.branchMouse(m, fx)
		return
	}
	if m.Target == idTreeEditName {
		if m.Button == flatte.MouseLeft {
			s.focus.Select(int(PaneTree))
			s.inputEvent(m, fx)
		}
		return
	}
	wheel := m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown
	across := m.Button == flatte.MouseWheelLeft || m.Button == flatte.MouseWheelRight
	if (wheel || across) && s.scrollTabs(m) {
		return
	}
	if (across || wheel && m.Mod.Contains(flatte.ModShift)) && s.scrollAcross(m) || across {
		return // only tab strips and the editor scroll sideways
	}
	if !wheel && !overTabs(m.Target) {
		s.releaseTabs("") // the pointer is elsewhere (a terminal does not say it left)
	}
	mousePress := m.Button == flatte.MouseLeft || m.Button == flatte.MouseMiddle || m.Button == flatte.MouseRight
	if m.Action == flatte.MousePress && mousePress && s.treeEdit != nil && m.Target != idTreeEditName {
		if !s.commitTreeEdit(true, fx) {
			return
		}
	}
	if m.Button == flatte.MouseLeft && s.agents.renaming != "" && m.Target != idAgentName {
		s.commitName() // a press elsewhere leaves the field
	}
	if s.termPaneMouse(&m, fx) {
		return
	}
	if n, ok := rowOf(m.Target, termTabPrefix); ok && n < len(s.terms.list) {
		switch m.Button {
		case flatte.MouseLeft:
			s.holdTermTab(s.terms.list[n], m)
		case flatte.MouseMiddle:
			s.pointerCloseTerm(n, func() { s.requestCloseTerminal(n, fx) })
			return
		}
	}
	if m.Button == flatte.MouseLeft && (s.startSplit(m) || s.startSplitBorder(m)) {
		if m.Clicks == 2 {
			s.writeState(fx) // put back to the default size
		}
		return
	}
	if m.Button == flatte.MouseLeft && s.chromeClick(m.Target, fx) {
		return
	}
	if m.Button == flatte.MouseLeft && s.languageStatusClick(m.Target) {
		return
	}
	if s.paneMouse(&m) {
		return
	}
	if m.Button == flatte.MouseLeft && (s.toolClick(m, fx) || s.agentChangesClick(m.Target, fx) || s.agentClick(m, fx) || s.welcomeClick(m.Target, fx)) {
		return
	}
	if (m.Button == flatte.MouseLeft || m.Button == flatte.MouseMiddle) && s.tabClick(m, fx) {
		s.focus.Select(int(PaneEditor))
		return
	}
	if m.Button == flatte.MouseLeft && (s.settingsClick(m, fx) || s.diskClick(m.Target, fx) || s.diffClick(m.Target) || s.changesClick(m.Target, fx)) {
		return
	}
	if s.settingsShown() && (m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown) && s.overSettings(m.Target) {
		s.scrollSettings(m)
		return
	}
	if cl := s.shownChanges(); cl != nil && (m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown) && overChanges(m.Target) {
		s.scrollChanges(cl, m)
		return
	}
	if (m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown) && overAgents(m.Target) {
		s.scrollAgents(m)
		return
	}
	if m.Button == flatte.MouseLeft && s.findMouse(m, fx) {
		s.focus.Select(int(PaneEditor))
		return
	}
	switch {
	case m.Target == idEditorBar && m.Button == flatte.MouseLeft:
		s.focus.Select(int(PaneEditor))
		s.barDrag = true
		if dv := s.shownDiff(); dv != nil {
			s.diffToBar(dv, m)
		} else {
			s.scrollToBar(m)
		}
	case m.Target == idEditorBarX && m.Button == flatte.MouseLeft:
		s.focus.Select(int(PaneEditor))
		s.barXDrag = true
		s.scrollToBarX(m)
	case m.Target == idEditorBody || m.Target == idEditorPane || m.Target == idEditorBar || m.Target == idEditorBarX:
		switch m.Button {
		case flatte.MouseWheelUp, flatte.MouseWheelDown:
			lines := m.ScrollLines()
			switch {
			case !m.HasPrecise: // a terminal's notch: a few lines
				lines *= wheelLines
			case s.settings.cfg.Editor.StepScroll: // whole lines only
				s.stepWheel += lines
				lines = float64(int(s.stepWheel))
				s.stepWheel -= lines
			}
			if dv := s.shownDiff(); dv != nil {
				s.scrollDiff(dv, lines)
			} else {
				s.scrollBy(lines)
			}
		case flatte.MouseLeft:
			s.focus.Select(int(PaneEditor))
			if dv := s.shownDiff(); dv != nil && m.Target == idEditorBody {
				_, py := m.Point()
				s.diffBodyClick(dv, py-float64(m.TargetRect.Y))
			} else if m.Target == idEditorBody {
				s.find.focused = false
				_, py := m.Point()
				s.clickCode(m.X-m.TargetRect.X, s.codeY(py-float64(m.TargetRect.Y)), m.Clicks, m.Mod)
			}
		}
	case overTreeBody(m.Target) || m.Target == idTreePane || strings.HasPrefix(m.Target, treeRowPrefix) || strings.HasPrefix(m.Target, treePinPrefix) || strings.HasPrefix(m.Target, treeChevronPrefix):
		switch m.Button {
		case flatte.MouseWheelUp, flatte.MouseWheelDown:
			s.scrollTree(m)
		case flatte.MouseLeft:
			s.focus.Select(int(PaneTree))
			if id, ok := strings.CutPrefix(m.Target, treeChevronPrefix); ok {
				s.toggle(id, fx) // a project's chevron folds it, selected or not
			} else if id, ok := strings.CutPrefix(m.Target, treeRowPrefix); ok {
				// A project's name selects it (the window turns to it); only
				// a double-click opens or closes it.
				project := s.isProject(id)
				s.selectTreeID(id)
				if !project || m.Clicks >= 2 {
					s.activate(id, m.Clicks >= 2, fx) // a single click previews a file
				}
			} else if id, ok := strings.CutPrefix(m.Target, treePinPrefix); ok {
				s.selectTreeID(id) // a pinned folder: back to its row
			}
		}
	case m.Target == idSessionsPane && m.Button == flatte.MouseLeft:
		s.focus.Select(int(PaneSessions))
	case m.Target == idTermBody || m.Target == idTermPanel || m.Target == idTermBar:
		if m.Button == flatte.MouseLeft || m.Button == flatte.MouseMiddle || m.Button == flatte.MouseRight {
			s.focus.Select(int(PaneTerminal))
		}
		s.terminalPress(m, fx)
	}
}

// activate is Enter or a click on a tree row: toggle a folder, open a file.
// activate opens the tree row id: a folder folds, a file opens in a tab —
// a preview unless keep.
func (s *State) activate(id string, keep bool, fx flatte.Effects[State]) {
	switch {
	case id == "":
	case strings.HasSuffix(id, placeholderSuffix):
	case s.dirs[id]:
		s.toggle(id, fx)
	default:
		if filepath.IsAbs(id) {
			id = nameIn(s.root, id)
		}
		s.openTab(id, keep, fx)
	}
}

func (s *State) focused() Pane { return Pane(s.focus.Index()) }

func (s *State) key(k flatte.KeyEvent, fx flatte.Effects[State]) {
	// Global bindings first.
	s.notice = ""
	if k.Key == flatte.KeyCharacter && k.Mod.Contains(flatte.ModCtrl) && k.Rune == 'q' {
		s.requestQuit(fx)
		return
	}
	if s.inputCommand(k, fx) {
		return
	}
	switch s.activeOverlay() {
	case overlayDiffOverflow:
		if s.diffOverflowKey(k) {
			return
		}
	case overlayLanguage:
		s.languageKey(k, fx)
		return
	case overlayFont:
		s.fontKey(k, fx)
		return
	case overlaySymbols:
		s.diffSymbolsKey(s.shownDiff(), k, fx)
		return
	case overlayQuick:
		s.quickKey(k, fx)
		return
	case overlayBranches:
		s.branchKey(k, fx)
		return
	}
	if k.Key == flatte.KeyF6 && s.file.ready() && s.focused() != PaneTerminal {
		s.openLanguage()
		return
	}
	if isTermToggle(k) {
		s.toggleTerminal(fx)
		return
	}
	if s.focused() == PaneTerminal {
		s.terminalKey(k, fx)
		return
	}
	if s.treeEditKey(k, fx) {
		return
	}
	if s.renameKey(k, fx) || s.globalKey(k, fx) {
		return
	}
	// The editor takes keys first: Tab types a tab there. Escape steps back:
	// extra cursors, then the selection, then focus to the files.
	if s.focused() == PaneEditor {
		if s.settingsKey(k, fx) || s.diffKey(k) || s.changesKey(k, fx) {
			return
		}
		if s.findShown() && s.find.focused && s.findKeyEvent(k, fx) {
			return
		}
		if k.Key == flatte.KeyEscape {
			// Pages (Settings, diffs, lists) and an empty editor have no
			// buffer to ask about selections: focus goes back to the files.
			d := &s.file.doc
			switch {
			case !s.file.ready():
				s.focus.Select(int(PaneTree))
			case d.Multi():
				d.Collapse()
			case hasSelection(d):
				d.SetCursor(d.Cursor(), false)
			default:
				s.focus.Select(int(PaneTree))
			}
			return
		}
		if s.editorKey(k, fx) {
			return
		}
	}
	switch {
	case k.Key == flatte.KeyTab && k.Mod.Contains(flatte.ModShift):
		s.cycleFocus(-1)
		return
	case k.Key == flatte.KeyTab:
		s.cycleFocus(1)
		return
	}
	if s.focused() == PaneTree {
		s.treeKey(k, fx)
	}
}

func (s *State) treeKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	id := s.tree.CursorID()
	switch {
	case k.Key == flatte.KeyF2:
		s.beginTreeRename(id)
	case k.Key == flatte.KeyBackspace && primary(k):
		if id != "" {
			s.confirmTreeTrash(id, fx)
		}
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
			s.toggle(id, fx)
		}
	case k.Key == flatte.KeyEnter:
		s.activate(id, true, fx)
	}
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

// placeholderSuffix marks the stand-in child row of a Pending folder. It
// cannot occur in a real path (no file name contains NUL).
const placeholderSuffix = "/\x00loading"

// toggle expands or collapses folder id. Expanding a Pending (ignored,
// unread) folder loads its children off the loop the first time.
func (s *State) toggle(id string, fx flatte.Effects[State]) {
	s.tree.Toggle(id)
	if !s.pending[id] || s.loading[id] || !s.expanded(id) {
		return
	}
	s.loadPending(id, fx)
}

func (s *State) loadPending(id string, fx flatte.Effects[State]) {
	if !s.pending[id] || s.loading[id] || !s.expanded(id) {
		return
	}
	if s.loading == nil {
		s.loading = map[string]bool{}
	}
	s.loading[id] = true
	s.cancelTreeWatch()
	root, epoch, top, rel := s.root, s.treeEpoch, s.root, id
	if f := s.folderOf(id); f != nil {
		top = f.path
		rel = strings.TrimPrefix(id, f.path+"/")
	}
	flatte.Go(fx, "workspace.dir",
		func(context.Context) (directoryListing, error) {
			kids, _, err := workspace.ScanDir(top, rel, 0)
			if top != root {
				prefixPaths(kids, top)
			}
			if err != nil {
				return directoryListing{}, err
			}
			watchRoot := top
			if abs, err := filepath.Abs(top); err == nil {
				watchRoot = abs
			}
			return directoryListing{children: kids, dirs: workspace.WatchDirs(watchRoot, workspace.Entry{Children: kids})}, nil
		},
		func(s *State, listing directoryListing, err error) {
			if s.root == root && s.treeEpoch == epoch {
				s.graft(id, listing.children, listing.dirs, err)
				s.reloadPendingDirs(fx)
			}
		})
}

func (s *State) reloadPendingDirs(fx flatte.Effects[State]) {
	for _, row := range s.tree.VisibleRows() {
		if row.Expanded && s.pending[row.ID] {
			s.loadPending(row.ID, fx)
		}
	}
}

func (s *State) expanded(id string) bool {
	for _, r := range s.tree.VisibleRows() {
		if r.ID == id {
			return r.Expanded
		}
	}
	return false
}

// graft puts a loaded folder's children into s.entries. An unreadable
// folder becomes an empty, loaded one rather than loading forever.
type directoryListing struct {
	children []workspace.Entry
	dirs     []string
}

func (s *State) graft(id string, kids []workspace.Entry, dirs []string, err error) {
	delete(s.loading, id)
	in := &s.entries
	if f := s.folderOf(id); f != nil {
		in = &f.entries
	}
	if e := findEntry(in, id); e != nil {
		e.Pending = false
		e.Children = nil
		if err == nil {
			e.Children = kids
		}
		if f := s.folderOf(id); f != nil {
			if s.treeWatch.folders == nil {
				s.treeWatch.folders = map[*folder]treeWatchBase{}
			}
			base := s.treeWatch.folders[f]
			base.dirs = appendWatchDirs(base.dirs, dirs)
			s.treeWatch.folders[f] = base
		} else {
			s.treeWatch.base.dirs = appendWatchDirs(s.treeWatch.base.dirs, dirs)
		}
		s.rebuildTree()
		shown := s.file.path
		if err == nil && (shown == id || strings.HasPrefix(shown, id+"/")) {
			s.reveal(shown)
		}
	}
}

func findEntry(e *workspace.Entry, path string) *workspace.Entry {
	if e.Path == path {
		return e
	}
	for i := range e.Children {
		c := &e.Children[i]
		if c.Path == path || strings.HasPrefix(path, c.Path+"/") {
			return findEntry(c, path)
		}
	}
	return nil
}

// globalKey handles the bindings that work from any pane (the terminal
// passes only ⌘ chords here, so Ctrl+P still reaches the shell).
func (s *State) globalKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	switch {
	case command(k, 'l') && k.Mod.Contains(flatte.ModShift) && s.file.ready():
		s.openLanguage()
	case command(k, 'p'):
		s.openQuick()
	case command(k, 'o'):
		s.openDialog(false, fx)
	case primary(k) && k.Mod.Contains(flatte.ModShift) && k.Key == flatte.KeyCharacter && (k.Rune == 'o' || k.Rune == 'O'):
		s.openDialog(true, fx)
	case command(k, 's') && s.file.ready():
		s.save(fx)
	case isChangedFiles(k) || altRune(k, 'c'): // ⌥⇧⌘D; Alt+C in a terminal
		s.openChanges(s.project(), "", fx)
	case isShowChanges(k) || altRune(k, 'd'): // ⇧⌘D; Alt+D in a terminal
		s.showChanges(fx)
	case (command(k, '\\') || command(k, '|')) && k.Mod.Contains(flatte.ModShift):
		s.splitEditor(dropBottom) // ⇧⌘\: down
	case command(k, '\\'):
		s.splitEditor(dropRight)
	case k.Key == flatte.KeyCharacter && k.Mod == flatte.ModSuper && k.Rune >= '1' && k.Rune <= '4':
		s.activateNth(int(k.Rune - '1'))
	case command(k, 'w'):
		s.requestCloseTab(s.tabIndex(s.file.path), fx)
	case command(k, ','):
		s.openSettings(fx)
	case isTabStep(k, 1):
		s.stepTab(1, fx)
	case isTabStep(k, -1):
		s.stepTab(-1, fx)
	default:
		return false
	}
	return true
}

// isTabStep is the next (d 1) or previous (-1) tab: ⇧⌘] / ⇧⌘[ in a window,
// Ctrl+Tab / Ctrl+Shift+Tab anywhere.
func isTabStep(k flatte.KeyEvent, d int) bool {
	if k.Key == flatte.KeyTab && k.Mod.Contains(flatte.ModCtrl) {
		return k.Mod.Contains(flatte.ModShift) == (d < 0)
	}
	if k.Key != flatte.KeyCharacter || !k.Mod.Contains(flatte.ModSuper) || !k.Mod.Contains(flatte.ModShift) {
		return false
	}
	if d > 0 {
		return k.Rune == ']' || k.Rune == '}'
	}
	return k.Rune == '[' || k.Rune == '{'
}

// cycleFocus moves focus to the next (dir 1) or previous (-1) pane,
// skipping the terminal while its panel is hidden.
func (s *State) cycleFocus(dir int) {
	for range int(paneCount) {
		if dir > 0 {
			s.focus.Next()
		} else {
			s.focus.Prev()
		}
		if s.visible(s.focused()) {
			return
		}
	}
}

// hasSelection reports a selection in d (a ready buffer's).
func hasSelection(d *editor.Doc) bool {
	_, _, ok := d.Selection()
	return ok
}
