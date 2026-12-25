package app

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/vcs"
)

const actNewTerminalHere = "terminal.newHere"

var splitSides = []struct {
	zone  dropZone
	label string
}{{dropRight, "Right"}, {dropLeft, "Left"}, {dropBottom, "Down"}, {dropTop, "Up"}}

func sideItems(act, arg string, disabled bool) []flatte.MenuItem {
	var out []flatte.MenuItem
	for _, sd := range splitSides {
		it := action(act, strconv.Itoa(int(sd.zone))+":"+arg, sd.label)
		it.Disabled = disabled
		out = append(out, it)
	}
	return out
}

func sideArg(arg string) (dropZone, string, bool) {
	z, rest, ok := strings.Cut(arg, ":")
	n, err := strconv.Atoi(z)
	return dropZone(n), rest, ok && err == nil && n >= int(dropLeft) && n <= int(dropBottom)
}

// ContextMenu is the menu for a right-click on target. In an editor pane's
// code or diff and in the terminal, an item is a menu bar command, run
// where the click was (contextChoice). Elsewhere it names the thing
// clicked (act), by what identifies it rather than by its row, which may
// move while the menu is open.
func ContextMenu(s *State, target string) []flatte.MenuItem {
	return ContextMenuAt(s, target, flatte.MouseEvent{})
}

// ContextMenuAt is ContextMenu for the right press that opens it: in the
// code, the link offered is the one under the press (the caret's when the
// press is the zero event or outside the pane).
func ContextMenuAt(s *State, target string, press flatte.MouseEvent) []flatte.MenuItem {
	if f := s.inputAt(target); f != nil {
		return f.EditMenu()
	}
	if a := s.areaAt(target); a != nil {
		return a.EditMenu()
	}
	if overlay := s.activeOverlay(); overlay != overlayNone {
		if overlay == overlayBranches && strings.HasPrefix(target, branchRowPrefix) {
			return s.branchContextMenu(target)
		}
		if overlay == overlaySwitcher && strings.HasPrefix(target, spaceRowPrefix) {
			return s.switcherContextMenu(target)
		}
		return nil
	}
	i, base, other := paneOf(target)
	if !other {
		i = s.pane
	}
	var v paneView
	if other {
		if i < 0 || i >= len(s.panes) || i == s.pane {
			return nil
		}
		v = s.paneView(i)
	}
	if _, mark := rowOf(base, idMarkPrefix); mark { // a change marker is over the code
		base, press = idEditorBody, flatte.MouseEvent{}
	}
	_, find := rowOf(base, idNeedleMark)
	if _, done := rowOf(base, idRemarkDone); find || done {
		base, press.TargetRect = idEditorBody, s.editorBody
		if other {
			press.TargetRect = v.body
		}
	}
	if base == idEditorBody {
		newTerm := s.newTerminalHereItem(i)
		if other {
			return append(s.codeMenuAt(v, press), newTerm...)
		}
		return append(s.codeMenuAt(s.paneView(s.pane), press), newTerm...)
	}
	if n, ok := rowOf(base, tabPrefix); ok {
		return s.tabMenuAtPane(i, n)
	}
	if n, ok := rowOf(base, tabClosPrefix); ok {
		return s.tabMenuAtPane(i, n)
	}
	if n, ok := listRowOf(strings.TrimSuffix(base, needleDismiss), needlePrefix); ok {
		if other {
			return s.needleRowMenu(v.shownChanges(), n)
		}
		return s.needleRowMenu(s.shownChanges(), n)
	}
	if n, ok := rowOf(base, changeRowPrefix); ok {
		if other {
			return s.changeMenuAt(v, n)
		}
		return s.changeMenu(n)
	}
	if n, ok := rowOf(base, historyRowPrefix); ok {
		if !other {
			v = s.paneView(s.pane)
		}
		return historyMenu(v.shownHistory(), n)
	}
	switch {
	case base == idTermBody:
		tm := s.terminalAtPane(i)
		if tm == nil || tm.screen.MouseMode() && !tm.exited {
			return nil
		}
		return slices.Concat(s.terminalLinkMenu(tm, press), s.terminalMenu(tm), s.newTerminalHereItem(i))
	case other:
		return nil
	case strings.HasPrefix(target, commitRowPrefix):
		return s.commitRowMenu(strings.TrimSuffix(strings.TrimPrefix(target, commitRowPrefix), commitActSuffix))
	case strings.HasPrefix(target, treeRowPrefix):
		return s.treeMenu(strings.TrimPrefix(target, treeRowPrefix))
	case strings.HasPrefix(target, treeChevronPrefix):
		return s.treeMenu(strings.TrimPrefix(target, treeChevronPrefix))
	case strings.HasPrefix(target, treePinPrefix):
		return s.treeMenu(strings.TrimPrefix(target, treePinPrefix))
	case overTreeBody(target) || target == idTreePane:
		items := []flatte.MenuItem{{ID: mAddFolder, Label: "Add Folder to Workspace…"}, menuSep}
		items = append(items, treeCreateItems("")...)
		items = append(items, s.placeMenu("", s.rootAbs())...)
		return append(items, menuSep, s.moveSideItem("files"))
	case strings.HasPrefix(target, agentPrefix):
		return s.agentMenu(strings.TrimPrefix(target, agentPrefix))
	case target == idAgentsView || target == idAgentsContent || target == idSessionsPane:
		return []flatte.MenuItem{s.commandItem(mNewAgent), s.commandItem(mNewAgentWith), menuSep, s.moveSideItem("agents")}
	case target == idProblemsPane || target == idProblemsView || target == idProblemsContent || strings.HasPrefix(target, problemsRowPrefix):
		return s.problemsMenu(target)
	case strings.HasPrefix(target, logRefPrefix):
		return s.logRefMenu(strings.TrimPrefix(target, logRefPrefix))
	case strings.HasPrefix(target, logRowPrefix):
		if n, ok := listRowOf(target, logRowPrefix); ok {
			return s.logRowMenu(n)
		}
	case strings.HasPrefix(target, logFilePrefix):
		if n, ok := listRowOf(target, logFilePrefix); ok {
			return s.logFileMenu(n)
		}
	case target == idOutlinePane || target == idOutlineView || target == idOutlineContent || strings.HasPrefix(target, outlineRowPrefix):
		return []flatte.MenuItem{s.moveSideItem("outline")}
	case strings.HasPrefix(target, toolPrefix):
		if id := strings.TrimPrefix(target, toolPrefix); id != "" {
			if _, ok := s.toolFor(id); ok {
				return []flatte.MenuItem{s.moveToolMenu(id)}
			}
		}
	}
	return nil
}

