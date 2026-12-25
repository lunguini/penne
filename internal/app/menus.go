package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
)

const otherMenuTitle = "Other"

const (
	menuFilePrefix     = "file"
	menuEditPrefix     = "edit"
	menuNavigatePrefix = "navigate"
	menuRefactorPrefix = "refactor"
	menuViewPrefix     = "view"
	menuReviewPrefix   = "review"
	menuGitPrefix      = "git"
	menuAgentsPrefix   = "agents"
	menuTermPrefix     = "term"
	menuWindowPrefix   = "window"
	menuHelpPrefix     = "help"
)

type commandMenu struct {
	prefix, title string
	// icon marks the menu's commands where they show as rows (the
	// launcher), so a row says what kind of command it is at a glance.
	icon layout.IconName
}

// menuCatalog owns menu prefixes, titles and order for both the menu bar
// and the shortcut tree.
var menuCatalog = [...]commandMenu{
	{menuFilePrefix, "File", layout.IconFile},
	{menuEditPrefix, "Edit", layout.IconText},
	{menuNavigatePrefix, "Navigate", layout.IconArrowRight},
	{menuRefactorPrefix, "Refactor", layout.IconHammer},
	{menuViewPrefix, "View", layout.IconSidebarLeft},
	{menuReviewPrefix, "Review", layout.IconEqualizer},
	{menuGitPrefix, "Git", layout.IconBranch},
	{menuAgentsPrefix, "Agents", layout.IconSparkle},
	{menuTermPrefix, "Terminal", layout.IconTerminal},
	{menuWindowPrefix, "Window", layout.IconSidebarRight}, // joins the system's own
	{menuHelpPrefix, "Help", layout.IconInfo},
}

// movedCommands are the commands in another menu than their ID's prefix
// names, by that menu's prefix: IDs are what saved keymaps bind, so they stay.
var movedCommands = map[string][]string{
	menuNavigatePrefix: {
		mGoToFile, mGoToSymbol, mFileSymbols, mGoToLine, mRecentFiles, mRecentLocations, mGoBack, mGoForward, mLastEdit,
		mGoToDefinition, mGoToDeclaration, mGoToTypeDefinition, mGoToImplementation, mGoToTest, mFindUsages, mNextUse, mPrevUse, mCallHierarchy, mTypeHierarchy, mNextProblem, mPrevProblem,
		mBookmarkToggle, mBookmarkMnemonic, mShowBookmarks, mGoToBookmark0, mGoToBookmark1, mGoToBookmark2, mGoToBookmark3,
		mGoToBookmark4, mGoToBookmark5, mGoToBookmark6, mGoToBookmark7, mGoToBookmark8, mGoToBookmark9,
	},
	menuRefactorPrefix: {mRename},
	menuAgentsPrefix:   {mReviewSession},
	menuGitPrefix:      {mBranches, mAnnotate},
	menuViewPrefix: {
		mSelectOpened, mExpandFolder, mCollapseAll, mFold, mUnfold, mFoldAll, mUnfoldAll, mFoldTree, mUnfoldTree,
		mFoldLevel1, mFoldLevel2, mFoldLevel3, mFoldLevel4,
	},
}

// menuPrefix is the menu command id is in.
func menuPrefix(id string) string {
	for prefix, ids := range movedCommands {
		if slices.Contains(ids, id) {
			return prefix
		}
	}
	prefix, _, _ := strings.Cut(id, ".")
	return prefix
}

// menuIcon is the icon of the menu command id is in; a chevron for
// commands outside the catalog.
func menuIcon(id string) layout.IconName {
	prefix := menuPrefix(id)
	for _, menu := range menuCatalog {
		if menu.prefix == prefix {
			return menu.icon
		}
	}
	return layout.IconChevronRight
}

func menuTitle(prefix string) string {
	for _, menu := range menuCatalog {
		if menu.prefix == prefix {
			return menu.title
		}
	}
	return otherMenuTitle
}

// softWrapItem is Soft Wrap, ticked while on, in the View menu and the
// editor's context menu.
func (s *State) softWrapItem() flatte.MenuItem {
	item := s.commandItem(mSoftWrap)
	item.Checked = s.settings.cfg.Editor.SoftWrap
	return item
}

