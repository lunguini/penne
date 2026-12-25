// Package app is Penne's single Flatte application: one State, Handle, and a
// pure View. Services report back through named StateUpdates.
package app

import (
	"context"
	"errors"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/search"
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
	PaneOutline
	PaneSearch
	PaneProblems
	PaneCommit
	PaneGitLog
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
	case PaneOutline:
		return "outline"
	case PaneSearch:
		return "search"
	case PaneProblems:
		return "problems"
	case PaneCommit:
		return "commit"
	case PaneGitLog:
		return "log"
	case PaneTerminal:
		return "terminal"
	}
	return "?"
}

// State is the whole application state.
type State struct {
	root    string
	version string // supplied by cmd/penne for issue reports
	// shell is the Shell this State is one window of (shell.go); nil when
	// it is Penne's only window (App). win is its window there, which the
	// Shell sets as it adds it and clears as it closes it (windowOf).
	shell *Shell
	win   *shellWindow
	// hub is what this window shares with the others (shared.go): set by
	// the Shell, else made for this State alone.
	hub *hub
	// viewBase is where this window's pane view IDs start: a window's
	// views on a document open in other windows too are its own.
	viewBase int
	docsSeen uint64 // docStamp as the last Handle left it
	// newTab: a window tab opened empty (⌘T, the header's "+"): it shows
	// the picker (newtab.go) rather than asking for a folder.
	newTab                bool
	deps                  deps
	autoSaving            autoSave // the pending auto-save after a delay
	appearance            flatte.Appearance
	focus                 flatui.FocusRing
	editorRows            int                                 // visible code lines, from the last LayoutEvent
	editorBody            layout.Rect                         // the code view's rect, from the last LayoutEvent
	folders               []*folder                           // other projects' folders in the tree
	checking              bool                                // files on disk are being looked at
	statusReading         bool                                // a git status read is out (the tick lets it land)
	statusWithin          []string                            // where the one that is out looks (none: every working tree)
	statusAgain           []string                            // where agents reported since it began: another follows it
	statusFiles           map[string]map[string]vcs.FileState // the last one, by working tree; its maps are not changed
	reloadCleanAfterCheck bool                                // a branch was switched during that: look again
	treeEpoch             uint64                              // folder reads made before a file operation are stale
	jumps                 map[string]place                    // where files being opened are to show, by path
	slowLoad              slowLoad                            // a shown file is long in loading (editing.go)
	paneBodies            map[int]layout.Rect                 // the other panes' bodies, by pane, from the last LayoutEvent
	codeDrag              pointerHold                         // a selection drag in the code view
	barDrag               bool                                // the editor's scroll bar is held
	lineDrag              bool                                // lines of a review are being picked by their numbers
	barXDrag              bool                                // its sideways one is
	tabDrag               tabDrag                             // a tab held to reorder the strip
	// stripTabs is each tab strip's tabs' widths in the last layout, by the
	// strip's ID: points (tabPoints) or cells.
	stripTabs  map[string][]float64
	tabPoints  bool
	treeWheel  float64                         // trackpad scrolling over the tree not yet a whole row
	treeFrac   float64                         // and how far past its top row the tree is, 0 ≤ treeFrac < 1 (a window)
	twins      map[string]bool                 // files another in their folder differs from by its ending alone (nameEnd)
	joined     map[string]string               // folders without a row of their own, by the row that has them (joinFolders)
	treeShown  string                          // the open file the tree last followed (followOpened)
	treeTyping nameTyping                      // a name typed in the tree: Space is part of it
	treePicked string                          // the row last picked in the tree, by key or click: not where its cursor starts
	treeRowPts float64                         // a tree row's height in points (a window)
	line       float64                         // a window's line height in points; 0 in a terminal
	column     float64                         // and a column's width
	mdImages   map[string]*mdImage             // pictures live Markdown tabs show, by path or address (syncMarkdown)
	diagrams   map[diagramKey]*mdDiagram       // diagrams live Markdown tabs show under mermaid fences (syncMarkdown)
	drawn      int                             // pictures and diagrams landed: what a tall view's heights read changed
	faces      map[layout.Face]layout.CellSize // each grid face's cell in points (a window); nil in a terminal
	measure    layout.ProseMeasure             // how a window sets prose (layout.Text.Prose); nil in a terminal
	proseSig   float64                         // a sample measured by it, naming its rows in the wrap cache
	pointRects map[string]layout.PointRect     // the rects of rects, in points (a window)
	termMouse  flatte.MouseButton              // a button pressed over a terminal that asked for the mouse, until released
	// termSelecting: a text selection drag in the terminal; termBarDrag: its
	// scroll bar is held.
	termSelecting, termBarDrag bool
	treeRows                   int // visible tree rows, from the last LayoutEvent

	scanning bool
	// noFolder: no folder is open yet (a launch from the app with none to
	// reopen). Nothing is scanned, watched or kept until one opens; root is
	// only where dialogs and terminals start.
	noFolder bool
	// light: the light editor (lightedit.go): files opened on their own,
	// with no project. It is noFolder too; its root is the first file's
	// folder.
	light        bool
	onboard      onboarding // the welcome screen, and the recent projects
	scanRunning  bool       // a workspace tree scan is in flight, including manual refresh
	scanErr      error
	tree         flatui.Tree
	treeSource   []flatui.TreeNode // canonical Files data before agent narrowing
	treeFindData treeFindSnapshot
	fileList     func() []search.File // the files searched, listed once for a scan (projectFiles); nil after a change
	treeFind     treeFindState
	entries      workspace.Entry          // scanned tree: the source the tree widget is built from
	dirs         map[string]bool          // tree IDs that are directories
	expandable   map[string]bool          // tree directories with children
	ignored      map[string]bool          // tree IDs gitignore rules exclude (shown dimmed)
	repos        map[string]bool          // tree IDs that are the top of a git repository
	gitStates    map[string]vcs.FileState // tree IDs changed in git, folders the strongest inside
	sections     map[string]sectionInfo   // each Files section's branch and changed files, by its tree ID
	pending      map[string]bool          // folders whose children are not read yet
	loading      map[string]bool          // pending folders being read now
	revealWant   string                   // a path reveal waits on unread folders for (loadWanted)
	index        fileIndex                // the files of a tree not read whole
	treeWatch    treeWatchState
	looks        looks

	files             map[string]*openFile   // every open file by path, so edits survive switching
	wraps             *wrapCache             // wrapped lines' rows (soft wrap), shared by every pane
	agents            agentState             // agent sessions reported by their hooks
	settings          settingsState          // the user's settings and the Settings page
	diffs             map[string]*diffView   // open diff tabs by the file they show
	changes           map[string]*changeList // open changes tabs by the folder they list
	branches          branchesState
	refPick           refPicker
	renames           map[string]map[string]string     // by revision, what each renamed file was called (renames.go)
	reviewed          map[string]*restore.BranchReview // the branches reviewed, by their reviews' ID
	branchesSeen      map[string]vcs.BranchState       // by project, as last listed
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
	// panes own both tab kinds and the editor's view state; pane is active.
	panes          []paneState
	pane           int
	lastEditorView int
	lastEditorPath string
	followed       map[string]bool    // the files the status bar says were updated from disk
	followedNote   string             // as it says so (noteFollowed)
	focusAt        focusSpot          // where the keyboard was after the last event
	cameFrom       map[Pane]focusSpot // where it came to each area from (noteFocus)
	splits         splitBox
	// navigation is the definition/reference picker, with a small history
	// of source positions for Go to Definition's Go Back and Go Forward.
	navigation        *navigationPopup
	bookmarks         []restore.Bookmark
	hierarchy         *hierarchyPopup // an open call or type hierarchy
	names             nameMarks       // the uses of the name at the caret (namemarks.go)
	extras            pause           // before the shown files' links are asked for (codelinks.go)
	inlay             inlayState      // the pending inlay-hint request (inlay.go)
	navigationSeq     uint64
	renameWait        pause // the wait before a rename that is out says so
	navigationWait    pause // the wait before a request that is out says so
	navigationBack    []place
	navigationForward []place
	navigationWatch   navigationWatch // where the caret last settled, for the history
	lastEdits         []place         // where text was last changed, the latest last (Last Edit Location)
	lastEditAt        int             // which of lastEdits was last gone to
	prompt            prompt
	renamePreview     *renamePreviewState
	mover             movePicker          // where to move a file (moveto.go)
	treeDrag          treeDrag            // a row of Files held down (treemove.go)
	inputs            uint64              // the keys, presses, pastes and commands so far
	moveAsk           *renamePreviewState // a move's preview that waits to be shown (movefiles.go)
	importsWait       pause               // the wait before a move says that it looks for imports
	treeSpring        pause               // until the folder under it opens
	treeEdge          pause               // until the tree scrolls under it
	treeCut           string              // the row of Files cut there, for a paste to move
	madeFile          string              // a file just made in Files, which the servers hear of once it is open
	docInfo           docInfo
	columnDrag        columnDrag
	steps             stepQueue // selection steps and statement moves waiting on their parse
	diagnosticHover   diagnosticHoverState
	problemsShot      bool // the snapshot shows the caret line's problems
	// splitDrag is a border between split panes held; splitRects are the
	// split boxes' rects from the last layout, by ID.
	splitDrag  splitDrag
	splitRects map[string]layout.Rect
	drop       tabDrop         // where a tab dragged off the strip would land
	loadFailed map[string]bool // files whose last load failed: opened again only on request

	confirmingQuit bool // the unsaved-changes alert is up
	lossTold       bool // leaving was told to lose comments that cannot be kept, with no dialog to ask in
	quitAfterSave  bool // "Save All" chosen: quit once every save lands
	// leaveAfterChange: quitting or closing the window waits for saves or a
	// change across files, and goes on after them (requestLeave's before).
	leaveAfterChange string
	leaveNow         bool                // the user leaves without waiting for them
	savesRun         map[*fileDoc]string // the saves this window prepares or writes, with their files' names (saves.go)
	opening          []string            // paths handed over from outside, looked at one at a time (openSystem)
	// switchAfterSave: "Save All" chosen before opening another folder,
	// opened once every save lands.
	switchAfterSave *switchTarget
	openOnScan      []string     // files to open once the workspace scan lands
	command         commandState // what the penne command asked of this window (command.go)
	notice          string       // a one-line message for the status bar; cleared by the next key
	// chordWait is a sequence's first stroke waiting for its second (⌘K M).
	chordWait      chordWait
	taps           modifierTaps   // a modifier tapped alone, toward a double tap (⇧⇧)
	servers        languageState  // the language servers running for the shown files
	installs       serverInstalls // Penne's own installs of language servers (serverinstall.go)
	hoverCode      codeHover      // the code under the pointer: its problem shows in the status bar
	find           findState
	quick          quickOpen
	completion     completion      // the suggestions popup (completion.go)
	snippet        *snippetSession // the stops of a snippet being filled in (snippet.go)
	quickFix       quickFix        // the quick fixes list (quickfix.go)
	running        *commandRun     // the action whose command the server runs (quickfix.go)
	projectSymbols projectSymbolIndex
	outline        outlineState
	language       languagePicker
	tagLink        tagLink      // the tag whose name is being typed (tagedit.go)
	indent         indentPicker // the indentation of the file shown (indent.go)
	crumbs         crumbMenu    // the open breadcrumb sibling list (crumbs.go)
	terms          terminals
	clipboardPaste *pasteTarget
	clips          []heldClip // clipboard texts compared (compare.go)
	clipsMade      int
	pair           filePair // two files selected in Files (treePair)

	toolsOn        toolsShown    // which tool windows are open (tools.go)
	keyed          bool          // the event being handled is a key: a waiting parse waits on
	problems       problemsState // the Problems window (problemsview.go)
	commit         commitState
	gitLog         gitLog                  // the Git Log tool window (gitlog.go)
	peek           changePeek              // the open popover of a change marker (changepeek.go)
	blameHover     blameHover              // the commit under the pointer in an annotate gutter
	commitMessages map[string]string       // whole commit messages read for blame's hover, by hash
	histories      map[string]*historyList // history tabs, by key
	output         *outputPage             // the failed commit's output, in its tab
	serverLog      serverLog               // a language server's log, in its tab (serverlog.go)
	removed        map[string]removedTree  // worktrees of sessions and lists whose folders are gone (trees.go)
	lochist        localHistory            // the workspace's kept versions (localhistory.go)
	merges         map[string]*mergeView   // merge views, by file
	search         searchState             // the Find in Files pane
	findWin        findWindow              // the Find window (findwindow.go)
	foldMarkHover  foldMarkAt              // the "⋯" the pointer is on
	foldHover      int                     // 1 + the pane whose gutter the pointer is over; 0: none
	toolRails      railLayout              // the tool buttons the user moved (zero: their home groups)
	railDrag       railDrag                // a side bar button held
	wide           bool                    // the frame is wide enough for the sessions pane
	commentBox     commentBox              // the comment being written (commentbox.go)
	send           sendSheet               // a review's comments on their way to an agent (commentsend.go)
	opinion        opinionSheet            // asking another agent to check a review (opinion.go)
	waiting        waitingPanel            // who waits for the user (waiting.go)
	frameW, frameH int                     // the frame, in cells (columns and lines)
	sizes          sizes
	sizeDrag       sizeDrag
	restore        restoring              // the workspace's state, kept and put back
	historyHold    historyHold            // Back or Forward held down (navigation.go)
	switcher       switcher               // the workspace switcher (workspaceswitch.go)
	workList       workList               // the list of the window's workspaces (worktablist.go)
	space          space                  // the workspace open: its ID, name, file and settings layers
	panics         panicState             // the caught-error alert
	rects          map[string]layout.Rect // laid-out panes the splitters measure
	recent         []string               // opened files, most recent first (quick open)
	hitColors      hitColors              // the lines a search found, highlighted
	closedTabs     []closedTab            // tabs closed, the last one last (Reopen Closed Tab)
	launched       []string               // launcher entries used and commands run (keys), most recent first, repeats kept
	accepted       map[string][]string    // suggestions chosen (labels) by language, most recent first, repeats kept (rememberAccepted)
}