// rowOf is the number after prefix in target.
func rowOf(target, prefix string) (int, bool) {
	rest, ok := strings.CutPrefix(target, prefix)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(rest)
	return n, err == nil && n >= 0
}

// listRowOf is rowOf for a kit.ListRow's ID: a press on the row's detail
// column (kit.DetailID) is the row's.
func listRowOf(target, prefix string) (int, bool) {
	return rowOf(strings.TrimSuffix(target, strings.TrimPrefix(kit.DetailID(prefix), prefix)), prefix)
}

// codeMenuAt is the menu over a pane's code or diff, for the press that
// opens it.
func (s *State) codeMenuAt(v paneView, press flatte.MouseEvent) []flatte.MenuItem {
	item := s.commandItem
	sep := flatte.MenuItem{Separator: true}
	changes, compare := item(mShowChanges), item(mCompareWith)
	compare.Keys = nil // its chord is the Files tree's
	copyPath := flatte.MenuItem{ID: mCopyPath, Label: "Copy Path"}
	var links []flatte.MenuItem // a link under the pointer
	if v.file.ready() && !isPage(v.file.path) {
		// The menu is built before the press reaches Handle: the link is
		// the one under the press, in the active pane (the caret's
		// otherwise, as a choice moves the caret there).
		at := v.file.doc.Cursor()
		if press.Target != "" && v.index == s.pane {
			at = s.posAt(s.codeCell(press, press.TargetRect))
		}
		if v.live() {
			links = s.linkItems(v, at)
		} else {
			links = s.codeLinkItems(v.file.openFile, at)
		}
	}
	if key, ok := diffOf(v.file.path); ok {
		changes.Label = "Show File"
		items := []flatte.MenuItem{item(mNextChange), item(mPrevChange), sep}
		if dv := s.diffs[key]; dv != nil && dv.reviewing() {
			about := []flatte.MenuItem{item(mComment)}
			if f, ok := s.needleUnder(v, dv, press); ok {
				about = needleMenu(dv.review, f.id)
			}
			items = append(append(append(items, item(mNextUnreviewed), item(mAcceptNext), sep), about...), s.sendMenu(sendFromCode), sep)
		}
		if dv := s.diffs[key]; dv != nil && dv.picking() {
			items = append(items, s.stageLinesItemOf(dv), sep)
		}
		return append(append(items, changes, copyPath, sep), s.splitItemsAt(v.file.path, false)...)
	}
	if !v.file.ready() || isPage(v.file.path) {
		return nil
	}
	return append(append(append(append([]flatte.MenuItem{
		item(mCut), item(mCopy), item(mPaste), item(mSelectAll),
		sep,
		item(mFind), item(mReplace), item(mNextMatch),
		sep, item(mGoToDefinition),
	}, s.typeItems(v.file.openFile)...), []flatte.MenuItem{item(mGoToTest), item(mFindUsages),
		{Label: "Refactor", Items: s.refactorItems(), Disabled: !s.hasServer()},
		sep, s.softWrapItem(),
		sep, s.sendMenu(sendFromCode),
		sep, changes, compare, item(mCompareClipboard), {Label: "Git", Items: s.gitFileItems()}, s.localHistoryItems(), copyPath, sep,
	}...), links...), s.splitItemsAt(v.file.path, false)...)
}