// Menus is the menu bar (a window's native one). Items carry ⌘ chords only:
// a terminal never sends ⌘, so no shortcut there is taken from a shell or
// a text field.
func Menus(s *State) []flatte.Menu {
	f := s.currentFile()
	editing := f.ready()
	item := s.commandItem
	sep := flatte.MenuItem{Separator: true}
	save := item(mSave)
	save.Disabled = !editing || !f.doc.Dirty()
	saveAll := item(mSaveAll)
	saveAll.Disabled = len(s.dirtyFiles()) == 0
	edit := func(id string) flatte.MenuItem {
		it := item(id)
		it.Disabled = !s.canEditMenu(id)
		return it
	}
	result := func(id string) flatte.MenuItem {
		it := item(id)
		it.Disabled = !s.canStepResults()
		return it
	}
	files := item(mToggleFiles)
	files.Label = s.filesTitle()
	files.Checked = s.toolOn(toolFiles)
	agents := item(mToggleAgents)
	agents.Checked = s.toolOn(toolAgents)
	outline := item(mToggleOutline)
	outline.Checked = s.toolOn(toolOutline)
	problems := item(mToggleProblems)
	problems.Checked = s.toolOn(toolProblems)
	termItem := item(mToggleTerm)
	termItem.Checked = s.terms.open
	language := item(mLanguage)
	language.Disabled = !f.ready()
	indentation := item(mIndentation)
	indentation.Disabled = !f.ready()
	fileSymbols := item(mFileSymbols)
	fileSymbols.Disabled = !f.ready()
	softWrap := s.softWrapItem()
	mdPreview := s.markdownItem()
	closeTab := item(mCloseTab)
	closeTab.Disabled = s.tabIndex(s.currentPath()) < 0 && !s.onNewTab()
	if s.focused() == PaneTerminal {
		closeTab.Disabled = len(s.terms.list) == 0
	}
	nextTab := item(mNextTab)
	nextTab.Disabled = len(s.activeTabs()) < 2
	prevTab := item(mPrevTab)
	prevTab.Disabled = len(s.activeTabs()) < 2
	splits := s.splitItems(s.focused() == PaneTerminal)
	changes := item(mShowChanges)
	if s.shownDiff() != nil {
		changes.Label = "Show File"
	}
	nextChange := item(mNextChange)
	prevChange := item(mPrevChange)
	noChanges := s.shownDiff() == nil && s.shownChanges() == nil && s.shownMerge() == nil && !f.ready()
	nextChange.Disabled, prevChange.Disabled = noChanges, noChanges
	nextFile, prevFile := item(mNextChangedFile), item(mPrevChangedFile)
	nextFile.Disabled = s.shownDiff() == nil
	prevFile.Disabled = nextFile.Disabled
	peekChange, revertChange := item(mPeekChange), item(mRevertChange)
	peekChange.Disabled, revertChange.Disabled = !f.ready(), !f.ready()
	nextUnreviewed, acceptNext := item(mNextUnreviewed), item(mAcceptNext)
	nextUnreviewed.Disabled, acceptNext.Disabled = !s.canWalkReview(), !s.canWalkReview()
	notProblem := item(mNotProblem)
	_, _, about := s.needleHere()
	notProblem.Disabled = !about
	askOpinion := item(mAskOpinion)
	askOpinion.Disabled = s.reviewSession() == ""
	comment, nextComment, prevComment, sendComments := item(mComment), item(mNextComment), item(mPrevComment), item(mSendComments)
	all, _ := s.commentCount(s.reviewSession())
	comment.Disabled, nextComment.Disabled, prevComment.Disabled, sendComments.Disabled = !s.canWalkReview(), all == 0, all == 0, !s.hasToSend(s.reviewSession())
	semanticDiff := item(mSemanticDiff)
	semanticDiff.Label = "Text Diff"
	if s.diffText {
		semanticDiff.Label = "Semantic Diff"
	}
	semanticDiff.Disabled = s.shownDiff() == nil
	connect := item(mConnectClaude)
	connect.Disabled = s.agents.url == ""
	agentItems := []flatte.MenuItem{connect}
	switch {
	case s.agents.outdated:
		agentItems[0].Label = "Update Claude Code Connection…"
		agentItems = append(agentItems, item(mDisconnect))
	case s.agents.installed:
		agentItems[0].Label = "Disconnect Claude Code"
	}
	for _, k := range []agent.Kind{agent.Codex, agent.Gemini} {
		agentItems = append(agentItems, s.agentMenuItem(k, item(agentMenuIDs[k])))
	}
	rename := item(mRenameAgent)
	review := item(mReviewSession)
	reviewed, _, _ := s.sessionToReview()
	review.Disabled = reviewed == nil
	waiting := item(mNextWaiting)
	waiting.Disabled = len(s.waitingOnUser()) == 0
	rename.Disabled = s.currentSession() == nil
	noTerm := len(s.terms.list) == 0
	closeTerm := item(mCloseTerminal)
	closeTerm.Disabled = noTerm
	hideTerm := item(mHideTerm)
	hideTerm.Disabled = noTerm || s.terminalHidden(s.terms.current())
	showHidden := item(mShowHiddenTerms)
	if n := s.hiddenTerminals(); n > 0 {
		showHidden.Label = "Show Hidden Terminals (" + strconv.Itoa(n) + ")"
	} else {
		showHidden.Disabled = true
	}
	clear := item(mClearTerm)
	clear.Disabled = noTerm
	next := item(mNextTerm)
	next.Disabled = len(s.terms.list) < 2
	prev := item(mPrevTerm)
	prev.Disabled = len(s.terms.list) < 2
	// Settings… is the app's settings command: a Mac shows it in the
	// application menu (with About), a terminal in File.
	settings := item(mSettings)
	settings.Role = flatte.MenuRoleSettings
	reviewBranch, reviewPull := item(mReviewBranch), item(mReviewPull)
	reviewBranch.Disabled = s.branches.info.Top == ""
	reviewPull.Disabled = len(s.branches.info.Remotes) == 0
	saveWorkspaceAs, renameWorkspace := item(mSaveWorkspaceAs), item(mRenameWorkspace)
	saveWorkspaceAs.Disabled, renameWorkspace.Disabled = s.noFolder, s.noFolder
	removeFolder := item(mRemoveFolder)
	if f := s.cursorFolder(); f != nil {
		removeFolder.Label = "Remove " + f.name + " from Workspace"
	} else {
		removeFolder.Disabled = true
	}
	bookmarkToggle := edit(mBookmarkToggle)
	if chord := s.chord(mBookmarkToggle); chord != "" {
		bookmarkToggle.Label += "  " + chord
	}
	items := map[string][]flatte.MenuItem{
		menuFilePrefix: {
			item(mNewFile), s.moveFileItem(), s.showMoveItem(), sep, item(mOpen), item(mOpenFolder), item(mOpenAsProject),
			sep, item(mNewWorkspace), item(mOpenWorkspace), item(mSwitchWorkspace), saveWorkspaceAs, renameWorkspace,
			item(mAddFolder), removeFolder,
			sep, save, saveAll,
			sep, settings, item(mKeyboardShortcuts), item(mInstallExtension),
			sep, closeTab, s.reopenItem(),
		},
		menuEditPrefix: {
			edit(mUndo), edit(mRedo), sep,
			edit(mCut), edit(mCopy), edit(mPaste), edit(mSelectAll),
			sep, edit(mLineComment), edit(mBlockComment), edit(mReformat), edit(mOptimizeImports), sep,
			edit(mDuplicate), edit(mDeleteLine), edit(mJoinLines), edit(mStartLine), edit(mStartLineBefore), edit(mMoveLineUp), edit(mMoveLineDown),
			edit(mMoveStatementUp), edit(mMoveStatementDown),
			sep,
			edit(mFind), edit(mReplace), edit(mFindNext), edit(mFindPrev),
			item(mFindInFiles), item(mReplaceInFiles), item(mFindFiles), result(mNextResult), result(mPrevResult),
			sep,
			edit(mNextMatch), edit(mSelectAllOccurrences), edit(mExtendSelection), edit(mShrinkSelection),
			sep,
			edit(mSuggest), edit(mQuickFix), edit(mGenerate), edit(mParameterInfo), edit(mQuickDoc),
		},
		menuNavigatePrefix: slices.Concat([]flatte.MenuItem{
			item(mGoToFile), item(mGoToSymbol), fileSymbols, item(mGoToLine),
			sep, item(mRecentFiles), item(mRecentLocations), edit(mGoBack), edit(mGoForward), item(mLastEdit),
			sep, edit(mGoToDefinition)}, s.declarationItem(f.openFile), []flatte.MenuItem{edit(mGoToTypeDefinition), edit(mGoToImplementation), edit(mGoToTest), edit(mFindUsages), edit(mNextUse), edit(mPrevUse), edit(mCallHierarchy), edit(mTypeHierarchy),
			sep, edit(mNextProblem), edit(mPrevProblem),
			sep, {Label: "Bookmarks", Items: append([]flatte.MenuItem{bookmarkToggle}, s.bookmarkMenuItems()...)},
		}),
		menuRefactorPrefix: s.refactorItems(),
		menuViewPrefix:     append([]flatte.MenuItem{files, agents, outline, problems, item(mRunLinters), termItem, item(mResetToolLayout), sep, item(mSelectOpened), item(mExpandFolder), item(mCollapseAll), sep, item(mZoomIn), item(mZoomOut), item(mZoomReset), sep, edit(mFold), edit(mUnfold), edit(mFoldAll), edit(mUnfoldAll), sep, language, indentation, softWrap, mdPreview, sep, nextTab, prevTab, sep}, append(splits, sep, item(mShowWelcome))...),
		menuReviewPrefix:   {item(mChangedFiles), reviewBranch, reviewPull, changes, item(mCompareWith), item(mCompareClipboard), sep, semanticDiff, sep, nextChange, prevChange, nextFile, prevFile, peekChange, revertChange, s.stageLinesItem(), sep, nextUnreviewed, acceptNext, notProblem, askOpinion, sep, comment, nextComment, prevComment, sendComments},
		menuGitPrefix:      s.gitItems(),
		menuAgentsPrefix:   append([]flatte.MenuItem{item(mNewAgent), item(mNewAgentWith), waiting, review, rename, item(mSendToAgent), sep}, agentItems...),
		menuTermPrefix: append([]flatte.MenuItem{
			item(mNewTerm),
			closeTerm, sep, hideTerm, showHidden, sep, clear, sep, next, prev, sep,
		}, s.commandItems()...),
		menuHelpPrefix: {item(mReportIssue), sep, s.serverLogItem(), s.serverAnswerItem()},
	}
	if s.shell != nil { // a window tab needs windows
		items[menuFilePrefix] = slices.Insert(items[menuFilePrefix], 0, item(mNewTab), sep)
		items[menuWindowPrefix] = s.workTabItems()
	}
	menus := make([]flatte.Menu, 0, len(menuCatalog))
	for _, menu := range menuCatalog {
		menus = append(menus, flatte.Menu{Title: menu.title, Items: items[menu.prefix]})
	}
	menus = s.menusHere(menus)
	for i := range menus {
		s.freeChords(menus[i].Items)
		if s.activeOverlay() != overlayNone { // what it keeps back shows so
			for j := range menus[i].Items {
				s.dimBehindOverlay(&menus[i].Items[j])
			}
		}
	}
	return menus
}

