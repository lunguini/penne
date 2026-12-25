package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lunguini/flatte"
)

// Command IDs: a menu item's, which a context menu, a toolbar button or a
// shortcut may share.
const (
	mGoToFile             = "file.goto"
	mGoToSymbol           = "file.gotoSymbol"
	mFileSymbols          = "file.gotoFileSymbol"
	mGoToLine             = "file.gotoLine"
	mRecentFiles          = "file.recent"
	mRecentLocations      = "file.recentLocations"
	mCommandPalette       = "app.commandPalette"
	mNewTab               = "file.newTab"
	mOpen                 = "file.open"
	mOpenFolder           = "file.openFolder"
	mAddFolder            = "file.addFolder"
	mOpenAsProject        = "file.openAsProject" // the light editor's (lightedit.go)
	mNewWorkspace         = "file.newWorkspace"
	mOpenWorkspace        = "file.openWorkspace"
	mSaveWorkspaceAs      = "file.saveWorkspaceAs"
	mRenameWorkspace      = "file.renameWorkspace"
	mRemoveFolder         = "file.removeFolder"
	mSwitchWorkspace      = "file.switchWorkspace"
	mInstallExtension     = "file.installExtension"
	mSave                 = "file.save"
	mSaveAll              = "file.saveAll"
	mUndo                 = "edit.undo"
	mRedo                 = "edit.redo"
	mCut                  = "edit.cut"
	mCopy                 = "edit.copy"
	mPaste                = "edit.paste"
	mSelectAll            = "edit.selectAll"
	mLineComment          = "edit.lineComment"
	mBlockComment         = "edit.blockComment"
	mBookmarkToggle       = "edit.bookmarkToggle"
	mSurround             = "refactor.surroundWith"
	mBookmarkMnemonic     = "navigate.bookmarkMnemonic"
	mShowBookmarks        = "navigate.bookmarks"
	mGoToBookmark0        = "navigate.bookmark0"
	mGoToBookmark1        = "navigate.bookmark1"
	mGoToBookmark2        = "navigate.bookmark2"
	mGoToBookmark3        = "navigate.bookmark3"
	mGoToBookmark4        = "navigate.bookmark4"
	mGoToBookmark5        = "navigate.bookmark5"
	mGoToBookmark6        = "navigate.bookmark6"
	mGoToBookmark7        = "navigate.bookmark7"
	mGoToBookmark8        = "navigate.bookmark8"
	mGoToBookmark9        = "navigate.bookmark9"
	mDuplicate            = "edit.duplicate"
	mDeleteLine           = "edit.deleteLine"
	mJoinLines            = "edit.joinLines"
	mStartLine            = "edit.startLine"
	mStartLineBefore      = "edit.startLineBefore"
	mMoveLineUp           = "edit.moveLineUp"
	mMoveLineDown         = "edit.moveLineDown"
	mSelectAllOccurrences = "edit.selectAllOccurrences"
	mExtendSelection      = "edit.selectExtend"
	mShrinkSelection      = "edit.selectShrink"
	mMoveStatementUp      = "edit.moveStatementUp"
	mMoveStatementDown    = "edit.moveStatementDown"
	mFind                 = "edit.find"
	mFindInFiles          = "edit.findInFiles"
	mReplaceInFiles       = "edit.replaceInFiles"
	mFindFiles            = "edit.findFiles"
	mNextResult           = "edit.nextResult"
	mPrevResult           = "edit.prevResult"
	mSearchPane           = "view.searchPane"
	mReplace              = "edit.replace"
	mFindNext             = "edit.findNext"
	mFindPrev             = "edit.findPrev"
	mGoToDefinition       = "edit.goToDefinition"
	mGoToImplementation   = "edit.goToImplementation"
	mGoToTypeDefinition   = "edit.goToTypeDefinition"
	mNextUse              = "edit.nextUse"
	mPrevUse              = "edit.previousUse"
	mGoToDeclaration      = "edit.goToDeclaration"
	mReformat             = "edit.reformat"
	mOptimizeImports      = "edit.optimizeImports"
	mGoToTest             = "edit.goToTest"
	mGenerate             = "edit.generate"
	mFindUsages           = "edit.findUsages"
	mGoBack               = "edit.goBack"
	mLastEdit             = "edit.lastEdit"
	mCollapseAll          = "files.collapseAll"
	mExpandFolder         = "files.expandFolder"
	mSelectOpened         = "files.selectOpened"
	mGoForward            = "edit.goForward"
	mNextMatch            = "edit.addNext"
	mSuggest              = "edit.suggest"
	mQuickFix             = "edit.quickFix"
	mNextProblem          = "edit.nextProblem"
	mPrevProblem          = "edit.prevProblem"
	mParameterInfo        = "edit.parameterInfo"
	mQuickDoc             = "edit.quickDoc"
	mRename               = "edit.rename"
	mFold                 = "edit.fold"
	mUnfold               = "edit.unfold"
	mFoldAll              = "edit.foldAll"
	mUnfoldAll            = "edit.unfoldAll"
	mFoldTree             = "edit.foldRecursively"
	mUnfoldTree           = "edit.unfoldRecursively"
	mFoldLevel1           = "edit.foldLevel1"
	mFoldLevel2           = "edit.foldLevel2"
	mFoldLevel3           = "edit.foldLevel3"
	mFoldLevel4           = "edit.foldLevel4"
	mCopyPath             = "edit.copyPath"
	mToggleFiles          = "view.files"
	mToggleAgents         = "view.agents"
	mToggleOutline        = "view.outline"
	mToggleProblems       = "view.problems"
	mRunLinters           = "view.runLinters"
	mToggleTerm           = "view.terminal"
	mResetToolLayout      = "view.resetToolLayout"
	mShowWelcome          = "view.welcome"
	mTerminalFocus        = "view.terminalFocus"
	mLanguage             = "view.language"
	mIndentation          = "view.indentation"
	mSoftWrap             = "view.softWrap"
	mMarkdownPreview      = "view.markdownPreview"
	mZoomIn               = "view.zoomIn"
	mZoomOut              = "view.zoomOut"
	mZoomReset            = "view.zoomReset"
	mNewTerm              = "term.new"
	mClearTerm            = "term.clear"
	mNextTerm             = "term.next"
	mPrevTerm             = "term.prev"
	mCloseTerminal        = "term.close"
	mHideTerm             = "term.hide"
	mShowHiddenTerms      = "term.showHidden"
	mPrevCommand          = "term.prevCommand"
	mNextCommand          = "term.nextCommand"
	mSelectOutput         = "term.selectOutput"
	mCopyOutput           = "term.copyOutput"
	mCloseTab             = "file.closeTab"
	mReopenTab            = "file.reopenTab"
	mFinishWaiting        = "file.finishWaiting" // a tab the penne command waits for (command.go)
	mNewFile              = "file.newFile"
	mRenameFile           = "file.rename"
	mMoveFile             = "file.move"
	mShowMove             = "file.showMove"
	mTrashFile            = "file.trash"
	mSplit                = "view.split"
	mSplitDown            = "view.splitDown"
	mSplitLeft            = "view.splitLeft"
	mSplitUp              = "view.splitUp"
	mConnectClaude        = "agents.connect"
	mSettings             = "file.settings"
	mKeyboardShortcuts    = "file.keyboardShortcuts"
	mNewAgent             = "agents.new"
	mNewAgentWith         = "agents.newWith"
	mNextWaiting          = "agents.nextWaiting"
	mSendToAgent          = "agents.send"
	mDisconnect           = "agents.disconnect"
	mConnectCodex         = "agents.connect.codex"
	mConnectGemini        = "agents.connect.gemini"
	mRenameAgent          = "agents.rename"
	mNextTab              = "view.nextTab"
	mPrevTab              = "view.prevTab"
	mNextWorkTab          = "window.nextWorkspaceTab"
	mPrevWorkTab          = "window.prevWorkspaceTab"
	mCloseWorkTab         = "window.closeWorkspaceTab"
	mMoveWorkTabOut       = "window.moveWorkspaceTab"
	mMergeWindows         = "window.mergeWindows"
	mShowChanges          = "review.changes"
	mChangedFiles         = "review.files"
	mCompareWith          = "review.compareWith"
	mCompareClipboard     = "review.compareClipboard"
	mSemanticDiff         = "review.semantic"
	mNextChange           = "review.next"
	mPrevChange           = "review.prev"
	mNextChangedFile      = "review.nextFile"
	mPrevChangedFile      = "review.prevFile"
	mReviewSession        = "review.session"
	mReviewBranch         = "review.branch"
	mReviewPull           = "review.pull"
	mAskOpinion           = "review.opinion"
	mNextUnreviewed       = "review.nextUnreviewed"
	mAcceptNext           = "review.acceptNext"
	mComment              = "review.comment"
	mNotProblem           = "review.notProblem"
	mNextComment          = "review.nextComment"
	mPrevComment          = "review.prevComment"
	mSendComments         = "review.sendComments"
	mPeekChange           = "review.peekChange"
	mRevertChange         = "review.revertChange"
	mStageLines           = "review.stageLines"
	mBranches             = "view.branches"
	mCommit               = "git.commit"
	mPush                 = "git.push"
	mPull                 = "git.pull"
	mFetch                = "git.fetch"
	mAnnotate             = "view.annotate"
	mFileHistory          = "git.history"
	mGitLog               = "git.log"
	mGitOwnCommits        = "git.ownCommits"
	mSelectionHistory     = "git.historySelection"
	mResolve              = "git.resolve"
	mStash                = "git.stash"
	mCommitOutput         = "git.commitOutput"
	mQuit                 = "app.quit"
	mReportIssue          = "help.reportIssue"
	mServerLog            = "help.serverLog"
	mServerAnswer         = "help.serverAnswer"
	mPane1                = "view.pane1"
	mPane2                = "view.pane2"
	mPane3                = "view.pane3"
	mPane4                = "view.pane4"
)