// contextChoice makes the place a context menu was opened on the one its
// choice acts on: the pane active, the code focused, and, for a choice
// about the text there, the caret under the pointer unless that is within
// a selection.
func (s *State) contextChoice(e flatte.MenuEvent) {
	i, base, other := paneOf(e.Target)
	if base == idTermBody {
		if !other {
			i = s.pane
		}
		s.activateTermPane(i)
		if tm := s.terms.current(); tm != nil && e.Press.Target != "" && (e.ID == mSelectOutput || e.ID == mCopyOutput) {
			_, y := s.termPoint(e.Press)
			tm.pickAt(y) // the command right-clicked
		}
		return
	}
	if other {
		s.activatePane(i)
	}
	if base != idEditorBody {
		return
	}
	s.focus.Select(int(PaneEditor))
	s.find.focused = false
	switch e.ID {
	case mCut, mCopy, mPaste, mNextMatch, mGoToDefinition, mGoToDeclaration, mGoToTypeDefinition, mGoToTest, mFindUsages,
		mRename, mRefactorThis, mExtractFunction, mExtractVariable, mInline, mMoveRefactor:
	default:
		if !strings.HasPrefix(e.ID, actSendAgent+actSep) || e.Press.Target == "" { // Send to Agent: the line under the pointer
			return
		}
	}
	if !s.currentFile().ready() {
		return
	}
	p := s.posAt(s.codeCell(e.Press, e.Press.TargetRect))
	sels, _ := s.currentFile().doc.Sels()
	for _, sel := range sels {
		from, to := sel.Range()
		if !sel.Empty() && !p.Less(from) && !to.Less(p) {
			return
		}
	}
	s.currentFile().doc.SetCursor(p, false)
}

// copyPath is the full path of what tab path shows: a file, or a diff's.
func (s *State) copyPath(path string) string {
	if key, ok := diffOf(path); ok {
		path, _ = splitDiffKey(key)
	}
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(s.rootAbs(), filepath.FromSlash(path))
}

// Context menu actions: the item's ID is the action and what it acts on
// (a path, a terminal or a session), joined by actSep.
const (
	actCloseTab         = "tab.close"
	actCloseOthers      = "tab.closeOthers"
	actCloseRight       = "tab.closeRight"
	actKeepTab          = "tab.keep"
	actMoveSide         = "side.move" // arg: a side pane's tool ID
	actMoveTool         = "tool.move" // arg: a tool ID, "|", a rail group's name
	actOpen             = "path.open"
	actOpenSide         = "path.openSide"
	actChanges          = "path.changes"
	actCopy             = "path.copy"
	actCopyRel          = "path.copyRelative"
	actReveal           = "path.reveal"
	actRevealTree       = "path.files"
	actTerminalHere     = "path.terminal"
	actFold             = "folder.fold"
	actReview           = "change.review"
	actTermClose        = "terminal.close"
	actTermRename       = "terminal.rename"
	actTermSplit        = "terminal.split"
	actTermMove         = "terminal.move"
	actTermHide         = "terminal.hide"
	actSplitTab         = "tab.split"
	actGoTo             = "agent.terminal"
	actResume           = "agent.resume"
	actForget           = "agent.forget"
	actRename           = "agent.rename"
	actReviewAgent      = "agent.review"
	actAddFolder        = "folder.add"
	actRemoveFolder     = "folder.remove"
	actRefresh          = "folder.refresh"
	actFolderChanges    = "folder.changes"
	actFindInFolder     = "folder.find"
	actAgentHere        = "folder.agent"
	actNewFile          = "tree.newFile"
	actNewDir           = "tree.newFolder"
	actRenamePath       = "tree.rename"
	actMovePath         = "tree.move"
	actCutPath          = "tree.cut"
	actPastePath        = "tree.paste"
	actDuplicatePath    = "tree.duplicate"
	actTrashPath        = "tree.trash"
	actTermLink         = "terminal.openLink"
	actCompareWith      = "path.compareWith"
	actCompareClipboard = "path.compareClipboard"
	actSep              = "\x00"
	actNeedleComment    = "find.comment"
	actNeedleDismiss    = "find.dismiss"
)