// New returns the state for a workspace rooted at root.
func New(root string) *State {
	s := &State{agents: agentState{awaited: true}, root: root, version: "dev", deps: defaultDeps(), appearance: flatte.AppearanceDark, dirs: map[string]bool{}, scanning: true, files: map[string]*openFile{}, wraps: &wrapCache{}, diffs: map[string]*diffView{}, changes: map[string]*changeList{}, panes: []paneState{{viewID: 1, shown: -1}}, wide: true, toolsOn: toolsShown{toolFiles: true}}
	s.focus.SetCount(int(paneCount))
	s.resolveKeys()
	s.syncKeymapChoice()
	s.syncThemeChoice()
	return s
}

// SetVersion sets the version shown in GitHub issue reports.
func (s *State) SetVersion(version string) { s.version = version }

// NewWithoutFolder returns the state for a launch with no folder to open:
// it asks for one (Open Folder) and scans nothing until then. Dialogs and
// terminals start in dir.
func NewWithoutFolder(dir string) *State {
	s := New(dir)
	s.noFolder = true
	return s
}

// NewScanned returns the state for root with the scan and current branch
// already applied and, when open is not empty, that file loaded — synchronously,
// for snapshots and screenshots that render a single first frame.
func NewScanned(root, open string) *State {
	s := New(root)
	s.applyScan(workspace.Scan(root, s.deps.scanBudget))
	if branch, err := vcs.Head(context.Background(), root); err == nil {
		s.branches = branchesState{workspace: root, info: branch}
	}
	if open != "" {
		s.loadNow(open)
		s.reveal(open)
	}
	return s
}