// freeChords takes the chords off the items that are off, and those under
// them, when the chord means something else here (leavesKey) or the command
// says why it can do nothing: a menu bar swallows an item's chord even then.
// An item that is off and has nothing to say keeps showing its chord.
func (s *State) freeChords(items []flatte.MenuItem) {
	for i := range items {
		it := &items[i]
		s.freeChords(it.Items)
		leaves := func(k flatte.KeyEvent) bool { return s.leavesKey(it.ID, k) }
		if slices.ContainsFunc(it.Keys, func(k flatte.KeyEvent) bool { return s.otherPanes(it.ID, k) }) {
			it.Keys = nil
			continue
		}
		if it.Disabled && (slices.ContainsFunc(it.Keys, leaves) || s.whyNot(it.ID) != "" || slices.Contains(saysWhenOff, it.ID)) {
			it.Keys = nil
		}
	}
}

// otherPanes reports a chord of command id that belongs, with the keyboard
// where it is, to another command: the editor's and the Files tree's share
// some (⌘D, ⌘⌫), and a menu bar has one of each.
func (s *State) otherPanes(id string, k flatte.KeyEvent) bool {
	mine, theirs := inFiles, inEditor
	if s.focused() == PaneTree {
		mine, theirs = inEditor, inFiles
	}
	return commandOf(id).scope == mine && s.lookup(k, theirs) != ""
}