func action(act, arg, label string) flatte.MenuItem {
	return flatte.MenuItem{ID: act + actSep + arg, Label: label}
}

var menuSep = flatte.MenuItem{Separator: true}

// placeMenu is what any file or folder offers: rel is its path in the
// workspace ("" outside it, or for the workspace itself), abs on disk.
func (s *State) placeMenu(rel, abs string) []flatte.MenuItem {
	items := []flatte.MenuItem{
		action(actTerminalHere, abs, "Open Terminal Here"),
		menuSep,
		action(actCopy, abs, "Copy Path"),
	}
	if rel != "" {
		items = append(items, action(actCopyRel, rel, "Copy Relative Path"))
	}
	if s.deps.revealPath != nil {
		items = append(items, action(actReveal, abs, "Reveal in Finder"))
	}
	return items
}

// fileMenu is placeMenu for path as tabs name it: relative in the
// workspace, absolute outside.
func (s *State) fileMenu(path string) []flatte.MenuItem {
	rel := path
	if filepath.IsAbs(path) {
		rel = ""
	}
	return s.placeMenu(rel, s.copyPath(path))
}

func (s *State) tabMenuAtPane(p, i int) []flatte.MenuItem {
	if p < 0 || p >= len(s.panes) || i < 0 || i >= len(s.panes[p].tabs) {
		return nil
	}
	t := s.panes[p].tabs[i]
	if t.terminal != nil {
		items := s.terminalTabMenu(slices.Index(s.terms.list, t.terminal))
		return append(items, s.newTerminalHereItem(p)...)
	}
	items := s.tabMenuAt(s.panes[p].tabs, i)
	return append(items, s.newTerminalHereItem(p)...)
}

func (s *State) tabMenuAt(tabs []paneTab, i int) []flatte.MenuItem {
	if i < 0 || i >= len(tabs) {
		return nil
	}
	t := tabs[i]
	others, right := action(actCloseOthers, t.path, "Close Others"), action(actCloseRight, t.path, "Close to the Right")
	others.Disabled, right.Disabled = len(tabs) < 2, i == len(tabs)-1
	items := []flatte.MenuItem{action(actCloseTab, t.path, "Close"), others, right, s.reopenItem()}
	if t.preview {
		items = append(items, menuSep, action(actKeepTab, t.path, "Keep Open"))
	}
	split := flatte.MenuItem{ID: "tab.splitMenu", Label: "Split", Items: sideItems(actSplitTab, t.path, s.filePaneCount() >= maxPanes)}
	items = append(items, menuSep, split)
	if _, diff := diffOf(t.path); isPage(t.path) && !diff {
		return items
	} else if !diff {
		side := action(actOpenSide, t.path, "Open to the Side")
		side.Disabled = s.filePaneCount() >= maxPanes
		items = append(append(items, menuSep, side, action(actChanges, t.path, "Show Changes")), compareItems(t.path)...)
		items = append(items, action(actRevealTree, t.path, "Show in "+s.filesTitle()))
	}
	path := t.path
	if key, ok := diffOf(path); ok {
		path, _ = splitDiffKey(key)
	}
	return append(append(items, menuSep), s.fileMenu(path)...)
}