// loadNow reads the file name synchronously into a new tab of the active
// pane and shows it, for snapshots' single first frame.
func (s *State) loadNow(name string) {
	lang, _ := s.languageFor(name)
	l, err := loadFile(context.Background(), s.root, name, lang, 0)
	f := s.openedFile(l, name, err)
	if err == nil {
		s.files[name] = f
		p := s.activePane()
		p.tabs = append(p.tabs, paneTab{path: name})
		p.shown = len(p.tabs) - 1
	}
	s.setCurrentFile(f)
	s.focus.Select(int(PaneEditor))
}

// ShowLauncherForSnapshot opens the launcher with query as its search text.
// It is used by the offscreen snapshot command, which has no input loop.
func (s *State) ShowLauncherForSnapshot(query string) {
	s.openQuick()
	if query == "" {
		return
	}
	s.quick.query.InsertText(query)
	result := s.snapshotQuickRank()
	s.quick.hits, s.quick.entries, s.quick.message, s.quick.rankedQ = result.hits, result.entries, result.message, query
	s.quick.cursor, s.quick.top = 0, 0
}

// reveal expands path's folders and puts the tree cursor on it.
func (s *State) reveal(path string) {
	if s.treeFind.active && findTreeMatch(s.treeFind.matches, path) < 0 {
		s.endTreeFind()
	}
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
	s.revealWant = ""
	if s.unreadAbove(path) != "" {
		s.revealWant = path // loadWanted reads the folders, then reveals it again
	}
	s.selectTreeID(path)
	s.showFolderOf(path)
}