// saysWhenOff are the commands that say, wherever the keyboard is, that they
// have nothing to go to. Those whyNot speaks for are not here.
var saysWhenOff = []string{mNextWaiting, mReviewSession, mNextComment, mPrevComment, mShowBookmarks, mFileSymbols,
	mNextChange, mPrevChange, mRevertChange}

// dimBehindOverlay disables it, or the items under it, while the open
// overlay keeps its command back; Close Tab closes the overlay.
func (s *State) dimBehindOverlay(it *flatte.MenuItem) {
	for i := range it.Items {
		s.dimBehindOverlay(&it.Items[i])
	}
	switch {
	case it.ID == mCloseTab:
		it.Disabled = false
	case it.ID != "" && !s.commandNow(it.ID):
		it.Disabled = true
	}
}

// splitItems are the ways to split the terminal or the editor.
func (s *State) splitItems(term bool) []flatte.MenuItem {
	return s.splitItemsAt(s.currentPath(), term)
}

func (s *State) splitItemsAt(path string, term bool) []flatte.MenuItem {
	what, off := "Editor", path == "" || s.filePaneCount() >= maxPanes
	if term {
		what, off = "Terminal", len(s.terminalOnlyPanes()) >= maxTermPanes
	}
	var items []flatte.MenuItem
	for _, way := range []struct{ id, dir string }{{mSplit, "Right"}, {mSplitDown, "Down"}, {mSplitLeft, "Left"}, {mSplitUp, "Up"}} {
		it := s.commandItem(way.id)
		it.Label, it.Disabled = "Split "+what+" "+way.dir, off
		items = append(items, it)
	}
	return items
}

var fieldMenuCommands = map[string]string{
	mUndo: flatui.EditUndo, mRedo: flatui.EditRedo, mCut: flatui.EditCut,
	mCopy: flatui.EditCopy, mPaste: flatui.EditPaste, mSelectAll: flatui.EditSelectAll,
}

// canEditMenu reports whether the command has a target that can use it.
func (s *State) canEditMenu(id string) bool {
	switch id { // whatever has the focus
	case mGoBack:
		return s.activeOverlay() == overlayNone && s.canGoBack()
	case mGoForward:
		return s.activeOverlay() == overlayNone && len(s.navigationForward) > 0
	}
	if _, a := s.typingArea(); a != nil {
		switch id {
		case mUndo:
			return a.CanUndo()
		case mRedo:
			return a.CanRedo()
		case mCut, mCopy:
			return a.SelectedText() != ""
		case mPaste, mSelectAll:
			return true
		}
		return false
	}
	if _, f := s.textInput(); f != nil && fieldMenuCommands[id] != "" {
		switch id {
		case mUndo:
			return f.CanUndo()
		case mRedo:
			return f.CanRedo()
		case mCut, mCopy:
			return f.SelectedText() != ""
		case mSelectAll:
			return f.Value != ""
		case mPaste:
			return true
		}
	}
	if s.activeOverlay() != overlayNone {
		return false
	}
	if s.focused() == PaneTerminal {
		tm := s.terms.current()
		return tm != nil && (id == mCopy && !tm.sel.Empty() || id == mPaste && !tm.exited || id == mFind || id == mFindNext || id == mFindPrev)
	}
	if id == mUndo && s.focused() == PaneEditor && s.reviewSession() != "" {
		return s.lastMarked(s.reviewSession()) >= 0
	}
	if mv := s.shownMerge(); mv != nil && s.focused() == PaneEditor && (id == mUndo || id == mRedo) {
		return mv.canStepBack(id == mRedo)
	}
	if s.focused() == PaneTree && (id == mUndo || id == mRedo) {
		return s.lastMove(id == mRedo) != nil
	}
	if s.focused() == PaneTree && (id == mCut || id == mPaste) {
		return s.canCutTree(id == mPaste)
	}
	if s.focused() != PaneEditor || !s.currentFile().ready() {
		return false
	}
	switch id {
	case mUndo:
		return s.currentFile().doc.CanUndo()
	case mRedo:
		return s.currentFile().doc.CanRedo()
	case mLineComment:
		f := s.currentFile()
		lang := f.lineLang(f.doc.Cursor().Line)
		_, line := s.lineComment(lang)
		_, _, block := s.blockComment(lang)
		return line || block
	case mBlockComment:
		_, _, ok := s.blockComment(s.currentFile().langAt(s.currentFile().doc.Cursor()))
		return ok
	case mBookmarkToggle, mBookmarkMnemonic, mSurround:
		return true
	case mStartLine, mStartLineBefore:
		_, field := s.textInput()
		return field == nil
	case mGoToDefinition, mGoToDeclaration, mFindUsages, mGoToTest, mGenerate:
		return true
	}
	return !slices.Contains(serverCommands, id) || s.hasServer()
}