func (s *State) newTerminalHereItem(p int) []flatte.MenuItem {
	return []flatte.MenuItem{action(actNewTerminalHere, strconv.Itoa(p), "New Terminal Here")}
}

func (s *State) treeMenu(id string) []flatte.MenuItem {
	if id == "" || strings.HasSuffix(id, placeholderSuffix) {
		return nil
	}
	if s.dirs[id] {
		label := "Expand"
		for _, r := range s.filesTree().VisibleRows() {
			if r.ID == id && r.Expanded {
				label = "Collapse"
			}
		}
		items := append(treeCreateItems(id), action(actFindInFolder, id, "Find in Folder…"), action(actFold, id, label), menuSep)
		if s.isSection(id) {
			abs := s.copyPath(id)
			items = append(items, s.pasteItem(id), menuSep, action(actFolderChanges, abs, "Show Folder's Changes"), action(actLogHistory, abs, "Show History"), localHistoryPathItem(id), action(actAgentHere, abs, "New Agent Session Here"), action(actRefresh, id, "Refresh"))
			if id != rootID {
				items = append(items, action(actRemoveFolder, id, "Remove from Files"))
			}
			return append(append(items, menuSep), s.placeMenu("", abs)...)
		}
		items = append(items, action(actRenamePath, id, "Rename…"), action(actCutPath, id, "Cut"), s.pasteItem(id), action(actMovePath, id, "Move to Folder…"), action(actLogHistory, s.copyPath(id), "Show History"), menuSep, action(actTrashPath, id, treeTrashLabel()), menuSep, localHistoryPathItem(id), s.sendMenu(sendFromTree+id), menuSep)
		return append(items, s.fileMenu(id)...)
	}
	if p, ok := s.treePair(); ok && (id == p.first || id == p.second) {
		return []flatte.MenuItem{action(actCompareWith, p.first+"\n"+p.second, "Compare")}
	}
	side := action(actOpenSide, id, "Open to the Side")
	side.Disabled = s.filePaneCount() >= maxPanes
	items := append(treeCreateItems(id), action(actRenamePath, id, "Rename…"), action(actCutPath, id, "Cut"), s.pasteItem(id), action(actMovePath, id, "Move to Folder…"), action(actDuplicatePath, id, "Duplicate"), action(actTrashPath, id, treeTrashLabel()), menuSep)
	items = append(append(items, action(actOpen, id, "Open"), side, action(actChanges, id, "Show Changes")), compareItems(id)...)
	return append(append(items, localHistoryPathItem(id), menuSep, s.sendMenu(sendFromTree+id), menuSep), s.fileMenu(id)...)
}

func treeCreateItems(id string) []flatte.MenuItem {
	return []flatte.MenuItem{
		action(actNewFile, id, "New File…"),
		action(actNewDir, id, "New Folder…"),
		menuSep,
	}
}

func (s *State) changeMenu(i int) []flatte.MenuItem {
	cl := s.shownChanges()
	return s.changeMenuFor(cl, i)
}

func (s *State) changeMenuAt(v paneView, i int) []flatte.MenuItem {
	return s.changeMenuFor(v.shownChanges(), i)
}

func (s *State) changeMenuFor(cl *changeList, i int) []flatte.MenuItem {
	if cl == nil || i >= len(cl.rows) {
		return nil
	}
	r := cl.rows[i]
	open := action(actOpen, r.path, "Open File")
	open.Disabled = r.Status == vcs.Deleted
	return append([]flatte.MenuItem{action(actReview, r.path, "Review Changes"), open, menuSep}, s.fileMenu(r.path)...)
}

// terminalMenu is the menu over the terminal, unless its program has asked
// for the mouse: the click is the program's then.
func (s *State) terminalMenu(tm *terminal) []flatte.MenuItem {
	if tm == nil || tm.screen.MouseMode() && !tm.exited {
		return nil
	}
	item := s.commandItem
	cp := item(mCopy)
	cp.Disabled = tm.sel.Empty()
	paste := item(mPaste)
	paste.Disabled = tm.exited
	items := []flatte.MenuItem{cp, paste, menuSep}
	if tm.screen.HasMarks() { // a right click picked the command under it
		items = append(items, item(mSelectOutput), item(mCopyOutput), menuSep)
	}
	items = append(items, item(mClearTerm), menuSep)
	return append(items, s.terminalTabMenu(slices.Index(s.terms.list, tm))...)
}