// showFolderOf scrolls the tree up until the folder of path, the row just
// selected, is in sight: a row of its own, or pinned. The pins give way to a
// folder's last rows, so the file can stand under them as if it were in
// another folder.
func (s *State) showFolderOf(path string) {
	tree := s.filesTree()
	rows := tree.VisibleRows()
	at, ok := tree.IndexOf(s.treeRowOf(path))
	folder, shown := tree.IndexOf(s.treeRowOf(parentID(path)))
	if !ok || !shown || s.treeFind.active || s.treeRows <= 0 {
		return
	}
	for tree.Offset() > 0 && at < tree.Offset()+s.treeRows-1 {
		pins := tree.Pinned()
		if folder >= tree.Offset()+len(pins) || slices.ContainsFunc(pins, func(r flatui.TreeRow) bool { return r.ID == rows[folder].ID }) {
			break
		}
		tree.Scroll(-1)
		s.treeFrac = 0
	}
}

func (s *State) expand(id string) {
	expandTreePath(s.filesTree(), s.treeRowOf(id))
}

func expandTreePath(tree *flatui.Tree, id string) {
	if i, ok := tree.IndexOf(id); ok && !tree.VisibleRows()[i].Expanded {
		tree.Toggle(id)
	}
}

// App wires the state into a Flatte application.
func App(s *State) flatte.App[State] {
	return flatte.App[State]{State: s, Init: Init, Handle: Handle, View: View, Menus: Menus,
		ContextMenuAt: func(s *State, target string, press flatte.MouseEvent) []flatte.MenuItem {
			return s.itemsHere(ContextMenuAt(s, target, press))
		},
		OnExit: func(s *State) { s.stopLanguageServers() },
		Panic:  func(s *State, p flatte.Panic, fx flatte.Effects[State]) { s.onPanic(p, fx) }}
}

// Init starts the workspace scan, or with no folder open asks for one;
// the light editor starts only what editing its files needs.
func Init(s *State, fx flatte.Effects[State]) {
	s.hostAlone(fx)
	if s.shell == nil {
		s.startCommands(fx)
	}
	s.offerPreviousCrash(fx)
	if s.light {
		s.initLight(fx)
		return
	}
	if !s.noFolder {
		s.scan(fx)
		s.restore.pending = true // the settings are read first (settingsLoaded)
		s.followLoading(fx)
	}
	s.loadSettings(fx)
	s.startExtensions(fx)
	if s.newTab {
		s.focus.Select(int(PaneEditor)) // the picker's keys
	}
	s.readWelcome(false, s.noFolder && !s.newTab, fx) // with no folder, asks for one unless it is a new tab (its picker lists them)
	s.watchDisk(fx)
	s.pruneLocalStores(fx)
	if !s.noFolder { // else once one opens (switchTo)
		s.recoverChanges(fx)
		s.startWorkspaceServices(fx)
	}
}

// startWorkspaceServices starts what a workspace has and the light editor
// (or a window with no folder yet) does not: the agents' hook receiver and
// the branch, tree and git status watches.
func (s *State) startWorkspaceServices(fx flatte.Effects[State]) {
	s.startAgents(fx)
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
	s.repos, s.twins = map[string]bool{}, map[string]bool{}
	s.tree.SetSticky(true) // a scrolled file's folders stay at the top
	s.treeSource = s.rootNodes()
	var allowed map[string]bool
	if s.narrowed() {
		allowed = maps.Clone(s.touchMarks().mine)
		if allowed == nil {
			allowed = map[string]bool{}
		}
	}
	s.treeFindData = treeFindSnapshot{
		source:  s.treeSource,
		dirs:    maps.Clone(s.dirs),
		ignored: maps.Clone(s.ignored),
		allowed: allowed,
	}
	s.fileList = nil
	nodes := s.narrowNodes(s.treeSource)
	s.joined = nil
	if !s.settings.cfg.Files.NoJoinFolders {
		s.joined = map[string]string{}
		nodes = s.joinFolders(nodes, s.joined)
		// A folder with a row is in open ones: those joined to it stay open
		// when they get rows of their own.
		for _, id := range slices.Collect(maps.Keys(expanded)) {
			for up := parentID(id); up != "" && s.dirs[up] && !s.isSection(up); up = parentID(up) {
				expanded[up] = true
			}
		}
	}
	s.tree.SetNodes(nodes)
	if i, ok := s.tree.IndexOf(s.treeRowOf(cursor)); ok && cursor != "" {
		s.tree.SelectVisible(i)
	}
	pending := map[string]bool{}
	var open []string
	for id := range expanded {
		if !s.dirs[id] {
			continue
		}
		if !s.expandable[id] {
			pending[id] = true
			continue
		}
		open = append(open, s.treeRowOf(id))
	}
	s.tree.Expand(open...)
	if i, ok := s.tree.IndexOf(s.treeRowOf(anchor)); ok && anchor != "" {
		desired := max(i-len(s.tree.Pinned()), 0)
		s.tree.Scroll(desired - s.tree.Offset())
	}
	s.treeWatch.pendingExpanded = pending
	s.fitTree()
	if s.treeFind.active {
		s.treeFind.dirty = true
		s.treeFind.generation++
	}
}