func (s *State) editMenu(id string, fx flatte.Effects[State]) {
	if !s.canEditMenu(id) {
		s.notice = s.whyNot(id)
		return
	}
	if target, a := s.typingArea(); a != nil {
		s.areaEvent(target, a, flatte.MenuEvent{ID: fieldMenuCommands[id], Target: target}, fx)
		return
	}
	if target, f := s.textInput(); f != nil && fieldMenuCommands[id] != "" {
		s.inputEvent(flatte.MenuEvent{ID: fieldMenuCommands[id], Target: target}, fx)
		return
	}
	if id == mCopy && s.focused() == PaneTerminal {
		tm := s.terms.current()
		fx.SetClipboard(tm.screen.SpanText(tm.sel))
		return
	}
	if s.focused() == PaneTree && (id == mUndo || id == mRedo) {
		if !s.fileOpBusy() {
			s.askStep(s.lastMove(id == mRedo), id == mRedo, nil, fx)
		}
		return
	}
	if s.focused() == PaneTree && id == mCut {
		s.cutTree(s.filesTree().CursorID())
		return
	}
	if s.focused() == PaneTree && id == mPaste {
		s.pasteTree(s.filesTree().CursorID(), fx)
		return
	}
	if id == mUndo && s.reviewSession() != "" {
		s.undoReviewed(fx)
		return
	}
	if mv := s.shownMerge(); mv != nil && (id == mUndo || id == mRedo) {
		s.stepBack(mv, id == mRedo)
		return
	}
	switch id {
	case mUndo, mRedo:
		s.editHistory(id == mRedo, fx)
	case mCut:
		s.cut(fx)
	case mCopy:
		s.copy(fx)
	case mPaste:
		s.requestPaste(fx)
	case mSelectAll:
		s.currentFile().doc.SelectAll()
		s.ensureVisible()
	case mLineComment:
		s.toggleLineComment(fx)
	case mBlockComment:
		s.toggleBlockComment(fx)
	case mBookmarkToggle:
		s.toggleBookmark()
	case mBookmarkMnemonic:
		s.openBookmarkPicker()
	case mSurround:
		s.openSurroundWith(fx)
	case mDuplicate:
		s.duplicateLine(fx)
	case mDeleteLine:
		s.deleteLine(fx)
	case mJoinLines:
		s.joinLines(fx)
	case mStartLine, mStartLineBefore:
		s.startLine(id == mStartLineBefore, fx)
	case mMoveLineUp:
		s.moveLine(true, fx)
	case mMoveLineDown:
		s.moveLine(false, fx)
	case mSelectAllOccurrences:
		s.selectAllOccurrences(fx)
	case mExtendSelection:
		s.stepSelection(false, fx)
	case mShrinkSelection:
		s.stepSelection(true, fx)
	case mMoveStatementUp:
		s.moveStatement(true, fx)
	case mMoveStatementDown:
		s.moveStatement(false, fx)
	case mFind, mReplace:
		s.openFind(id == mReplace, fx)
	case mFindNext:
		s.stepMatch(1)
	case mFindPrev:
		s.stepMatch(-1)
	case mGoToDefinition:
		s.goToDefinition(fx)
	case mGoToImplementation:
		s.goToImplementation(fx)
	case mGoToTypeDefinition:
		s.goToTypeDefinition(fx)
	case mGoToDeclaration:
		s.goToDeclaration(fx)
	case mGoToTest:
		s.goToTest(fx)
	case mGenerate:
		s.askActions(generateAsk, fx)
	case mReformat:
		s.reformat(fx)
	case mOptimizeImports:
		s.optimizeImports(fx)
	case mFindUsages:
		s.findUsages(fx)
	case mNextMatch:
		s.currentFile().doc.SelectNextMatch()
		s.ensureVisible()
	case mSuggest:
		s.askCompletion(true, 0, fx)
	case mParameterInfo:
		s.askDocInfo(docSignature, fx)
	case mQuickDoc:
		s.askDocInfo(docDocumentation, fx)
	case mRename:
		s.openRename(fx)
	case mQuickFix:
		s.askQuickFixes(fx)
	case mNextProblem:
		s.stepProblem(1)
	case mPrevProblem:
		s.stepProblem(-1)
	case mRefactorThis, mExtractFunction, mExtractVariable, mInline, mMoveRefactor, mChangeSignature:
		s.refactor(id, fx)
	case mCallHierarchy:
		s.showHierarchy(hierarchyCalls, fx)
	case mTypeHierarchy:
		s.showHierarchy(hierarchyTypes, fx)
	case mFold:
		s.withFolds((*State).fold, fx)
	case mUnfold:
		s.unfold()
	case mFoldAll:
		s.withFolds((*State).foldAll, fx)
	case mUnfoldAll:
		s.unfoldAll()
	case mFoldTree:
		s.withFolds((*State).foldTree, fx)
	case mUnfoldTree:
		s.unfoldTree()
	case mFoldLevel1:
		s.withFolds(func(s *State) { s.foldToLevel(1) }, fx)
	case mFoldLevel2:
		s.withFolds(func(s *State) { s.foldToLevel(2) }, fx)
	case mFoldLevel3:
		s.withFolds(func(s *State) { s.foldToLevel(3) }, fx)
	case mFoldLevel4:
		s.withFolds(func(s *State) { s.foldToLevel(4) }, fx)
	}
}