func (s *State) terminalTabMenu(i int) []flatte.MenuItem {
	if i < 0 || i >= len(s.terms.list) {
		return nil
	}
	tm := s.terms.list[i]
	items := []flatte.MenuItem{s.commandItem(mNewTerm)}
	if sess := s.sessionIn(tm); sess != nil {
		items = append(items, menuSep, action(actTermRename, sess.ID, "Rename Session…"))
		items = append(items, s.reviewItems(sess)...)
	}
	id := strconv.Itoa(tm.id)
	pane := s.terminalPane(tm)
	full := len(s.terminalOnlyPanes()) >= maxTermPanes
	items = append(items, menuSep, flatte.MenuItem{ID: "terminal.splitMenu", Label: "Split", Items: sideItems(actTermSplit, id, full)})
	if pane >= 0 && len(s.panes[pane].tabs) > 1 {
		items = append(items, flatte.MenuItem{ID: "terminal.moveMenu", Label: "Move to New Split", Items: sideItems(actTermMove, id, full)})
	}
	return append(items, menuSep,
		action(actCopy, tm.restoreDir(), "Copy Folder Path"),
		menuSep, action(actTermHide, id, "Hide Terminal"), action(actTermClose, id, "Close Terminal"))
}

// place is the folder the terminal is in: where its shell says, else where
// it started.
func (tm *terminal) place() string {
	if u, err := url.Parse(tm.screen.Dir()); err == nil && u.Scheme == "file" && filepath.IsAbs(u.Path) {
		return u.Path // OSC 7 reports a file URL
	}
	return tm.dir
}

func (s *State) agentMenu(id string) []flatte.MenuItem {
	sess := s.agents.sessions[id]
	if sess == nil {
		return nil
	}
	ended := sess.State == agent.Done
	var items []flatte.MenuItem
	switch tm := s.terminalOf(sess); {
	case tm != nil && s.terminalHidden(tm):
		items = append(items, action(actGoTo, id, "Show Terminal"))
	case tm != nil:
		items = append(items, action(actGoTo, id, "Go to Terminal"), action(actTermHide, strconv.Itoa(tm.id), "Hide Terminal"))
	case !ended && s.canAttach(sess):
		items = append(items, action(actGoTo, id, "Open in Terminal"))
	}
	if ended && resumable(id) {
		items = append(items, action(actResume, id, "Resume"))
	}
	items = append(items, action(actRename, id, "Rename…"))
	items = append(items, s.reviewItems(sess)...)
	if sess.Cwd != "" {
		items = append(items, menuSep)
		items = append(items, s.placeMenu("", sess.Cwd)...)
	}
	for _, p := range sess.Places {
		if _, gone := s.removed[p.Top]; gone {
			continue
		}
		if _, in := within(s.root, p.Top); p.Outside && !in && s.folderOf(p.Top) == nil {
			items = append(items, action(actAddFolder, p.Top, "Add "+filepath.Base(p.Top)+" to Workspace"))
		}
	}
	if ended {
		items = append(items, menuSep, action(actForget, id, "Remove from List"))
	}
	return items
}

// reviewItems offers the changes in each repo sess works in.
func (s *State) reviewItems(sess *agent.Session) []flatte.MenuItem {
	var items []flatte.MenuItem
	for _, p := range sess.Places {
		if sess.Detailed() && p.Files == 0 && !p.Outside {
			continue // nothing of its own there
		}
		if _, gone := s.removed[p.Top]; gone {
			if branch, ok := s.removedBranch(p.Top); ok {
				items = append(items, action(actBranchReview, refsLocal+branch, "Review Branch "+branch))
			}
			continue
		}
		label := "Review Changes"
		if !sess.Detailed() {
			label = "Show Folder's Changes"
		}
		if len(sess.Places) > 1 {
			label += " in " + filepath.Base(p.Top)
		}
		items = append(items, action(actReviewAgent, sess.ID+"\x00"+p.Top, label))
	}
	return items
}