func (s *State) treeNodes(es []workspace.Entry) []flatui.TreeNode {
	nodes := make([]flatui.TreeNode, 0, len(es))
	s.findTwins(es)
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
	left, wasEditor := s.currentFile().openFile, s.focused() == PaneEditor
	s.followNavigation() // where the caret is before the event: work that landed since may have moved it
	s.syncHits()         // and the search results where a file changed on disk has them
	_, s.keyed = ev.(flatte.KeyEvent)
	if m, press := ev.(flatte.MouseEvent); s.keyed || press && m.Action == flatte.MousePress {
		s.noteLook()
	}
	defer s.noteDocs()      // the very last: the documents as this window followed them (shareddocs.go)
	defer s.noteFocus()     // where the keyboard ended up, and came from (toolfocus.go)
	defer s.settleWaits(fx) // the commands whose tab went
	defer s.memoProblems()  // last: after every change the event and the follow-ups made
	defer s.refreshTreeFindIfDue(fx)
	defer s.loadWanted(fx)                                 // the folders a reveal or the shown file waits on
	defer func() { s.autoSaveLeft(left, wasEditor, fx) }() // auto-save on focus change, once the event is done

	defer s.requestFind(false, fx)                              // edits and file switches keep the matches current
	defer func() { s.colorize(s.currentFile().openFile, fx) }() // scrolling colors what comes into view (the file as of the end)
	defer s.colorizeDiff(fx)                                    // and so does the shown diff (after the refresh below)
	defer s.colorHits(fx)                                       // and so do the lines a search found
	defer s.colorizeMerge(fx)                                   // and the shown merge view
	defer s.refreshDiffs(fx)                                    // diffs follow edits to their files
	defer s.followProject(fx)                                   // the window turns to the project chosen
	defer s.followOpened()                                      // Files goes to the file shown, however it came to show
	defer s.revealTabs()                                        // the shown tabs stay in view
	defer s.syncMarkdown(fx, false)                             // rendered Markdown follows its text after pane loads
	defer s.followTouches()                                     // Files marks the selected agent's files as they change
	defer s.syncLanguage(fx)                                    // the language servers' documents follow the tabs and their text
	defer s.holdStale()                                         // but first, what was said of a text the disk has replaced
	defer s.syncChanges(fx)                                     // the gutter marks what changed since HEAD
	defer s.syncBlame(fx)                                       // blame is asked for the files that show it
	defer s.loadPanes(fx)                                       // every pane's file loads, however it came to show
	defer s.syncLogTree()                                       // the Git Log's branches, and the sessions on them
	defer s.syncOutline(fx)                                     // the outline uses the file's symbols
	defer s.followCompletion(fx)                                // the suggestions follow the word typed, or close
	defer s.followSnippet()                                     // a snippet's stops end when the caret leaves them
	defer s.followQuickFix()                                    // the quick fixes close when their text or caret moves
	defer s.syncTermPalette()                                   // terminals take the theme however it changed
	defer s.endRecordingAway()                                  // a shortcut's recording ends with the Settings page
	defer s.closeHiddenSelects()                                // and so does its open popup, or the Git Log's
	defer s.followAgentTerminals()                              // agents' terminals behind another tab hide, when set to
	defer s.followNavigation()                                  // a jump the event made goes into Go Back's history
	s.countInput(ev)
	switch e := ev.(type) {
	case flatte.AppearanceEvent:
		s.setAppearance(e.Appearance)
	case flatte.FocusEvent:
		s.windowFocus(e, fx)
	case flatte.LayoutEvent:
		s.layoutSelects(e)
		s.line, s.faces = e.Line, e.Faces
		s.column = s.codeColumn()
		if e.FramePoints.W > 0 && e.Frame.W > 0 { // the frame's own, never wider than it holds
			s.column = min(s.column, e.FramePoints.W/float64(e.Frame.W))
		}
		s.setMeasure(e.MeasureProse)
		s.adoptLayout(e.Rects, e.PointRects)
		s.refindResized(fx)
		if s.terms.reflowDue {
			s.reflowLater(fx)
		}
		if e.Line > 0 {
			s.sizes.inWindow()
		}
		s.fitRestored()
	case flatte.LeaveEvent:
		s.releaseTabs(e.ID)
		s.hideDiagnosticOnKey()
		if dv := s.shownDiff(); dv != nil {
			dv.noteHovered = false
		}
	case flatte.KeyEvent:
		s.taps = modifierTaps{}
		s.hideDiagnosticOnKey()
		s.releaseTabs("")
		if vertical := e.Key == flatte.KeyUp || e.Key == flatte.KeyDown; vertical && e.Mod == flatte.ModSuper ||
			(e.Key == flatte.KeyHome || e.Key == flatte.KeyEnd) && e.Mod == flatte.ModCtrl {
			s.navigationWatch.jump = true // the text's start or end: Go Back returns, when far
		}
		s.key(e, fx)
	case flatte.QuitRequest:
		s.requestQuit(fx)
	case flatte.OpenFilesEvent:
		s.openFiles(e.Paths, fx)
	case flatte.ResizeEvent:
		s.releaseTabs("")
		s.settings.choice.Close() // its side-by-side or pop-up form may change
		s.frameW, s.frameH = e.Width, e.Height
		if q := &s.quick; q.open {
			q.shown = s.quickRoom()
			q.reveal(q.cursor, q.rows())
		}
		s.wrapWaiting()
		s.wide = e.Width >= sessionsHideBelow
		s.leaveHidden()
	case flatte.MenuEvent:
		if s.inputMenu(e, fx) || s.areaMenu(e, fx) {
			return
		}
		if overlay := s.activeOverlay(); e.Target != "" && overlay != overlayNone &&
			(overlay != overlayBranches || !strings.HasPrefix(e.Target, branchRowPrefix)) &&
			(overlay != overlaySwitcher || !strings.HasPrefix(e.Target, spaceRowPrefix)) {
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
		s.modifierTap(e, fx)
	case flatte.MouseEvent:
		if e.Action != flatte.MouseMotion {
			s.taps = modifierTaps{} // a click between the taps
		}
		s.navigationWatch.press(e)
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
	clear(s.rects)
	for id, r := range rects {
		s.rects[id] = r
	}
	s.settings.focusPoints = nil
	if s.settingsShown() {
		s.settings.focusPoints = points // the event's geometry, until the next layout
	}
	for _, id := range []string{idTreePane, idSessionsPane, idOutlinePane, idEditorBar, idTabs + ".view", idTabs + ".content", idSettingsView, idSettingsContent, idSettingsGroups, idSideLeft, idSideRight, idRailLeft, idRailRight, idChangesView, idChangesContent, idBrief, idBriefAsked, idBriefAnswer, idBriefChecks, idBriefAsked + briefMore, idBriefAnswer + briefMore, idBriefChecks + briefMore, idAgentsView, idAgentsContent, idOutlineView, idOutlineContent, idSearchView, idSearchContent, idDiagnosticScroll, idDiagnosticContent} {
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
	for id := range s.agents.sessions {
		if r, ok := points[agentPrefix+id]; ok && s.pointRects != nil {
			s.pointRects[agentPrefix+id] = r
		}
	}
	if s.settingsShown() && s.line > 0 {
		s.settings.viewLines = points[idSettingsView].H / s.line
		s.measureShortcuts(points)
		if s.settings.revealDue {
			s.revealSettingsFocus()
		}
	}
	s.measureBranchReview(points)
	if r, ok := rects[idCommentText]; ok {
		s.commentBox.text.SetSize(r.W, r.H)
	}
	if r, ok := rects[idSendText]; ok {
		s.send.text.SetSize(r.W, r.H)
	}
	if r, ok := rects[idCommitMessage]; ok {
		s.commit.msg.SetSize(r.W, r.H)
	}
	if mv := s.shownMerge(); mv != nil && mv.editing {
		if r, ok := rects[idMergeEditText]; ok {
			mv.edit.SetSize(r.W, r.H)
		}
	}
	clear(s.splitRects)
	for id, r := range rects {
		if strings.HasPrefix(id, splitBoxPrefix) {
			if s.splitRects == nil {
				s.splitRects = map[string]layout.Rect{}
			}
			s.splitRects[id] = r
		}
	}
	for i, pane := range s.panes {
		prefix := paneID(i)
		if i == s.pane {
			prefix = ""
		}
		for j := range pane.tabs {
			id := prefix + tabPrefix + strconv.Itoa(j)
			if r, ok := rects[id]; ok {
				s.rects[id] = r
			}
		}
		for _, id := range []string{prefix + idTabs + ".view", prefix + idTabs + ".content"} {
			if r, ok := rects[id]; ok {
				s.rects[id] = r
			}
		}
	}
	if r, ok := rects[idTreeBody]; ok {
		n := r.H
		if rows, ok := s.treeRowsIn(points); ok {
			n = rows
		}
		if !s.treeFind.active {
			s.tree.SetHeight(n)
		}
		s.filesTree().SetHeight(n)
		s.treeRows = n
		s.fitTree()
	}
	clear(s.paneBodies)
	for i := range s.panes {
		prefix := paneID(i)
		if i == s.pane {
			prefix = ""
		}
		bodyID := prefix + idEditorBody
		if s.panes[i].terminal() != nil {
			bodyID = prefix + idTermBody
		}
		if r, ok := points[bodyID]; ok { // pictures under live Markdown lines are sized by it (pictureRoom)
			if s.pointRects == nil {
				s.pointRects = map[string]layout.PointRect{}
			}
			s.pointRects[bodyID] = r
		}
		if r, ok := rects[bodyID]; ok {
			if s.paneBodies == nil {
				s.paneBodies = map[int]layout.Rect{}
			}
			s.paneBodies[i] = r
		}
	}
	if r, ok := rects[idEditorBody]; ok {
		s.useBody(r)
	} else if r, ok := rects[idTermBody]; ok {
		s.useBody(r)
	}
	s.clampPanes()
	s.adoptTerms(rects, points)
	s.adoptTabs(rects, points)
	s.showCommitMessage()
	s.measureLists(points)
	s.measureProblems()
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
	for _, row := range s.filesTree().Pinned() {
		if r, ok := points[treePinPrefix+row.ID]; ok {
			top, rowH = min(top, r.Y), r.H
		}
	}
	for _, row := range s.filesTree().VisibleRows() {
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
	tree := s.filesTree()
	if s.smooth(m) && s.treeRowPts > 0 {
		pos := float64(tree.Offset()) + s.treeFrac + lines
		whole := math.Floor(pos)
		before := tree.Offset()
		tree.Scroll(int(whole) - tree.Offset())
		s.treeFrac = pos - whole
		if float64(tree.Offset()) != whole || s.treeAtEnd() {
			s.treeFrac = 0 // stopped at the top or the end
		}
		if s.treeFind.active && tree.Offset() == before && ((lines > 0 && s.treeAtEnd()) || (lines < 0 && before == 0)) {
			dir := 1
			if lines < 0 {
				dir = -1
			}
			s.advanceTreeFindPage(dir)
		}
		return
	}
	s.treeFrac = 0
	s.treeWheel += lines
	rows := int(s.treeWheel) // toward zero, keeping the remainder's sign
	s.treeWheel -= float64(rows)
	if rows != 0 {
		before := tree.Offset()
		tree.Scroll(rows)
		if s.treeFind.active && tree.Offset() == before && ((rows > 0 && s.treeAtEnd()) || (rows < 0 && before == 0)) {
			dir := 1
			if rows < 0 {
				dir = -1
			}
			s.advanceTreeFindPage(dir)
		}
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
	// A held tab is cancelled by Esc before any binding sees the key.
	if s.tabDrag.hold.held && k.Key == flatte.KeyEscape && k.Mod == 0 {
		s.cancelTabDrag()
		return
	}
	if s.railDrag.hold.held && k.Key == flatte.KeyEscape && k.Mod == 0 {
		s.cancelRailDrag()
		return
	}
	if s.treeDrag.hold.held && k.Key == flatte.KeyEscape && k.Mod == 0 {
		s.endTreeDrag("", false)
		return
	}
	if s.settings.recording != "" && s.settingsShown() { // a chord being recorded is never run
		s.recordShortcut(k, fx)
		return
	}
	if s.docInfo.open && !s.is(k, mParameterInfo) && !s.is(k, mQuickDoc) {
		s.closeDocInfo() // any other key ends the answer at the caret
		if k.Key == flatte.KeyEscape && k.Mod == 0 && !s.completion.open {
			return // and Esc does only that: the caret stays in the code
		}
	}
	if s.chordWait.on { // a sequence's second stroke is the sequence's
		s.secondStroke(k, fx)
		return
	}
	if s.focused() != PaneTerminal && s.is(k, mQuit) {
		s.requestQuit(fx)
		return
	}
	if s.inputCommand(k, fx) {
		return
	}
	if s.overlayKey(k, fx) {
		return
	}
	if s.onboardKey(k, fx) || s.newTabKey(k, fx) {
		return
	}
	if s.is(k, mNextWaiting) { // who waits for the user, from any pane: a terminal has the keys while an agent works
		s.nextWaiting(1, fx)
		return
	}
	if s.is(k, mTerminalFocus) { // ⌃`: the terminal's own toggle, from any pane
		s.toggleTerminalFocus(fx)
		return
	}
	if s.focused() == PaneTerminal {
		s.terminalKey(k, fx)
		return
	}
	if s.treeEditKey(k, fx) {
		return
	}
	if s.focused() == PaneTree && s.treeFind.active && s.treeFindKey(k, fx) {
		return
	}
	if s.focused() == PaneTree && !s.treeFind.active && printableTreeQuery(k) && !s.noFolder && !s.scanning && s.scanErr == nil {
		switch named := s.treeTyping.takes(k, ' ', time.Now()); {
		case k.Rune == '/':
			s.beginTreeFind()
		case !named: // Space shows the file, the keyboard staying in the tree
			if id := s.tree.CursorID(); !s.dirs[id] {
				s.activate(id, false, fx)
				s.focus.Select(int(PaneTree))
			}
		default:
			s.tree.Handle(idTreeRows, k)
			s.treePicked = s.tree.CursorID()
		}
		return
	}
	if s.focused() == PaneSearch && s.searchKey(k, fx) { // its fields type before shortcuts
		return
	}
	if s.focused() == PaneCommit && s.commitKey(k, fx) { // the message types before shortcuts
		return
	}
	if s.focused() == PaneGitLog && s.gitLog.open && s.logKey(k, fx) { // its filters type before shortcuts
		return
	}
	if s.mergeEditing() != nil && s.mergeKey(k, fx) { // and so does a merge's hand-written result
		return
	}
	if s.focused() == PaneEditor && (s.completionKey(k, fx) || s.snippetKey(k) || s.quickFixKey(k, fx)) { // the popups' keys before the commands' (⌃P, ⌃N)
		return
	}
	if s.renameKey(k, fx) || s.shortcut(k, fx) {
		return
	}
	if s.agentsKey(k, fx) {
		return
	}
	if s.focused() == PaneSessions && k.Key == flatte.KeyEscape && s.agents.selected != "" {
		s.selectAgent("") // Files stops following it
		return
	}
	if (s.focused() == PaneTree || s.focused() == PaneSessions) && s.inWindow() && k.Key == flatte.KeyEscape && k.Mod == 0 {
		s.focusEditor() // as from every other tool
		return
	}
	// The editor takes keys first: Tab types a tab there. Escape steps back:
	// extra cursors, then the selection, then, in a terminal, focus to the
	// files. In a window it stays: Escape there makes sure nothing is open.
	if s.focused() == PaneEditor {
		if s.settingsKey(k, fx) || s.editorShortcut(k, fx) || s.diffKey(k, fx) || s.changesKey(k, fx) || s.historyKeyEvent(k, fx) || s.outputKey(k, fx) || s.mergeKey(k, fx) {
			return
		}
		if s.findShown() && s.find.focused && s.findKeyEvent(k, fx) {
			return
		}
		if k.Key == flatte.KeyEscape {
			// Pages (Settings, diffs, lists) and an empty editor have no
			// buffer to ask about selections: focus goes back to the files.
			d := s.currentFile().doc
			switch {
			case !s.currentFile().ready() && !s.inWindow():
				s.focus.Select(int(PaneTree))
			case !s.currentFile().ready():
			case d.Multi():
				d.Collapse()
			case hasSelection(d):
				d.SetCursor(d.Cursor(), false)
			case !s.inWindow():
				s.focus.Select(int(PaneTree))
			}
			if s.focused() == PaneTree {
				s.leaveHidden()
			}
			return
		}
		if s.editorKey(k, fx) {
			s.typedForCompletion(k, fx)
			return
		}
	}
	if s.focused() == PaneOutline && s.outlineKey(k, fx) {
		return
	}
	if s.focused() == PaneProblems && s.problemsKey(k, fx) {
		return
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
		s.treePicked = s.filesTree().CursorID()
	}
}

func (s *State) treeKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	tree := s.filesTree()
	id := tree.CursorID()
	if s.treeShortcut(k, fx) { // New File, Rename and Move to Trash by the keymap
		return
	}
	switch {
	case s.treeCut != "" && k.Key == flatte.KeyEscape && k.Mod == 0:
		s.treeCut = ""
	case s.treeCut != "" && k.Mod == flatte.ModCtrl && k.Rune == 'v' && !s.inWindow(): // a terminal keeps ⌘V to itself
		s.editMenu(mPaste, fx)
	case isRune(k, 'k'):
		tree.MoveUp()
	case isRune(k, 'j'):
		tree.MoveDown()
	case k.Key == flatte.KeyLeft || isRune(k, 'h'):
		tree.Handle(idTreeRows, flatte.KeyEvent{Key: flatte.KeyLeft}) // folds, else the folder it is in
	case k.Key == flatte.KeyRight || isRune(k, 'l'):
		if row, ok := s.cursorRow(); ok && row.Expandable && !row.Expanded {
			s.toggle(id, fx) // a folder not yet read is read as it opens
		} else if k.Key == flatte.KeyRight {
			tree.Handle(idTreeRows, k) // an open folder's first child
		}
	case k.Key == flatte.KeyEnter:
		s.activate(id, true, fx)
	default:
		tree.Handle(idTreeRows, k) // ↑ ↓, Home End, the pages, ⌘↑ ⌘↓, type-ahead
	}
}

func (s *State) cursorRow() (flatui.TreeRow, bool) {
	tree := s.filesTree()
	i, ok := tree.IndexOf(tree.CursorID())
	if !ok {
		return flatui.TreeRow{}, false
	}
	return tree.VisibleRows()[i], true
}

func (s *State) selectTreeID(id string) {
	if s.treeFind.active {
		if match := findTreeMatch(s.treeFind.matches, id); match >= 0 {
			page := s.treeFind.cursor / treeFindPageSize
			s.treeFind.cursor = match
			if match/treeFindPageSize != page {
				s.buildTreeFindPage()
				return
			}
		}
	}
	tree := s.filesTree()
	if i, ok := tree.IndexOf(s.treeRowOf(id)); ok {
		tree.SelectVisible(i)
		s.treePicked = tree.CursorID()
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

// toggle expands or collapses folder id. Expanding a Pending (unread)
// folder loads its children off the loop the first time.
func (s *State) toggle(id string, fx flatte.Effects[State]) {
	tree := s.filesTree()
	tree.Toggle(id)
	if !s.pending[id] || s.loading[id] || !treeExpanded(tree, id) {
		return
	}
	s.loadPending(id, fx)
}

func (s *State) loadPending(id string, fx flatte.Effects[State]) {
	if treeExpanded(s.filesTree(), id) {
		s.loadDir(id, fx)
	}
}

// loadDir reads Pending folder id off the loop (and, within the scan
// budget, its subfolders), then grafts it into the tree.
func (s *State) loadDir(id string, fx flatte.Effects[State]) {
	if !s.pending[id] || s.loading[id] {
		return
	}
	if s.loading == nil {
		s.loading = map[string]bool{}
	}
	s.loading[id] = true
	s.cancelTreeWatch()
	root, epoch, top, rel, budget := s.root, s.treeEpoch, s.root, id, s.deps.scanBudget
	if f := s.folderOf(id); f != nil {
		top = f.path
		rel = strings.TrimPrefix(id, f.path+"/")
	}
	flatte.Go(fx, "workspace.dir",
		func(context.Context) (directoryListing, error) {
			e, err := workspace.ScanDir(top, rel, budget)
			if err != nil {
				return directoryListing{}, err
			}
			kids := e.Children
			if top != root {
				prefixPaths(kids, top)
			}
			watchRoot := top
			if abs, err := filepath.Abs(top); err == nil {
				watchRoot = abs
			}
			return directoryListing{children: kids, repo: e.Repo, dirs: workspace.WatchDirs(watchRoot, workspace.Entry{Children: kids})}, nil
		},
		func(s *State, listing directoryListing, err error) {
			if s.root == root && s.treeEpoch == epoch {
				s.graft(id, listing, err)
				s.refreshQuickTree(fx)
				s.syncProjectSymbolIndex(nil, fx)
				s.reloadPendingDirs(fx)
				s.loadWanted(fx)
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
	return treeExpanded(&s.tree, s.treeRowOf(id))
}

func treeExpanded(tree *flatui.Tree, id string) bool {
	i, ok := tree.IndexOf(id)
	return ok && tree.VisibleRows()[i].Expanded
}

// graft puts a loaded folder's children into s.entries. An unreadable
// folder becomes an empty, loaded one rather than loading forever.
type directoryListing struct {
	children []workspace.Entry
	repo     bool
	dirs     []string
}

func (s *State) graft(id string, listing directoryListing, err error) {
	kids, dirs := listing.children, listing.dirs
	delete(s.loading, id)
	in := &s.entries
	if f := s.folderOf(id); f != nil {
		in = &f.entries
	}
	if e := ownEntry(in, id); e != nil {
		e.Pending = false
		e.Children = nil
		if err == nil {
			e.Children, e.Repo = kids, listing.repo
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
		shown := s.currentFile().path
		switch want := s.revealWant; {
		case want != "" && strings.HasPrefix(want, id+"/"):
			s.reveal(want)
		case err == nil && (shown == id || strings.HasPrefix(shown, id+"/")):
			s.follow(shown)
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

// ownEntry is findEntry to change what it finds: the lists on the way to it
// are copied, as a look at the tree off the loop reads those there were.
func ownEntry(e *workspace.Entry, path string) *workspace.Entry {
	if e.Path == path {
		return e
	}
	for i, c := range e.Children {
		if c.Path == path || strings.HasPrefix(path, c.Path+"/") {
			if findEntry(&c, path) == nil {
				return nil
			}
			e.Children = slices.Clone(e.Children)
			return ownEntry(&e.Children[i], path)
		}
	}
	return nil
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
func hasSelection(d *editor.View) bool {
	_, _, ok := d.Selection()
	return ok
}