// scope is where a command's chords are keys the dispatcher takes (a menu
// bar takes a ⌘ chord everywhere).
type scope uint8

const (
	anywhere   scope = iota // in the panes Penne owns, whatever has focus
	inEditor                // only with the editor focused
	inTerminal              // only with a terminal focused
	inFiles                 // only with the Files tree focused
	inDiff                  // only with a diff focused in the editor
)

// allows reports whether a command of scope sc can run with pane focused.
func (sc scope) allows(pane Pane) bool {
	switch sc {
	case inEditor, inDiff:
		return pane == PaneEditor
	case inTerminal:
		return pane == PaneTerminal
	case inFiles:
		return pane == PaneTree
	}
	return true
}

// sharesScope reports whether a and b can both act with one pane focused:
// commands of two panes (the editor's and the Files tree's) may share a
// chord, each taken only with its pane focused.
func (a command) sharesScope(b command) bool {
	return a.scope == b.scope || a.scope == anywhere || b.scope == anywhere || a.scope.allows(PaneEditor) && b.scope.allows(PaneEditor)
}

// command is one thing Penne can do. keys are its chords as the settings
// file writes them (parseChord), the menu's first: the first ⌘ chord (⌥
// with a character in a window) is the menu item's, and a host delivers
// it as the item's MenuEvent; the others (a terminal's Ctrl for ⌘, Alt+D,
// F7) reach the dispatcher as keys, which takes them where scope says.
type command struct {
	id, label string
	keys      []string
	scope     scope
	also      string // more words the launcher finds it by, not shown
	// terminal is its chord in a terminal, for keys that one cannot send
	// (terminalStrokeRules); a preset's or the user's own that it can send
	// goes first.
	terminal string
}