// act runs a context menu action; it reports whether id was one. What it
// acts on may have gone while the menu was open: then nothing happens.
func (s *State) act(id string, fx flatte.Effects[State]) bool {
	act, arg, ok := strings.Cut(id, actSep)
	if !ok {
		return false
	}
	s.notice = ""
	switch act {
	case actBranchCheckout, actBranchNew, actBranchMerge, actBranchRebase, actBranchCompare, actBranchReview, actBranchRename, actBranchDelete,
		actBranchPull, actBranchPush, actBranchUpdate, actBranchOwn, actWorktreeOpen:
		s.branchContextAction(act, arg, fx)
	case actLogCopy, actLogCheckout, actLogBranch, actLogTag, actLogCherryPick, actLogRevert, actLogReset, actLogCompare, actLogFileDiff, actLogFileLocal, actLogHistory:
		s.logAction(act, arg, fx)
	case actCommitToggle, actCommitDiff, actCommitOpen, actCommitDiscard, actCommitPop, actCommitApply, actCommitDrop:
		s.commitAction(act, arg, fx)
	case actSpaceOpen, actSpaceRename, actSpaceRemove:
		s.switcherAction(act, arg, fx)
	case actCloseTab:
		s.requestCloseTab(s.tabIndex(arg), fx)
	case actCloseOthers, actCloseRight:
		s.closeTabs(arg, act == actCloseRight, fx)
	case actKeepTab:
		s.keepTab(arg)
	case actMoveSide:
		s.moveToOtherSide(arg, fx)
	case actMoveTool:
		s.moveToolAction(arg, fx)
	case actOpen:
		s.reveal(arg)
		s.openTab(arg, true, fx)
	case actOpenSide:
		s.openSide(arg, fx)
	case actChanges:
		s.openDiff(arg, "HEAD", false, fx)
	case actCompareWith:
		if first, second, two := strings.Cut(arg, "\n"); two {
			s.comparePair(filePair{first, second}, fx)
			break
		}
		s.pickCompared(s.tabNamed(arg), fx)
	case actTermLink:
		s.openTerminalLink(arg, fx)
	case actHistoryOpen, actHistoryCompare, actHistoryCopy:
		s.historyAction(act, arg, fx)
	case actCompareClipboard:
		s.compareClipboard(s.tabNamed(arg), false, fx)
	case actReview:
		if cl := s.shownChanges(); cl != nil {
			s.openChange(cl, slices.IndexFunc(cl.rows, func(r changeRow) bool { return r.path == arg }), fx)
		}
	case actNeedleComment, actNeedleDismiss:
		s.needleAction(act, arg, fx)
	case actOpenLink:
		s.openCodeLink(arg, fx)
	case actFollowLink:
		s.followLink(arg, fx)
	case actProblemOpen, actProblemFixes, actProblemFix, actProblemCopy:
		s.problemAction(act, arg, fx)
	case actCopy, actCopyRel:
		fx.SetClipboard(arg)
	case actReveal:
		s.revealOnDisk(arg, fx)
	case actRevealTree:
		s.showInFiles(arg, fx)
	case actAddFolder:
		s.setTool(toolFiles, true)
		s.addFolder(arg, "", fx)
	case actRemoveFolder:
		s.removeFolder(arg, fx)
	case actRefresh:
		s.refreshFolder(arg, fx)
	case actLocalHistory:
		s.localHistoryOfPath(arg, fx)
	case actFindInFolder:
		s.openFindFor(false, "", arg, fx)
	case actFolderChanges:
		s.openChanges(arg, "", fx)
	case actAgentHere:
		s.newAgentSession(false, arg, fx)
	case actTerminalHere:
		s.terminalHere(arg, fx)
	case actNewTerminalHere:
		if p, err := strconv.Atoi(arg); err == nil {
			s.newTerminalHereAt(p, fx)
		}
	case actFold:
		s.selectTreeID(arg)
		s.focus.Select(int(PaneTree))
		if s.dirs[arg] {
			s.toggle(arg, fx)
		}
	case actNewFile:
		s.beginTreeEdit(treeCreateFile, arg)
	case actNewDir:
		s.beginTreeEdit(treeCreateDir, arg)
	case actRenamePath:
		s.beginTreeRename(arg)
	case actMovePath:
		s.openMover(arg, fx)
	case actCutPath:
		s.treeCut = arg
	case actPastePath:
		if s.fileOpBusy() {
			return true
		}
		cut := s.treeCut
		s.treeCut = ""
		s.moveInto(cut, arg, fx)
	case actDuplicatePath:
		s.startTreeDuplicate(arg, fx)
	case actTrashPath:
		s.confirmTreeTrash(arg, fx)
	case actTermClose:
		for i, tm := range s.terms.list {
			if strconv.Itoa(tm.id) == arg {
				s.requestCloseTerminal(i, fx)
				break
			}
		}
	case actTermHide:
		for _, tm := range s.terms.list {
			if strconv.Itoa(tm.id) == arg {
				s.hideTab(tm)
				break
			}
		}
	case actTermSplit, actTermMove:
		zone, id, ok := sideArg(arg)
		for _, tm := range s.terms.list {
			if !ok || strconv.Itoa(tm.id) != id {
				continue
			}
			if act == actTermSplit {
				s.splitTerminal(tm, zone, fx)
			} else {
				s.moveTerminalToNewPane(tm, zone)
			}
			break
		}
	case actSplitTab:
		if zone, path, ok := sideArg(arg); ok && s.tabIndex(path) >= 0 {
			s.open(path, fx)
			s.splitEditor(zone)
		}
	case actReviewAgent:
		s.agentChangesClick(agentChangesPrefix+arg, fx)
	case actSendAgent:
		s.sendAction(arg, fx)
	case actGoTo, actResume, actForget, actRename, actTermRename:
		sess := s.agents.sessions[arg]
		if sess == nil {
			break
		}
		switch act {
		case actGoTo:
			s.showSession(sess, fx)
		case actResume:
			s.resumeSession(sess, fx)
		case actForget:
			s.forgetSession(sess, fx)
		default:
			s.renameSession(sess)
		}
	}
	return true
}