// menu runs a menu choice (from the bar, a toolbar button, or a shortcut),
// unless an overlay is open that keeps it back (commandNow).
func (s *State) menu(id string, fx flatte.Effects[State]) {
	if !s.commandHere(id) {
		return
	}
	if !s.commandNow(id) {
		if id == mCloseTab { // what Close Tab closes is on top
			s.closeOverlay()
		}
		return
	}
	if o := s.shownOverlay(); o != nil && o.pass != nil && id != mQuit {
		if o.pass(s, id, fx) {
			return
		}
		s.closeOverlay()
	}
	s.notice = ""
	s.rememberQuickCommand(id)
	s.navigationWatch.jump = true // a command may go far in the file: followNavigation decides
	if s.terminalFindMenu(id, fx) {
		return
	}
	switch id {
	case mGoToFile:
		if s.activeOverlay() == overlayQuick {
			s.moveQuick(1)
		} else {
			s.openQuick()
		}
	case mServerLog:
		s.openLogHere(fx)
	case mServerAnswer:
		s.answerServer(fx)
	case mReportIssue:
		s.reportIssue(fx)
	case mOpenAsProject:
		s.openAsProject(fx)
	case mCommandPalette:
		s.openQuickMode(quickCommands)
	case mSave:
		s.save(fx)
	case mFindInFiles:
		s.openFindWindow(false, fx)
	case mFindFiles:
		s.openFindWindow(true, fx)
	case mNextResult:
		s.stepResult(1, fx)
	case mPrevResult:
		s.stepResult(-1, fx)
	case mReplaceInFiles:
		s.openReplaceInFiles(fx)
	case mGoToDefinition:
		s.goToDefinition(fx)
	case mFindUsages:
		s.findUsages(fx)
	case mGoBack:
		s.navigateBack(fx)
	case mGoForward:
		s.navigateForward(fx)
	case mLastEdit:
		s.goToLastEdit(fx)
	case mShowBookmarks:
		s.showBookmarks(fx)
	case mGoToBookmark0:
		s.goToBookmark('0', fx)
	case mGoToBookmark1:
		s.goToBookmark('1', fx)
	case mGoToBookmark2:
		s.goToBookmark('2', fx)
	case mGoToBookmark3:
		s.goToBookmark('3', fx)
	case mGoToBookmark4:
		s.goToBookmark('4', fx)
	case mGoToBookmark5:
		s.goToBookmark('5', fx)
	case mGoToBookmark6:
		s.goToBookmark('6', fx)
	case mGoToBookmark7:
		s.goToBookmark('7', fx)
	case mGoToBookmark8:
		s.goToBookmark('8', fx)
	case mGoToBookmark9:
		s.goToBookmark('9', fx)
	case mFind:
		if s.settingsShown() { // the settings' search
			s.focusSettingsSearch(fx)
			return
		}
		s.editMenu(id, fx)
	case mUndo, mRedo, mCut, mCopy, mPaste, mSelectAll, mLineComment, mBlockComment, mReplace, mFindNext, mFindPrev, mNextMatch, mSuggest, mQuickFix, mNextProblem, mPrevProblem, mFold, mUnfold, mFoldAll, mUnfoldAll,
		mFoldTree, mUnfoldTree, mFoldLevel1, mFoldLevel2, mFoldLevel3, mFoldLevel4,
		mDuplicate, mDeleteLine, mJoinLines, mStartLine, mStartLineBefore, mMoveLineUp, mMoveLineDown, mSelectAllOccurrences, mExtendSelection, mShrinkSelection, mMoveStatementUp, mMoveStatementDown,
		mGoToImplementation, mGoToTypeDefinition, mGoToDeclaration, mGoToTest, mGenerate, mReformat, mOptimizeImports, mParameterInfo, mQuickDoc, mRename,
		mBookmarkToggle, mBookmarkMnemonic, mSurround,
		mRefactorThis, mExtractFunction, mExtractVariable, mInline, mMoveRefactor, mChangeSignature, mCallHierarchy, mTypeHierarchy:
		s.editMenu(id, fx)
	case mGoToSymbol:
		s.openGoToSymbol(fx)
	case mFileSymbols:
		s.openFileSymbols(fx)
	case mGoToLine:
		s.openQuickMode(quickLine)
	case mRecentFiles:
		s.openQuick() // the launcher before a query: open tabs, then recent files, the one before this one picked
	case mRecentLocations:
		s.showRecentLocations()
	case mLanguage:
		s.openLanguage()
	case mIndentation:
		s.openIndent()
	case mSoftWrap:
		s.flipSetting(keySoftWrap)
		s.saveSettings(fx)
	case mMarkdownPreview:
		s.toggleMarkdown()
	case mZoomIn, mZoomOut, mZoomReset:
		s.zoom(id, fx)
	case mOpen:
		s.openDialog(false, fx)
	case mOpenFolder:
		s.openDialog(true, fx)
	case mAddFolder:
		s.addFolderDialog(fx)
	case mNewWorkspace:
		s.newWorkspaceDialog(fx)
	case mOpenWorkspace:
		s.openWorkspaceDialog(fx)
	case mSwitchWorkspace:
		s.openSwitcher(fx)
	case mSaveWorkspaceAs:
		if !s.noFolder {
			s.saveWorkspaceAsDialog(fx)
		}
	case mRenameWorkspace:
		if !s.noFolder {
			s.askWorkspaceName(askWorkspaceName, "", nil)
		}
	case mRemoveFolder:
		s.removeWorkspaceFolder(fx)
	case mInstallExtension:
		s.installExtensionDialog(fx)
	case mCloseTab: // ⌘W: the active pane's shown tab, whatever has focus
		if s.onNewTab() { // an empty window tab: the tab itself
			s.requestLeave("closing", fx)
		} else if tm := s.activePane().terminal(); tm != nil {
			s.requestCloseTerminal(slices.Index(s.terms.list, tm), fx)
		} else if s.focused() == PaneTerminal {
			s.requestCloseTerminal(s.terms.cur, fx)
		} else {
			s.requestCloseTab(s.tabIndex(s.currentPath()), fx)
		}
	case mReopenTab:
		s.reopenTab(fx)
	case mFinishWaiting:
		s.finishWaiting(fx)
	case mSettings:
		s.openSettings(fx)
	case mKeyboardShortcuts:
		s.openSettings(fx)
		s.showGroup("keyboard", fx)
	case mNewAgent, mNewAgentWith:
		s.newAgentSession(id == mNewAgentWith, "", fx)
	case mNextWaiting:
		s.nextWaiting(1, fx)
	case mSendToAgent:
		s.sendShortcut(fx)
	case mRenameAgent:
		if sess := s.currentSession(); sess != nil {
			s.renameSession(sess)
		}
	case mDisconnect:
		s.disconnectAgent(agent.Claude, fx)
	case mConnectClaude:
		s.toggleAgent(agent.Claude, fx)
	case mConnectCodex:
		s.toggleAgent(agent.Codex, fx)
	case mConnectGemini:
		s.toggleAgent(agent.Gemini, fx)
	case mCopyPath:
		if p := s.copyPath(s.currentPath()); p != "" {
			fx.SetClipboard(p)
		}
	case mSplit, mSplitDown, mSplitLeft, mSplitUp: // ⌘\: the terminal when it has focus, else the editor
		zone := map[string]dropZone{mSplit: dropRight, mSplitDown: dropBottom, mSplitLeft: dropLeft, mSplitUp: dropTop}[id]
		if s.focused() == PaneTerminal {
			s.splitTerminal(s.terms.current(), zone, fx)
		} else {
			s.splitEditor(zone)
		}
	case mShowChanges:
		s.showChanges(fx)
	case mBranches:
		s.openBranches(fx)
	case mAnnotate:
		s.toggleAnnotate()
	case mFileHistory, mSelectionHistory:
		s.showHistory(id == mSelectionHistory, fx)
	case mLocalHistory, mLocalSelectionHistory:
		s.showLocalHistory(id == mLocalSelectionHistory, fx)
	case mResolve:
		s.resolveConflicts(fx)
	case mCommitOutput:
		if s.notice = s.whyNot(id); s.notice == "" {
			s.openOutput(fx)
		}
	case mStash:
		s.stashChanges(fx)
	case mPush:
		s.branchPush(fx)
	case mPull:
		s.gitPull(fx)
	case mFetch:
		s.gitFetch(fx)
	case mReviewBranch:
		s.openRefPick("")
	case mReviewPull:
		s.openPullPick(fx)
	case mChangedFiles:
		session := ""
		if sel := s.selectedSession(); s.narrowed() && sel.Detailed() {
			session = sel.ID // only the agent's, as Files shows
		}
		s.openChanges(s.project(), session, fx).agent = session
	case mNextUse, mPrevUse:
		s.stepUse(id == mNextUse, fx)
	case mNextChange, mPrevChange:
		if s.notice = s.whyNot(id); s.notice == "" {
			s.stepChange(map[string]int{mNextChange: 1, mPrevChange: -1}[id], fx)
		}
	case mNextChangedFile, mPrevChangedFile:
		s.stepChangedFile(map[string]int{mNextChangedFile: 1, mPrevChangedFile: -1}[id], fx)
	case mPeekChange:
		s.peekAtCaret()
	case mRevertChange:
		s.revertChangeAtCaret(fx)
	case mStageLines:
		s.stageShown(fx)
	case mReviewSession:
		s.reviewPicked(fx)
	case mNextUnreviewed:
		s.nextUnreviewed(fx)
	case mAcceptNext:
		s.acceptNext(fx)
	case mComment:
		s.commentHere(fx)
	case mNotProblem:
		s.dismissHere()
	case mAskOpinion:
		s.askOpinionHere(fx)
	case mNextComment:
		s.stepComment(1, fx)
	case mPrevComment:
		s.stepComment(-1, fx)
	case mSendComments:
		s.openSend(fx)
	case mCompareWith:
		s.compareWith(fx)
	case mCompareClipboard:
		s.compareClipboard(s.compareTarget(), s.focused() != PaneTree, fx)
	case mSemanticDiff:
		s.toggleDiffText()
	case mNextTab:
		s.stepTab(1, fx)
	case mPrevTab:
		s.stepTab(-1, fx)
	case mSaveAll:
		for _, f := range s.dirtyFiles() {
			s.saveFile(f, fx)
		}
	case mNewFile:
		if t, ok := s.toolFor(toolFiles); ok && !t.isOpen(s) { // its name is typed there
			t.toggle(s, fx)
		}
		s.beginTreeEdit(treeCreateFile, s.filesTree().CursorID())
	case mRenameFile:
		s.beginTreeRename(s.filesTree().CursorID())
	case mCollapseAll:
		s.collapseTree()
	case mExpandFolder:
		s.expandTree(fx)
	case mSelectOpened:
		s.selectOpened(fx)
	case mShowMove:
		s.showMove()
	case mMoveFile:
		s.openMover(s.filesTree().CursorID(), fx)
	case mTrashFile:
		s.confirmTreeTrash(s.filesTree().CursorID(), fx)
	case mToggleFiles, mToggleAgents, mSearchPane, mToggleProblems, mCommit, mToggleOutline, mToggleTerm, mGitLog:
		all := toolTable()
		s.summonTool(all[slices.IndexFunc(all, func(t tool) bool { return t.cmd == id })].id, fx)
	case mGitOwnCommits:
		s.showOwnCommits(refHead, fx)
	case mRunLinters:
		s.runLinters(fx)
	case mShowWelcome:
		s.readWelcome(true, false, fx)
	case mResetToolLayout:
		s.resetToolLayout(fx)
	case mNewTab: // ⌘T: a new terminal with one focused (or no windows), else a new window tab
		if s.shell != nil && !s.terminalFocused() {
			s.shell.newTab(s)
		} else {
			s.openTerminal(fx)
		}
	case mNextWorkTab, mPrevWorkTab, mCloseWorkTab, mMoveWorkTabOut, mMergeWindows:
		s.shell.workTabCommand(s, id)
	case mNewTerm:
		s.openTerminal(fx)
	case mCloseTerminal:
		s.requestCloseTerminal(s.terms.cur, fx)
	case mHideTerm:
		s.hideTab(s.terms.current())
	case mShowHiddenTerms:
		s.showHiddenTerminals()
	case mClearTerm:
		s.clearTerminal()
	case mPrevCommand:
		s.stepCommand(-1)
	case mNextCommand:
		s.stepCommand(1)
	case mSelectOutput:
		s.selectOutput()
	case mCopyOutput:
		s.copyOutput(fx)
	case mNextTerm:
		s.stepTerminal(1)
	case mPrevTerm:
		s.stepTerminal(-1)
	case mQuit:
		s.requestQuit(fx)
	case mTerminalFocus:
		s.toggleTerminalFocus(fx)
	case mPane1, mPane2, mPane3, mPane4:
		s.activateNth(int(id[len(id)-1] - '1'))
	}
}

// visible reports whether pane p is shown.
func (s *State) visible(p Pane) bool {
	switch p {
	case PaneTree:
		return s.toolOn(toolFiles)
	case PaneSessions:
		return s.toolOn(toolAgents) && s.wide
	case PaneOutline:
		return s.toolOn(toolOutline) && s.wide
	case PaneSearch:
		return s.toolOn(toolSearch)
	case PaneProblems:
		return s.toolOn(toolProblems)
	case PaneCommit:
		return s.toolOn(toolCommit)
	case PaneGitLog:
		return s.gitLog.open
	case PaneTerminal:
		return s.terms.open || s.pane >= 0 && s.pane < len(s.panes) && s.panes[s.pane].terminal() != nil && !s.panes[s.pane].terminalOnly()
	}
	return true
}

// leaveHidden moves focus off a pane that was just hidden.
func (s *State) leaveHidden() {
	if !s.visible(s.focused()) {
		if p := s.editorPaneIndex(); p >= 0 && p < len(s.panes) && s.panes[p].shownPath() != "" {
			s.pane = p
			s.lastEditorView = s.panes[p].viewID
			s.focus.Select(int(PaneEditor))
		} else {
			s.focus.Select(int(PaneTree))
		}
	}
}