// commands is every command, in the menu bar's order: a chord of two runs
// the first that can act where it was pressed.
var commands = []command{
	{id: mGoToFile, label: "Go to File…", keys: []string{"cmd+p", "ctrl+p", "shift shift"}}, // ⇧⇧: IntelliJ's Search Everywhere
	{id: mGoToSymbol, label: "Go to Symbol…", keys: []string{"cmd+alt+o"}, also: "class function type"},
	{id: mFileSymbols, label: "Go to Symbol in File…", also: "structure outline"},
	{id: mGoToLine, label: "Go to Line…", keys: []string{"cmd+l", "ctrl+g", "alt+l"}},
	{id: mRecentFiles, label: "Recent Files…", keys: []string{"cmd+e"}, also: "switcher open tabs"},
	{id: mRecentLocations, label: "Recent Locations…"},
	{id: mCommandPalette, label: "Command Palette", keys: []string{"cmd+shift+p", "alt+shift+p", "ctrl+shift+p"}},
	// ⌘T is context-aware (menu): a terminal's new tab with a terminal
	// focused, anywhere else a new window tab. The TUI has no window tabs,
	// so it has no chord to send: its New Terminal is ⌥T.
	{id: mNewTab, label: "New Tab", keys: []string{"cmd+t"}},
	// The Files commands act on the tree's row, only with the tree
	// focused: their chords may be the editor's (⇧F6, ⌘⌫).
	{id: mNewFile, label: "New File…", keys: []string{"cmd+n", "ctrl+n"}, scope: inFiles},
	{id: mRenameFile, label: "Rename…", keys: []string{"f2"}, scope: inFiles},
	{id: mMoveFile, label: "Move to Folder…", scope: inFiles, also: "imports refactor"},
	{id: mShowMove, label: "Show Waiting Move", also: "imports rename preview answer"},
	{id: mTrashFile, label: treeTrashLabel(), keys: []string{"cmd+backspace", "ctrl+backspace"}, scope: inFiles, terminal: "alt+backspace"},
	// As Fold All and Unfold All in the editor: the pane with the keyboard
	// folds. (⌘- and ⌘= zoom the text in every keymap.)
	{id: mCollapseAll, label: "Collapse All Folders", keys: []string{"cmd+alt+shift+[", "alt+shift+-"}, scope: inFiles, also: "files tree fold"},
	{id: mExpandFolder, label: "Expand Selected Folder", keys: []string{"cmd+alt+shift+]", "alt+shift+="}, scope: inFiles, also: "files tree unfold all"},
	{id: mSelectOpened, label: "Select Opened File", keys: []string{"alt+f1"}, also: "reveal locate file tree"},
	{id: mOpen, label: "Open…", keys: []string{"cmd+o", "ctrl+o"}},
	{id: mOpenFolder, label: "Open Folder…", keys: []string{"cmd+shift+o", "alt+shift+o", "ctrl+shift+o"}},
	{id: mAddFolder, label: "Add Folder to Workspace…"},
	{id: mOpenAsProject, label: "Open Folder as Project…"},
	{id: mNewWorkspace, label: "New Workspace…"},
	{id: mOpenWorkspace, label: "Open Workspace…"},
	{id: mSwitchWorkspace, label: "Switch Workspace…", keys: []string{"ctrl+alt+o"}},
	{id: mSaveWorkspaceAs, label: "Save Workspace As…"},
	{id: mRenameWorkspace, label: "Rename Workspace…"},
	{id: mRemoveFolder, label: "Remove Folder from Workspace"},
	{id: mSave, label: "Save", keys: []string{"cmd+s", "ctrl+s"}},
	{id: mSaveAll, label: "Save All", keys: []string{"cmd+alt+s", "ctrl+alt+s"}},
	{id: mSettings, label: "Settings…", keys: []string{"cmd+,", "ctrl+,"}, terminal: "alt+shift+,"},
	{id: mKeyboardShortcuts, label: "Keyboard Shortcuts…"},
	{id: mInstallExtension, label: "Install Extension from File…"},
	{id: mCloseTab, label: "Close Tab", keys: []string{"cmd+w", "ctrl+w"}},
	{id: mReopenTab, label: "Reopen Closed Tab", keys: []string{"cmd+shift+t", "ctrl+shift+t", "alt+shift+w"}, also: "undo close"},
	{id: mFinishWaiting, label: "Save and Finish", keys: []string{"cmd+shift+s", "alt+w"}, scope: inEditor},
	{id: mQuit, label: "Quit", keys: []string{"ctrl+q"}},

	{id: mUndo, label: "Undo", keys: []string{"cmd+z", "ctrl+z"}},
	{id: mRedo, label: "Redo", keys: []string{"cmd+shift+z", "ctrl+shift+z", "cmd+y", "ctrl+y"}},
	{id: mCut, label: "Cut", keys: []string{"cmd+x", "ctrl+x"}},
	{id: mCopy, label: "Copy", keys: []string{"cmd+c", "ctrl+c"}},
	{id: mPaste, label: "Paste", keys: []string{"cmd+v"}},
	{id: mSelectAll, label: "Select All", keys: []string{"cmd+a", "ctrl+a"}},
	// The TUI decodes Ctrl+/ (US, 0x1f) as Ctrl+_.
	{id: mLineComment, label: "Toggle Line Comment", keys: []string{"cmd+/", "ctrl+_"}, scope: inEditor},
	{id: mBlockComment, label: "Toggle Block Comment", keys: []string{"alt+cmd+/", "ctrl+alt+_"}, scope: inEditor},
	{id: mBookmarkToggle, label: "Toggle Bookmark", keys: []string{"f3"}, scope: inEditor},
	{id: mBookmarkMnemonic, label: "Toggle Mnemonic Bookmark…", keys: []string{"alt+f3"}, scope: inEditor},
	{id: mShowBookmarks, label: "Show Bookmarks…", keys: []string{"cmd+f3", "ctrl+alt+q"}},
	{id: mGoToBookmark0, label: "Go to Bookmark 0", keys: []string{"ctrl+0"}, scope: inEditor, terminal: "alt+shift+0"},
	{id: mGoToBookmark1, label: "Go to Bookmark 1", keys: []string{"ctrl+1"}, scope: inEditor, terminal: "alt+shift+1"},
	{id: mGoToBookmark2, label: "Go to Bookmark 2", keys: []string{"ctrl+2"}, scope: inEditor, terminal: "alt+shift+2"},
	{id: mGoToBookmark3, label: "Go to Bookmark 3", keys: []string{"ctrl+3"}, scope: inEditor, terminal: "alt+shift+3"},
	{id: mGoToBookmark4, label: "Go to Bookmark 4", keys: []string{"ctrl+4"}, scope: inEditor, terminal: "alt+shift+4"},
	{id: mGoToBookmark5, label: "Go to Bookmark 5", keys: []string{"ctrl+5"}, scope: inEditor, terminal: "alt+shift+5"},
	{id: mGoToBookmark6, label: "Go to Bookmark 6", keys: []string{"ctrl+6"}, scope: inEditor, terminal: "alt+shift+6"},
	{id: mGoToBookmark7, label: "Go to Bookmark 7", keys: []string{"ctrl+7"}, scope: inEditor, terminal: "alt+shift+7"},
	{id: mGoToBookmark8, label: "Go to Bookmark 8", keys: []string{"ctrl+8"}, scope: inEditor, terminal: "alt+shift+8"},
	{id: mGoToBookmark9, label: "Go to Bookmark 9", keys: []string{"ctrl+9"}, scope: inEditor, terminal: "alt+shift+9"},
	{id: mSurround, label: "Surround With…", keys: []string{"alt+cmd+t", "ctrl+alt+t"}, scope: inEditor},
	{id: mReformat, label: "Reformat Code", scope: inEditor},
	{id: mOptimizeImports, label: "Optimize Imports", scope: inEditor},
	{id: mDuplicate, label: "Duplicate Line or Selection", keys: []string{"alt+shift+down"}, scope: inEditor},
	{id: mDeleteLine, label: "Delete Line", keys: []string{"cmd+shift+k", "alt+shift+k"}, scope: inEditor},
	{id: mJoinLines, label: "Join Lines", keys: []string{"ctrl+shift+j", "alt+shift+j"}, scope: inEditor},
	// VS Code's ⌘↩ and ⇧⌘↩, and IntelliJ's ⇧↩.
	{id: mStartLine, label: "Start New Line", keys: []string{"cmd+enter", "shift+enter"}, scope: inEditor, terminal: "ctrl+j"},
	{id: mStartLineBefore, label: "Start New Line Before", keys: []string{"cmd+shift+enter", "ctrl+alt+enter"}, scope: inEditor, terminal: "ctrl+alt+l"},
	{id: mMoveLineUp, label: "Move Line Up", keys: []string{"alt+up"}, scope: inEditor},
	{id: mMoveLineDown, label: "Move Line Down", keys: []string{"alt+down"}, scope: inEditor},
	{id: mSelectAllOccurrences, label: "Select All Occurrences", scope: inEditor},
	{id: mExtendSelection, label: "Extend Selection", scope: inEditor},
	{id: mShrinkSelection, label: "Shrink Selection", scope: inEditor},
	{id: mMoveStatementUp, label: "Move Statement Up", scope: inEditor},
	{id: mMoveStatementDown, label: "Move Statement Down", scope: inEditor},
	{id: mFind, label: "Find…", keys: []string{"cmd+f", "ctrl+f"}},
	{id: mReplace, label: "Replace…", keys: []string{"cmd+alt+f", "ctrl+alt+f"}},
	{id: mFindInFiles, label: "Find in Files…", keys: []string{"cmd+shift+f", "alt+shift+f", "ctrl+shift+f"}},
	{id: mReplaceInFiles, label: "Replace in Files…", keys: []string{"cmd+shift+h", "alt+shift+h", "ctrl+shift+h"}},
	{id: mFindFiles, label: "Find Files…", keys: []string{"cmd+alt+shift+f", "alt+shift+n", "ctrl+alt+shift+f"}},
	{id: mSearchPane, label: "Find in Files Pane"},
	{id: mNextResult, label: "Next Result", keys: []string{"ctrl+alt+."}, terminal: "f8"},
	{id: mPrevResult, label: "Previous Result", keys: []string{"ctrl+alt+,"}, terminal: "shift+f8"},
	{id: mFindNext, label: "Find Next", keys: []string{"cmd+g", "ctrl+alt+g"}},
	{id: mFindPrev, label: "Find Previous", keys: []string{"cmd+shift+g", "ctrl+shift+g", "shift+f3"}},
	{id: mGoToDefinition, label: "Go to Definition", keys: []string{"cmd+b", "ctrl+alt+b"}, scope: inEditor, also: "declaration"},
	{id: mGoToImplementation, label: "Go to Implementation", keys: []string{"cmd+f12", "ctrl+alt+f12"}, scope: inEditor},
	{id: mGoToTypeDefinition, label: "Go to Type Definition", keys: []string{"cmd+shift+b", "ctrl+shift+b"}, scope: inEditor, terminal: "alt+shift+y"},
	{id: mGoToDeclaration, label: "Go to Declaration", scope: inEditor, also: "header"},
	{id: mGoToTest, label: "Go to Test", scope: inEditor, also: "subject spec"},
	{id: mFindUsages, label: "Find Usages", keys: []string{"cmd+alt+f7", "alt+f7", "ctrl+alt+f7"}, scope: inEditor, also: "references"},
	{id: mNextUse, label: "Next Usage in File", scope: inEditor, also: "occurrence use symbol highlight"},
	{id: mPrevUse, label: "Previous Usage in File", scope: inEditor, also: "occurrence use symbol highlight"},
	// Back and Forward as in Xcode, Safari and IntelliJ on the Mac.
	{id: mGoBack, label: "Go Back", keys: []string{"cmd+[", "cmd+alt+left", "ctrl+-", "ctrl+alt+left"}},
	{id: mGoForward, label: "Go Forward", keys: []string{"cmd+]", "cmd+alt+right", "ctrl+alt+right", "alt+]"}},
	{id: mLastEdit, label: "Last Edit Location", keys: []string{"cmd+shift+backspace", "ctrl+alt+backspace"}, terminal: "alt+shift+z"},
	{id: mNextMatch, label: "Add Next Occurrence", keys: []string{"alt+j"}},
	{id: mSuggest, label: "Trigger Suggestion", keys: []string{"ctrl+space"}, scope: inEditor},
	{id: mQuickFix, label: "Show Quick Fixes", keys: []string{"alt+enter"}, scope: inEditor},
	// Xcode's ⌘' and ⇧⌘' step through the issues; F2 and ⇧F2 as in IntelliJ.
	{id: mNextProblem, label: "Next Problem", keys: []string{"cmd+'", "f2"}, scope: inEditor},
	{id: mPrevProblem, label: "Previous Problem", keys: []string{"cmd+shift+'", "shift+f2"}, scope: inEditor},
	{id: mGenerate, label: "Generate…", scope: inEditor, also: "implement methods tags test"},
	{id: mParameterInfo, label: "Parameter Info", scope: inEditor},
	{id: mQuickDoc, label: "Quick Documentation", keys: []string{"f1"}, scope: inEditor},
	{id: mRename, label: "Rename…", keys: []string{"shift+f6"}, scope: inEditor},
	{id: mCallHierarchy, label: "Call Hierarchy", keys: []string{"ctrl+alt+h"}, scope: inEditor, also: "tree"},
	{id: mTypeHierarchy, label: "Type Hierarchy", keys: []string{"ctrl+h"}, scope: inEditor, also: "tree"},
	{id: mRefactorThis, label: "Refactor This…", keys: []string{"ctrl+t"}, scope: inEditor},
	{id: mExtractFunction, label: "Extract Function", keys: []string{"cmd+alt+m", "ctrl+alt+m"}, scope: inEditor, terminal: "alt+x"},
	{id: mExtractVariable, label: "Extract Variable", keys: []string{"cmd+alt+v", "ctrl+alt+v"}, scope: inEditor},
	{id: mInline, label: "Inline", scope: inEditor},
	{id: mMoveRefactor, label: "Move", scope: inEditor},
	{id: mChangeSignature, label: "Change Signature", scope: inEditor},
	{id: mFold, label: "Fold", keys: []string{"cmd+alt+[", "ctrl+alt+["}, scope: inEditor, also: "collapse", terminal: "alt+shift+["},
	{id: mUnfold, label: "Unfold", keys: []string{"cmd+alt+]", "ctrl+alt+]"}, scope: inEditor, also: "expand", terminal: "alt+shift+]"},
	{id: mFoldAll, label: "Fold All", keys: []string{"cmd+ctrl+["}, scope: inEditor, also: "collapse"},
	{id: mUnfoldAll, label: "Unfold All", keys: []string{"cmd+ctrl+]"}, scope: inEditor, also: "expand"},
	{id: mFoldTree, label: "Fold Recursively", scope: inEditor, also: "collapse"},
	{id: mUnfoldTree, label: "Unfold Recursively", scope: inEditor, also: "expand"},
	{id: mFoldLevel1, label: "Fold to Level 1", scope: inEditor, also: "collapse"},
	{id: mFoldLevel2, label: "Fold to Level 2", scope: inEditor, also: "collapse"},
	{id: mFoldLevel3, label: "Fold to Level 3", scope: inEditor, also: "collapse"},
	{id: mFoldLevel4, label: "Fold to Level 4", scope: inEditor, also: "collapse"},
	{id: mCopyPath, label: "Copy Path"},

	{id: mToggleFiles, label: "Files", keys: []string{"cmd+shift+e", "ctrl+alt+e"}, also: "tree project explorer"},
	{id: mToggleAgents, label: "Agents", keys: []string{"cmd+alt+b", "ctrl+alt+a"}},
	{id: mToggleOutline, label: "Outline", keys: []string{"cmd+7"}, also: "structure symbols"},
	{id: mToggleProblems, label: "Problems", keys: []string{"cmd+shift+m", "alt+shift+m"}},
	{id: mRunLinters, label: "Run Linters"},
	{id: mToggleTerm, label: "Terminal", keys: []string{"cmd+j", "alt+f12"}},
	{id: mResetToolLayout, label: "Reset Tool Window Layout"},
	{id: mTerminalFocus, label: "Toggle Terminal Focus", keys: []string{"f4", "ctrl+`"}},
	{id: mPane1, label: "Pane 1", keys: []string{"cmd+1", "alt+1"}},
	{id: mPane2, label: "Pane 2", keys: []string{"cmd+2", "alt+2"}},
	{id: mPane3, label: "Pane 3", keys: []string{"cmd+3", "alt+3"}},
	{id: mPane4, label: "Pane 4", keys: []string{"cmd+4", "alt+4"}},
	{id: mLanguage, label: "Language…", keys: []string{"cmd+shift+l", "f6", "ctrl+shift+l"}},
	{id: mIndentation, label: "Indentation…", also: "tabs spaces indent size"},
	{id: mSoftWrap, label: "Soft Wrap", keys: []string{"alt+z"}, scope: inEditor},
	{id: mMarkdownPreview, label: "Markdown Live", keys: []string{"cmd+shift+v", "alt+v"}, scope: inEditor},
	{id: mZoomIn, label: "Zoom In", keys: []string{"cmd+=", "cmd+shift+=", "ctrl+="}, terminal: "alt+="},
	{id: mZoomOut, label: "Zoom Out", keys: []string{"cmd+-", "alt+-", "ctrl+shift+-"}},
	{id: mZoomReset, label: "Actual Size", keys: []string{"cmd+0", "alt+0"}},
	{id: mBranches, label: "Branches…"},
	{id: mAnnotate, label: "Annotate with Git Blame", scope: inEditor},
	{id: mNextTab, label: "Next Tab", keys: []string{"cmd+shift+]", "ctrl+pagedown", "ctrl+tab"}},
	{id: mPrevTab, label: "Previous Tab", keys: []string{"cmd+shift+[", "ctrl+pageup", "ctrl+shift+tab"}},
	// The editor's tabs have ⌃⇥ and ⇧⌘], so the workspaces' have IntelliJ's
	// next project window.
	{id: mNextWorkTab, label: "Next Workspace Tab", keys: []string{"cmd+alt+`"}, also: "window project"},
	{id: mPrevWorkTab, label: "Previous Workspace Tab", keys: []string{"cmd+alt+shift+`"}, also: "window project"},
	{id: mCloseWorkTab, label: "Close Workspace Tab", keys: []string{"cmd+shift+w"}, also: "window project"},
	{id: mMoveWorkTabOut, label: "Move Tab to New Window", also: "workspace project"},
	{id: mMergeWindows, label: "Merge All Windows", also: "workspace tabs"},
	{id: mSplit, label: "Split Right", keys: []string{`cmd+\`, `ctrl+\`}},
	{id: mSplitDown, label: "Split Down", keys: []string{`cmd+shift+\`, `alt+\`, `ctrl+shift+\`}},
	{id: mSplitLeft, label: "Split Left"},
	{id: mSplitUp, label: "Split Up"},
	{id: mShowWelcome, label: "Show Welcome"},

	{id: mChangedFiles, label: "Changed Files", keys: []string{"cmd+alt+shift+d", "alt+c", "ctrl+alt+shift+d"}},
	{id: mReviewSession, label: "Review Session", keys: []string{"cmd+alt+shift+r", "alt+r"}, also: "agent changes"},
	{id: mReviewBranch, label: "Review Branch…"},
	{id: mReviewPull, label: "Review Pull Request…"},
	{id: mShowChanges, label: "Show Changes", keys: []string{"cmd+d", "alt+d", "ctrl+d"}},
	{id: mCompareWith, label: "Compare With…", scope: inFiles, also: "diff files"},
	{id: mCompareClipboard, label: "Compare with Clipboard", also: "diff"},
	{id: mSemanticDiff, label: "Semantic Diff"},
	{id: mNextChange, label: "Next Change", keys: []string{"cmd+alt+shift+]", "f7"}, scope: inEditor},
	{id: mPrevChange, label: "Previous Change", keys: []string{"cmd+alt+shift+[", "shift+f7"}, scope: inEditor},
	{id: mNextChangedFile, label: "Next Changed File", keys: []string{"alt+right"}, scope: inDiff}, // as IntelliJ's diff
	{id: mPrevChangedFile, label: "Previous Changed File", keys: []string{"alt+left"}, scope: inDiff},
	{id: mPeekChange, label: "Peek Change", keys: []string{"alt+shift+f7"}, scope: inEditor},
	{id: mRevertChange, label: "Revert Change", keys: []string{"cmd+alt+z", "ctrl+alt+z"}, scope: inEditor},
	{id: mStageLines, label: "Stage Lines", keys: []string{"cmd+alt+shift+s", "alt+a"}, scope: inEditor},
	{id: mNextUnreviewed, label: "Next Unreviewed Change", keys: []string{"cmd+alt+u", "ctrl+alt+u"}, scope: inEditor},
	{id: mAcceptNext, label: "Accept Change and Go to Next", keys: []string{"cmd+alt+y", "ctrl+alt+y"}, scope: inEditor},
	{id: mComment, label: "Comment on Change…", keys: []string{"cmd+alt+'", "alt+m"}, scope: inEditor},
	{id: mNotProblem, label: "Not a Problem", scope: inEditor},
	{id: mAskOpinion, label: "Ask Another Agent to Check…"},
	{id: mNextComment, label: "Next Comment", keys: []string{"cmd+alt+i", "alt+i"}, scope: inEditor},
	{id: mPrevComment, label: "Previous Comment", keys: []string{"cmd+alt+shift+i", "alt+shift+i"}, scope: inEditor},
	{id: mSendComments, label: "Send Comments…", keys: []string{"cmd+alt+shift+'", "alt+s"}, scope: inEditor},

	{id: mCommit, label: "Commit…", keys: []string{"cmd+alt+k", "ctrl+alt+k"}},
	{id: mPush, label: "Push…", keys: []string{"cmd+alt+shift+k", "alt+shift+u"}},
	{id: mPull, label: "Pull"},
	{id: mFetch, label: "Fetch"},
	{id: mGitLog, label: "Git Log"},
	{id: mGitOwnCommits, label: "Commits Not in Main Branch"},
	{id: mFileHistory, label: "Show History"},
	{id: mSelectionHistory, label: "Show History for Selection"},
	{id: mLocalHistory, label: "Show Local History"},
	{id: mLocalSelectionHistory, label: "Show Local History for Selection"},
	{id: mResolve, label: "Resolve Conflicts…"},
	{id: mStash, label: "Stash Changes"},
	{id: mCommitOutput, label: "Show Commit Output"},

	{id: mNewAgent, label: "New Agent Session", keys: []string{"cmd+alt+n", "ctrl+alt+n"}},
	{id: mNewAgentWith, label: "New Agent Session With…"},
	{id: mNextWaiting, label: "Next Waiting Agent", keys: []string{"cmd+alt+p", "ctrl+alt+p"}},
	{id: mSendToAgent, label: "Send to Agent", keys: []string{"cmd+alt+j", "ctrl+alt+j"}},
	{id: mRenameAgent, label: "Rename Session…"},
	{id: mConnectClaude, label: "Connect Claude Code…"},
	{id: mDisconnect, label: "Disconnect Claude Code"},
	{id: mConnectCodex, label: "Connect Codex…"},
	{id: mConnectGemini, label: "Connect Gemini CLI…"},

	{id: mNewTerm, label: "New Terminal", keys: []string{"alt+t"}},
	{id: mCloseTerminal, label: "Close Terminal"},
	{id: mHideTerm, label: "Hide Terminal"},
	{id: mShowHiddenTerms, label: "Show Hidden Terminals"},
	{id: mClearTerm, label: "Clear", keys: []string{"cmd+k"}},
	{id: mNextTerm, label: "Next Terminal", keys: []string{"alt+."}}, // ⌘] goes forward
	{id: mPrevTerm, label: "Previous Terminal", keys: []string{"cmd+alt+,", "alt+,"}},
	// ⌘↑ and ⌘↓ step between commands as in Terminal.app, VS Code and
	// Ghostty (the shell's prompt marks, OSC 133).
	{id: mPrevCommand, label: "Previous Command", keys: []string{"cmd+up"}, scope: inTerminal},
	{id: mNextCommand, label: "Next Command", keys: []string{"cmd+down"}, scope: inTerminal},
	{id: mSelectOutput, label: "Select Command Output", scope: inTerminal},
	{id: mCopyOutput, label: "Copy Command Output", scope: inTerminal},
	{id: mReportIssue, label: "Report an Issue…"},
	{id: mServerLog, label: "Language Server Log", also: "lsp output messages"},
	{id: mServerAnswer, label: "Answer Language Server…", also: "lsp question message"},
}

// keyTable is every default chord, parsed: a chord that does not parse is
// a typo in a table (the presets' too), and fails at once, where a test
// sees it.
var keyTable = func() map[string][]keyBinding {
	t := make(map[string][]keyBinding, len(commands))
	for _, c := range commands {
		for _, k := range c.keys {
			b, err := parseBinding(k)
			if err != nil {
				panic("penne: command " + c.id + ": " + err.Error())
			}
			t[c.id] = append(t[c.id], b)
		}
	}
	for _, p := range presets {
		for id, chords := range p.chords {
			for _, k := range chords {
				if _, err := parseBinding(k); err != nil {
					panic("penne: preset " + p.id + ", command " + id + ": " + err.Error())
				}
			}
			if !slices.ContainsFunc(commands, func(c command) bool { return c.id == id }) {
				panic("penne: preset " + p.id + " binds " + id + ", which is no command")
			}
		}
		for id, chords := range p.terminal {
			for _, k := range chords {
				if _, err := parseBinding(k); err != nil {
					panic("penne: preset " + p.id + ", terminal fallback " + id + ": " + err.Error())
				}
			}
			if !slices.ContainsFunc(commands, func(c command) bool { return c.id == id }) {
				panic("penne: preset " + p.id + " has a terminal fallback for " + id + ", which is no command")
			}
		}
	}
	return t
}()

// keys is command id's chords of one stroke as the keymap has them, its
// menu's first: the preset's over the defaults, the user's over those
// (resolveKeys). bindings has its sequences too.
func (s *State) keys(id string) []flatte.KeyEvent {
	if s.settings.keys == nil {
		s.resolveKeys()
	}
	keys := s.settings.keys[id]
	if s.line == 0 && len(s.settings.terminalKeys[id]) > 0 {
		keys = append(slices.Clone(keys), s.settings.terminalKeys[id]...)
	}
	return keys
}

// bindings is every way to run command id, chords and sequences, in the
// keymap's order.
func (s *State) bindings(id string) []keyBinding {
	if s.settings.keys == nil {
		s.resolveKeys()
	}
	return s.settings.bindings[id]
}

// preset is a keymap to choose from: the chords it changes, over Penne's
// ("" : Penne's own); the rest stay as Penne has them. swap makes every ⌘
// Ctrl, for keyboards without a Command key.
type preset struct {
	id, label string
	chords    map[string][]string
	swap      bool
	terminal  map[string][]string // extra fallbacks for the TUI, not the editor's keymap
}

// presets are the keymaps to choose from, in the Settings page's order.
var presets = []preset{
	{id: "", label: "Penne", terminal: map[string][]string{
		mGoToSymbol:    {"alt+shift+s"},
		mRecentFiles:   {"ctrl+e", "alt+e"},
		mToggleOutline: {"alt+7"},
		// Not in a window, where ⌥⇧- types a dash.
		mFoldAll:   {"alt+shift+-"},
		mUnfoldAll: {"alt+shift+="},
	}},
	// IntelliJ IDEA's macOS keymap: ⇧⌘A finds an action, ⇧⌘O a file, ⌘O
	// a class, ⌥⌘O a symbol, ⌘L a line, ⌘E the recent files and ⇧⌘E the
	// recent locations, ⌘R replaces, ⌃G adds the next occurrence, ⇧⌘C
	// copies the path, ⌘D duplicates the line and ⌥D shows the diff,
	// ⌘⌫ deletes the line, ⌥⇧↑ and ⌥⇧↓ move it, ⌃⌘G selects every
	// occurrence, ⌃⌥⇧↓ and ⌃⌥⇧↑ (F7 and ⇧F7 in a diff) step between
	// changes, ⌘[ and ⌘] go back and forward, ⌘1, ⌘7, ⌘9 and ⌥F12 are the
	// files, the structure, the changes and the terminal.
	{id: "intellij", label: "IntelliJ IDEA (macOS)", chords: map[string][]string{
		mCommandPalette: {"cmd+shift+a", "alt+shift+a", "ctrl+shift+a"},
		mReplace:        {"cmd+r", "ctrl+r"},
		mReplaceInFiles: {"cmd+shift+r", "alt+shift+r", "ctrl+shift+r"},
		mGoToFile:       {"cmd+shift+o", "alt+shift+o", "ctrl+shift+o", "shift shift"},
		// ⌘O goes to a class and ⌥⌘O to a symbol there; Penne's Open… and
		// Open Folder… have no IntelliJ chord, so they keep a chord of
		// their own.
		mGoToSymbol:           {"cmd+o", "alt+cmd+o", "alt+shift+s"},
		mOpen:                 {"ctrl+o"},
		mOpenFolder:           {"cmd+alt+shift+o", "alt+o"},
		mRecentFiles:          {"cmd+e"},
		mGoToLine:             {"cmd+l", "alt+l"}, // ⌃G adds the next occurrence
		mRecentLocations:      {"cmd+shift+e", "alt+shift+e"},
		mFindNext:             {"cmd+g"}, // ⌃G adds the next occurrence; F3 toggles a bookmark
		mBookmarkToggle:       {"f3"},
		mBookmarkMnemonic:     {"alt+f3"},
		mShowBookmarks:        {"cmd+f3"},
		mGoToBookmark0:        {"ctrl+0"},
		mGoToBookmark1:        {"ctrl+1"},
		mGoToBookmark2:        {"ctrl+2"},
		mGoToBookmark3:        {"ctrl+3"},
		mGoToBookmark4:        {"ctrl+4"},
		mGoToBookmark5:        {"ctrl+5"},
		mGoToBookmark6:        {"ctrl+6"},
		mGoToBookmark7:        {"ctrl+7"},
		mGoToBookmark8:        {"ctrl+8"},
		mGoToBookmark9:        {"ctrl+9"},
		mDuplicate:            {"cmd+d", "ctrl+d"},
		mCompareWith:          {"cmd+d", "ctrl+d"}, // in Files
		mDeleteLine:           {"cmd+backspace", "alt+shift+k"},
		mNextUse:              {"ctrl+alt+down"},
		mPrevUse:              {"ctrl+alt+up"},
		mNextResult:           {"alt+cmd+down"}, // its next occurrence; with no results shown, a cursor below
		mPrevResult:           {"alt+cmd+up"},
		mStartLine:            {"shift+enter", "cmd+shift+enter"}, // ⇧⌘↩ completes the statement there, then starts the line
		mStartLineBefore:      {"alt+cmd+enter", "ctrl+alt+enter"},
		mMoveLineUp:           {"alt+shift+up"},
		mMoveLineDown:         {"alt+shift+down"},
		mSelectAllOccurrences: {"ctrl+cmd+g", "alt+shift+g"},
		mExtendSelection:      {"alt+up"},
		mShrinkSelection:      {"alt+down"},
		mMoveStatementUp:      {"cmd+shift+up", "ctrl+shift+up"},
		mMoveStatementDown:    {"cmd+shift+down", "ctrl+shift+down"},
		mNextMatch:            {"ctrl+g"},
		mCopyPath:             {"cmd+shift+c", "alt+shift+c"},
		mGoToDefinition:       {"cmd+b", "ctrl+alt+b"},
		mGoToImplementation:   {"alt+cmd+b", "alt+shift+b"},
		mGoToTest:             {"cmd+shift+t", "alt+shift+t"},
		mReopenTab:            {"cmd+alt+shift+t", "alt+shift+w"}, // ⇧⌘T goes to the test; IntelliJ has no chord for it
		mGenerate:             {"cmd+n", "ctrl+n"},                // in the editor; in Files a new file
		mReformat:             {"alt+cmd+l", "alt+shift+l"},
		mOptimizeImports:      {"ctrl+alt+o"},
		mSwitchWorkspace:      {"ctrl+alt+shift+o", "ctrl+alt+w"}, // ⌃⌥O optimizes imports
		mParameterInfo:        {"cmd+p", "alt+p"},
		mSelectOpened:         {"alt+f1"},   // Select In…
		mRenameFile:           {"shift+f6"}, // F2 is Next Problem there
		mMoveFile:             {"f6"},
		mSurround:             {"alt+cmd+t"},
		mInline:               {"alt+cmd+n", "ctrl+alt+n"},
		mMoveRefactor:         {"f6"},
		mChangeSignature:      {"cmd+f6", "ctrl+f6"},
		mLanguage:             {"cmd+shift+l"},                   // F6 moves
		mNewAgent:             {"cmd+alt+shift+n"},               // ⌥⌘N inlines
		mFileSymbols:          {"cmd+f12", "ctrl+f12"},           // the file's structure
		mToggleAgents:         {"cmd+alt+shift+b", "ctrl+alt+a"}, // ⌥⌘B goes to the implementation
		mFindUsages:           {"alt+f7", "ctrl+alt+f7"},
		mToggleFiles:          {"cmd+1", "alt+1"}, // IntelliJ on Linux: Alt+1, Alt+9
		mPane1:                {},
		mChangedFiles:         {"cmd+9", "alt+9"},
		mNextChange:           {"ctrl+alt+shift+down", "f7"},
		mPrevChange:           {"ctrl+alt+shift+up", "shift+f7"},
		mToggleTerm:           {"alt+f12"},
		mShowChanges:          {"alt+d"}, // ⌘D duplicates the line, as it does in IntelliJ's editor
		// IntelliJ collapses and expands with ⌘- and ⌘= (⇧ for all), but
		// the user asked for ⌘+ and ⌘- to zoom the text in every keymap:
		// folding keeps Penne's ⌥⌘[ and ⌥⌘], and all of it adds ⇧ (free
		// here, as changes step with ⌃⌥⇧↓ and ⌃⌥⇧↑).
		mFoldAll:        {"cmd+alt+shift+[", "alt+shift+-"},
		mUnfoldAll:      {"cmd+alt+shift+]", "alt+shift+="},
		mToggleOutline:  {"cmd+7", "alt+7"}, // the Structure tool window (Alt+7 on Linux)
		mToggleProblems: {"cmd+6", "alt+6"},
		mNextProblem:    {"f2"},
		mPrevProblem:    {"shift+f2"},
		mCommit:         {"cmd+k", "ctrl+alt+k"},
		mPush:           {"cmd+shift+k", "alt+shift+u"},
		// ⌥⌘K, as Claude Code's JetBrains plugin pushes a selection into
		// the prompt (Commit is ⌘K here, so it is free).
		mSendToAgent: {"cmd+alt+k", "ctrl+alt+j"},
		mClearTerm:   {},
	}, terminal: map[string][]string{
		mFindNext:      {"ctrl+alt+g"}, // ⌃G adds an occurrence in the editor
		mRecentFiles:   {"ctrl+e", "alt+e"},
		mShowBookmarks: {"ctrl+alt+q"},
		mSurround:      {"ctrl+alt+t"},
		mLanguage:      {"ctrl+alt+r"},
		mNewAgent:      {"alt+n"},
	}},
	// VS Code's macOS keymap: ⌘D adds the next occurrence, F1 is the
	// palette too, ⌘K M picks the language, ⌘K ⌘S the shortcuts, ⌘K ⌘\
	// splits down, ⌃⇧G is Source Control, ⌥F5 and F7 step between
	// changes, ⌥⌘C copies the path, ⌃⇧` opens a terminal, ⌘K ⌘0 and ⌘K
	// ⌘J fold and unfold everything; ⇧⌘D shows the
	// changes (Run and Debug there, which Penne has not). ⌘K still clears
	// the terminal from within it.
	{id: "vscode", label: "VS Code (macOS)", chords: map[string][]string{
		mCommandPalette: {"cmd+shift+p", "f1", "alt+shift+p", "ctrl+shift+p"},
		// ⇧⌘O is the file's symbols there, and ⌘K ⌘O opens a folder.
		mFileSymbols:       {"cmd+shift+o", "ctrl+shift+o", "ctrl+f12"},
		mOpenFolder:        {"cmd+k cmd+o", "ctrl+k ctrl+o", "alt+shift+o"},
		mRename:            {"f2"},
		mRefactorThis:      {"ctrl+shift+r", "ctrl+t"},
		mLanguage:          {"cmd+k m", "f6"},
		mKeyboardShortcuts: {"cmd+k cmd+s", "ctrl+k ctrl+s"},             // VS Code on Linux
		mQuickDoc:          {"cmd+k cmd+i", "ctrl+k ctrl+i", "ctrl+k i"}, // a terminal's ⌃I is Tab; Show Hover (F1 is the palette there)
		mSplitDown:         {`cmd+k cmd+\`, `alt+\`, `ctrl+shift+\`},
		mNewTerm:           {"ctrl+shift+`", "alt+t"},
		mChangedFiles:      {"ctrl+shift+g", "alt+c"},
		mFindPrev:          {"cmd+shift+g", "shift+f3"}, // ⌃⇧G is Source Control
		mNextChange:        {"alt+f5"},
		mPrevChange:        {"alt+shift+f5"},
		mNextUse:           {"f7"}, // in a diff the next change (stepUse)
		mPrevUse:           {"shift+f7"},
		mCopyPath:          {"cmd+alt+c", "alt+shift+c"},
		mGoToDefinition:    {"f12", "ctrl+alt+b"},
		mFindUsages:        {"shift+f12", "ctrl+alt+f7"},
		mShowChanges:       {"cmd+shift+d", "alt+d", "ctrl+shift+d"},
		mNextMatch:         {"cmd+d", "ctrl+d"},
		mQuickFix:          {"cmd+.", "alt+enter"},
		mNextProblem:       {"f8"},
		mPrevProblem:       {"shift+f8"},
		mNextResult:        {"f4"},
		mPrevResult:        {"shift+f4"},
		mTerminalFocus:     {"ctrl+`"},
		mStartLine:         {"cmd+enter", "ctrl+enter"},
		mStartLineBefore:   {"cmd+shift+enter", "ctrl+shift+enter"},
		mFoldAll:           {"cmd+k cmd+0", "ctrl+k ctrl+0", "ctrl+k 0"}, // a terminal has no ⌃0 nor ⌃[
		mUnfoldAll:         {"cmd+k cmd+j", "ctrl+k ctrl+j"},
		mFoldTree:          {"cmd+k cmd+[", "ctrl+k ctrl+[", "ctrl+k ["},
		mUnfoldTree:        {"cmd+k cmd+]", "ctrl+k ctrl+]"},
		mFoldLevel1:        {"cmd+k cmd+1", "ctrl+k ctrl+1", "ctrl+k 1"},
		mFoldLevel2:        {"cmd+k cmd+2", "ctrl+k ctrl+2", "ctrl+k 2"},
		mFoldLevel3:        {"cmd+k cmd+3", "ctrl+k ctrl+3", "ctrl+k 3"},
		mFoldLevel4:        {"cmd+k cmd+4", "ctrl+k ctrl+4", "ctrl+k 4"},
	}, terminal: map[string][]string{
		mGoToSymbol:    {"alt+shift+s"},
		mRecentFiles:   {"ctrl+e", "alt+e"},
		mToggleOutline: {"alt+7"},
		mTerminalFocus: {"ctrl+alt+x"}, // F4 is the next result, and a terminal has no ⌃`
	}},
	{id: "winlinux", label: "Windows / Linux", swap: true, chords: map[string][]string{
		mZoomOut:        {"alt+-", "ctrl+shift+-"},
		mZoomReset:      {"alt+0"},
		mGoToLine:       {"cmd+l", "alt+l"},                  // ⌃G is Find Next once ⌘ becomes ⌃
		mGoBack:         {"cmd+alt+left", "cmd+[", "ctrl+-"}, // ⌃[ is Escape in a terminal
		mGoForward:      {"cmd+alt+right", "cmd+]", "alt+]"},
		mGoToDefinition: {"f12"},           // ⌃⌥B is Agents once ⌘ becomes ⌃
		mRefactorThis:   {"alt+shift+t"},   // ⌃T is New Tab once ⌘ becomes ⌃
		mNextResult:     {"ctrl+alt+down"}, // ⌃⌥, is the previous terminal
		mPrevResult:     {"ctrl+alt+up"},
		mGoToSymbol:     {"alt+shift+s"}, // ⌃⌥O switches the workspace
		mFoldAll:        {"alt+shift+-"}, // ⌃[ goes back
		mUnfoldAll:      {"alt+shift+="},
		mGoToBookmark0:  {"alt+shift+0"},
		mGoToBookmark1:  {"alt+shift+1"},
		mGoToBookmark2:  {"alt+shift+2"},
		mGoToBookmark3:  {"alt+shift+3"},
		mGoToBookmark4:  {"alt+shift+4"},
		mGoToBookmark5:  {"alt+shift+5"},
		mGoToBookmark6:  {"alt+shift+6"},
		mGoToBookmark7:  {"alt+shift+7"},
		mGoToBookmark8:  {"alt+shift+8"},
		mGoToBookmark9:  {"alt+shift+9"},
	}, terminal: map[string][]string{
		mStartLine:     {"alt+n"},  // ⌃J is the terminal's
		mLineComment:   {"ctrl+_"}, // as ⌃/ arrives
		mBlockComment:  {"ctrl+alt+_"},
		mToggleOutline: {"alt+7"},
	}},
}

// presetOf is the preset id names ("" : Penne's own; an unknown one too).
func presetOf(id string) preset {
	for _, p := range presets {
		if p.id == id {
			return p
		}
	}
	return presets[0]
}

// resolveKeys makes every command's chords from the settings: the preset's
// over the defaults, the user's over those (a swapping preset's ⌘ is
// Ctrl); a chord the file writes wrong is left out, and the first is kept
// as keyErr for the page to say.
func (s *State) resolveKeys() {
	st := &s.settings
	p := presetOf(st.cfg.Keymap.Preset)
	st.keys = make(map[string][]flatte.KeyEvent, len(commands))
	st.bindings = make(map[string][]keyBinding, len(commands))
	st.terminalKeys = make(map[string][]flatte.KeyEvent)
	st.sequences = st.sequences[:0]
	st.taps = st.taps[:0]
	st.keyErr = ""
	for _, c := range commands {
		var parsed []keyBinding
		var singles []flatte.KeyEvent
		for _, ch := range st.chordStrings(c) {
			b, err := parseBinding(ch)
			if err != nil {
				if st.keyErr == "" {
					st.keyErr = c.id + ": " + ch
				}
				continue
			}
			parsed = append(parsed, b)
			if !b.two() {
				singles = append(singles, b.first)
			}
		}
		for _, b := range parsed {
			if p.swap {
				if b.two() {
					b.first, _ = swapTwin(b.first, nil)
					b.then, _ = swapTwin(b.then, nil)
				} else if twin, ok := swapTwin(b.first, singles); !ok {
					continue // a terminal's twin of a ⌘ chord, which the swap makes Ctrl itself
				} else {
					b.first = twin
				}
			}
			st.bindings[c.id] = append(st.bindings[c.id], b)
			if b.tap() {
				st.taps = append(st.taps, commandSequence{id: c.id, scope: c.scope, b: b})
			} else if b.two() {
				st.sequences = append(st.sequences, commandSequence{id: c.id, scope: c.scope, b: b})
			} else {
				st.keys[c.id] = append(st.keys[c.id], b.first)
			}
		}
	}
	var users []keyBinding // the user's chords, which no fallback takes
	for id := range st.cfg.Keymap.Bindings {
		users = append(users, st.bindings[id]...)
	}
	for _, c := range commands {
		id, chords := c.id, p.terminal[c.id]
		_, own := p.chords[id]
		custom, set := st.cfg.Keymap.Bindings[id]
		ours := chords == nil && c.terminal != ""
		if ours {
			chords = []string{c.terminal}
		}
		if set && len(custom) == 0 {
			continue // an explicit unbind stays unbound
		}
		if (own || set || !ours) && slices.ContainsFunc(st.bindings[id], func(b keyBinding) bool { return b.sendable() }) {
			continue // the chosen binding already works in a terminal
		}
		for _, chord := range chords {
			b, err := parseBinding(chord)
			if err != nil || b.two() || !b.sendable() {
				if st.keyErr == "" {
					st.keyErr = id + ": terminal fallback " + chord
				}
				continue
			}
			if slices.ContainsFunc(users, b.overlaps) {
				continue
			}
			st.terminalKeys[id] = append(st.terminalKeys[id], b.first)
		}
	}
}

// swapTwin is k as a chord without ⌘ reads: a ⌘ chord's ⌘ is Ctrl. A Ctrl
// chord that twins a ⌘ chord of the same key and other modifiers is no
// chord of its own then (ok false); any other is itself.
func swapTwin(k flatte.KeyEvent, of []flatte.KeyEvent) (flatte.KeyEvent, bool) {
	if !k.Mod.Contains(flatte.ModSuper) {
		if k.Mod.Contains(flatte.ModCtrl) {
			for _, o := range of {
				if o.Key == k.Key && o.Mod.Contains(flatte.ModSuper) && o.Mod&^flatte.ModSuper == k.Mod&^flatte.ModCtrl {
					return k, false
				}
			}
		}
		return k, true
	}
	return flatte.KeyEvent{Key: k.Key, Rune: k.Rune, Mod: k.Mod&^flatte.ModSuper | flatte.ModCtrl}, true
}

// formatChord is k as the settings file writes it (parseChord's inverse):
// cmd, ctrl, alt and shift, then the key, a letter in lower case.
func formatChord(k flatte.KeyEvent) string {
	var parts []string
	for _, name := range []string{"cmd", "ctrl", "alt", "shift"} {
		if mod, _ := modifierNamed(name); k.Mod.Contains(mod) {
			parts = append(parts, name)
		}
	}
	return strings.Join(append(parts, keyName(k)), "+")
}

// keyName is k's key as a chord writes it: a character in lower case, f1,
// or a name of keyNames and specialKeys.
func keyName(k flatte.KeyEvent) string {
	if k.Key >= flatte.KeyF1 && k.Key <= flatte.KeyF12 {
		return "f" + strconv.Itoa(int(k.Key-flatte.KeyF1)+1)
	}
	if k.Key != flatte.KeyCharacter {
		for name, key := range specialKeys {
			if key == k.Key {
				return name
			}
		}
		return "?"
	}
	for name, r := range keyNames {
		if r == k.Rune {
			return name
		}
	}
	return strings.ToLower(string(k.Rune))
}

// commandOf is the command with id.
func commandOf(id string) command {
	for _, c := range commands {
		if c.id == id {
			return c
		}
	}
	return command{id: id, label: id}
}

// menuKey is the chord a menu bar shows and takes for id: its first ⌘
// chord, or ⌥ with a character in a window (a menu takes it there; a
// terminal's Alt is its own). None: ok is false.
func (s *State) menuKey(id string) (flatte.KeyEvent, bool) {
	if (s.settings.recording != "" && s.settingsShown()) || s.chordWait.on {
		return flatte.KeyEvent{}, false // the keys are the recording's, or a sequence's second
	}
	for _, k := range s.keys(id) {
		if s.sequencePrefix(k) {
			continue // a sequence's first stroke reaches the dispatcher
		}
		option := s.line > 0 && k.Key == flatte.KeyCharacter && k.Mod.Contains(flatte.ModAlt) && !k.Mod.Contains(flatte.ModCtrl)
		if k.Mod.Contains(flatte.ModSuper) || option {
			return k, true
		}
	}
	return flatte.KeyEvent{}, false
}

// commandItem is id's menu item: its label and chord from the registry.
func (s *State) commandItem(id string) flatte.MenuItem {
	it := flatte.MenuItem{ID: id, Label: commandOf(id).label}
	if k, ok := s.menuKey(id); ok {
		it.Keys = []flatte.KeyEvent{k}
	}
	return it
}

// chord is how id's shortcut shows here (keyLabel): surfaceKey, so in a
// terminal one that a terminal can send.
func (s *State) chord(id string) string {
	if b, ok := s.surfaceKey(id); ok {
		return b.label()
	}
	return ""
}

// tip is a tooltip for a control that runs command id: label, then the
// chord that works here when the command has one.
func (s *State) tip(label, id string) string {
	if c := s.chord(id); c != "" {
		return label + "  " + c
	}
	return label
}

// splitTip is the split buttons' tooltip: right, and down when bound.
func (s *State) splitTip() string {
	t := s.tip("Split right", mSplit)
	if down := s.chord(mSplitDown); down != "" {
		t += "  (down: " + down + ")"
	}
	return t
}

// surfaceKey is the binding of id that works here: in a window the menu's,
// else the first; in a terminal, its terminal-only one or one that can be
// sent, else none.
func (s *State) surfaceKey(id string) (keyBinding, bool) {
	bs := s.bindings(id)
	if len(bs) == 0 {
		return keyBinding{}, false
	}
	if s.line > 0 {
		if k, ok := s.menuKey(id); ok {
			return keyBinding{first: k}, true
		}
		return bs[0], true
	}
	if ks := s.settings.terminalKeys[id]; len(ks) > 0 {
		return keyBinding{first: ks[0]}, true
	}
	for _, b := range bs {
		if b.sendable() {
			return b, true
		}
	}
	if id == mPaste { // the terminal's own ⌘V
		return bs[0], true
	}
	return keyBinding{}, false
}

// is reports whether k is one of id's chords (a letter in either case; a
// terminal's Ctrl+C arrives as its own key).
func (s *State) is(k flatte.KeyEvent, id string) bool {
	for _, key := range s.keys(id) {
		if chordEq(key, k) {
			return true
		}
	}
	return false
}

// shortcut runs the command k is a chord of, in the registry's order, where
// its scope allows; the chords a menu bar takes never reach it (a host
// makes them the item's MenuEvent). It reports whether k was one.
func (s *State) shortcut(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	if s.shortcutIn(k, fx, anywhere) {
		return true
	}
	// A window's menu bar takes the editor's ⌘ chords from any pane, but for
	// an item that is off (freeChords): it answers from any pane too.
	if s.inWindow() && k.Mod.Contains(flatte.ModSuper) {
		if id := s.lookup(k, inEditor); slices.Contains(saysWhenOff, id) {
			s.menu(id, fx)
			return true
		}
	}
	return false
}

// terminalShortcut is shortcut for the chords that need a terminal
// focused.
func (s *State) terminalShortcut(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	return s.shortcutIn(k, fx, inTerminal)
}

// editorShortcut is shortcut for the chords that need the editor focused.
func (s *State) editorShortcut(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	return s.shortcutIn(k, fx, inEditor)
}

// treeShortcut is shortcut for the chords that need the Files tree focused.
func (s *State) treeShortcut(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	return s.shortcutIn(k, fx, inFiles)
}

// diffShortcut is shortcut for the chords that need a diff focused.
func (s *State) diffShortcut(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	return s.shortcutIn(k, fx, inDiff)
}

func (s *State) shortcutIn(k flatte.KeyEvent, fx flatte.Effects[State], where scope) bool {
	if s.startSequence(k, fx) {
		return true
	}
	id := s.lookup(k, where)
	if id == "" || s.leavesKey(id, k) {
		return false
	}
	s.menu(id, fx)
	return true
}

// lookup is the first command of scope where whose chord k is ("" none).
func (s *State) lookup(k flatte.KeyEvent, where scope) string {
	for _, c := range commands {
		if c.scope == where && s.is(k, c.id) {
			return c.id
		}
	}
	return ""
}

// leavesKey reports a command whose chords mean something else where it
// cannot run: ⇧↩ and ⌘↩ belong to a field or a page there, and IntelliJ's
// ⌥⌘↓ adds a cursor while no results show.
func (s *State) leavesKey(id string, k flatte.KeyEvent) bool {
	switch id {
	case mFinishWaiting:
		return !s.waitedFor(s.currentPath())
	case mStartLine, mStartLineBefore:
		return !s.canEditMenu(id)
	case mNextUse, mPrevUse:
		return !s.canStepNames() && (k.Key == flatte.KeyUp || k.Key == flatte.KeyDown)
	case mNextResult, mPrevResult:
		return !s.canStepResults() && (k.Key == flatte.KeyUp || k.Key == flatte.KeyDown)
	}
	return false
}

// chordEq is whether a and b are the same chord: the key, the letter in
// either case, and exactly the modifiers. With Shift, a punctuation key is
// also its shifted twin on a US keyboard (⇧⌘| is ⇧⌘\), as hosts report
// either; a terminal's ⌥ says only that twin, without the Shift.
func chordEq(a, b flatte.KeyEvent) bool {
	a, b = shiftSaid(a), shiftSaid(b)
	if a.Key == flatte.KeyCharacter && a.Rune == 'c' && a.Mod == flatte.ModCtrl && b.Key == flatte.KeyCtrlC && b.Mod&^flatte.ModCtrl == 0 {
		return true
	}
	if a.Key != b.Key || a.Mod != b.Mod {
		return false
	}
	x, y := unicode.ToLower(a.Rune), unicode.ToLower(b.Rune)
	if x == y {
		return true
	}
	return a.Mod.Contains(flatte.ModShift) && (shiftTwin(x) == y || shiftTwin(y) == x)
}

// shiftSaid is k with the Shift that typed it: a terminal sends ⌥⇧- as ⌥_.
func shiftSaid(k flatte.KeyEvent) flatte.KeyEvent {
	if k.Key == flatte.KeyCharacter && k.Mod == flatte.ModAlt && strings.ContainsRune(`!@#$%^&*()_+{}|:"<>?`, k.Rune) {
		k.Mod |= flatte.ModShift
	}
	return k
}

// shiftTwin is the key beside r on a US keyboard's number row or its
// punctuation: 1 is !, [ is {, \ is |.
func shiftTwin(r rune) rune {
	const plain, shifted = `1234567890-=[]\;',./`, `!@#$%^&*()_+{}|:"<>?`
	if i := strings.IndexRune(plain, r); i >= 0 {
		return []rune(shifted)[i]
	}
	if i := strings.IndexRune(shifted, r); i >= 0 {
		return []rune(plain)[i]
	}
	return 0
}

// parseChord reads a chord as the settings file writes it: modifiers
// joined by "+" to a key, as "cmd+shift+d". A modifier is cmd (super,
// meta), alt (opt, option), ctrl (control) or shift, in any order; a key
// is a character, f1–f12, or a name of keyNames.
func parseChord(chord string) (flatte.KeyEvent, error) {
	var ev flatte.KeyEvent
	parts := strings.Split(chord, "+")
	for _, p := range parts[:len(parts)-1] {
		mod, ok := modifierNamed(p)
		if !ok {
			return ev, fmt.Errorf("not a modifier: %q", p)
		}
		ev.Mod |= mod
	}
	last := strings.ToLower(parts[len(parts)-1])
	if n, ok := strings.CutPrefix(last, "f"); ok {
		if i, err := strconv.Atoi(n); err == nil && i >= 1 && i <= 12 {
			ev.Key = flatte.KeyF1 + flatte.Key(i-1)
			return ev, nil
		}
	}
	if r, ok := keyNames[last]; ok {
		ev.Key, ev.Rune = flatte.KeyCharacter, r
		return ev, nil
	}
	if k, ok := specialKeys[last]; ok {
		ev.Key = k
		return ev, nil
	}
	r, size := utf8.DecodeRuneInString(last)
	if size != len(last) || r == utf8.RuneError {
		return ev, fmt.Errorf("not a key: %q", parts[len(parts)-1])
	}
	ev.Key, ev.Rune = flatte.KeyCharacter, r
	return ev, nil
}

// modifierNamed is the modifier a chord's name for it is: cmd (super,
// meta), alt (opt, option), ctrl (control) or shift, in any case.
func modifierNamed(name string) (flatte.Mod, bool) {
	switch strings.ToLower(name) {
	case "cmd", "super", "meta":
		return flatte.ModSuper, true
	case "alt", "opt", "option":
		return flatte.ModAlt, true
	case "ctrl", "control":
		return flatte.ModCtrl, true
	case "shift":
		return flatte.ModShift, true
	}
	return 0, false
}

// keyNames are the characters a chord names (space, plus); specialKeys its
// other keys (f1–f12 are read by their number).
var (
	keyNames    = map[string]rune{"space": ' ', "plus": '+'}
	specialKeys = map[string]flatte.Key{
		"tab": flatte.KeyTab, "enter": flatte.KeyEnter, "return": flatte.KeyEnter,
		"escape": flatte.KeyEscape, "esc": flatte.KeyEscape,
		"backspace": flatte.KeyBackspace, "delete": flatte.KeyDelete, "del": flatte.KeyDelete,
		"up": flatte.KeyUp, "down": flatte.KeyDown, "left": flatte.KeyLeft, "right": flatte.KeyRight,
		"home": flatte.KeyHome, "end": flatte.KeyEnd, "pageup": flatte.KeyPageUp, "pagedown": flatte.KeyPageDown,
	}
)

// keyLabel is k as Penne writes it everywhere, a terminal too, and as macOS
// menus do: its modifiers (⌃⌥⇧⌘), then the key.
func keyLabel(k flatte.KeyEvent) string {
	var b strings.Builder
	for _, m := range []struct {
		mod   flatte.Mod
		glyph string
	}{{flatte.ModCtrl, "⌃"}, {flatte.ModAlt, "⌥"}, {flatte.ModShift, "⇧"}, {flatte.ModSuper, "⌘"}} {
		if k.Mod.Contains(m.mod) {
			b.WriteString(m.glyph)
		}
	}
	names := map[flatte.Key]string{
		flatte.KeyUp: "↑", flatte.KeyDown: "↓", flatte.KeyLeft: "←", flatte.KeyRight: "→",
		flatte.KeyEnter: "↩", flatte.KeyTab: "⇥", flatte.KeyEscape: "⎋", flatte.KeyBackspace: "⌫", flatte.KeyDelete: "⌦",
		flatte.KeyHome: "↖", flatte.KeyEnd: "↘", flatte.KeyPageUp: "⇞", flatte.KeyPageDown: "⇟",
	}
	switch {
	case k.Key == flatte.KeyCharacter && k.Rune == ' ':
		b.WriteString("Space")
	case k.Key == flatte.KeyCharacter:
		b.WriteRune(unicode.ToUpper(k.Rune))
	case k.Key >= flatte.KeyF1 && k.Key <= flatte.KeyF12:
		b.WriteString("F" + strconv.Itoa(int(k.Key-flatte.KeyF1)+1))
	case names[k.Key] != "":
		b.WriteString(names[k.Key])
	default:
		b.WriteString("?")
	}
	return b.String()
}