// closeTabs closes the active pane's tabs other than path's (right: only
// those after it). Files with unsaved changes stay open: one alert per
// file would be worse than saying so.
func (s *State) closeTabs(path string, right bool, fx flatte.Effects[State]) {
	at := s.tabIndex(path)
	if at < 0 {
		return
	}
	if cur := s.tabIndex(s.currentFile().path); cur != at && (!right || cur > at) {
		s.open(path, fx) // the shown one goes: show the one that stays
	}
	kept := 0
	for i, t := range slices.Clone(s.activeTabs()) {
		if i == at || right && i < at {
			continue
		}
		if t.terminal != nil {
			continue
		}
		if f, ok := s.files[t.path]; ok && f.ready() && f.doc.Dirty() {
			kept++
			continue
		}
		s.closeTab(t.path, fx)
	}
	if kept > 0 {
		s.notice = strconv.Itoa(kept) + " tab" + plural(kept) + " with unsaved changes " + pluralWord(kept, "was", "were") + " left open"
	}
}

// openSide shows path in a new pane right of the active one.
func (s *State) openSide(path string, fx flatte.Effects[State]) {
	if s.currentFile().path == "" && len(s.activeTabs()) == 0 {
		s.openTab(path, true, fx)
		return
	}
	if s.filePaneCount() >= maxPanes || len(s.panes) >= maxPanes+maxTermPanes {
		return
	}
	s.addPane(s.pane, paneState{tabs: []paneTab{{path: path}}, shown: 0}, false, false)
	s.open(path, fx)
}

// terminalHere starts a shell in path, or in the folder it is in.
func (s *State) terminalHere(path string, fx flatte.Effects[State]) {
	fi, err := os.Stat(path)
	if err == nil && !fi.IsDir() {
		path = filepath.Dir(path)
	} else if err != nil {
		s.notice = s.tildePath(path) + " is gone"
		return
	}
	s.terms.open = true
	s.newTerminalIn(path, fx)
	s.focus.Select(int(PaneTerminal))
}

// openURL opens u, an http or https address, in the default browser.
func (s *State) openURL(u string, fx flatte.Effects[State]) {
	open := s.deps.openURL
	if open == nil {
		s.notice = "Cannot open links here: " + u
		return
	}
	flatte.Go(fx, "url.open",
		func(ctx context.Context) (struct{}, error) { return struct{}{}, open(ctx, u) },
		func(s *State, _ struct{}, err error) {
			if err != nil {
				s.notice = "Could not open " + u
			}
		})
}

func (s *State) revealOnDisk(path string, fx flatte.Effects[State]) {
	show := s.deps.revealPath
	if show == nil {
		return
	}
	flatte.Go(fx, "path.reveal",
		func(ctx context.Context) (struct{}, error) { return struct{}{}, show(ctx, path) },
		func(s *State, _ struct{}, err error) {
			if err != nil {
				s.notice = "Could not show " + s.tildePath(path) + " in Finder"
			}
		})
}
