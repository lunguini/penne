package app

import (
	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
)

// Menu command IDs.
const (
	mGoToFile      = "file.goto"
	mOpen          = "file.open"
	mOpenFolder    = "file.openFolder"
	mAddFolder     = "file.addFolder"
	mSave          = "file.save"
	mSaveAll       = "file.saveAll"
	mUndo          = "edit.undo"
	mRedo          = "edit.redo"
	mCut           = "edit.cut"
	mCopy          = "edit.copy"
	mPaste         = "edit.paste"
	mSelectAll     = "edit.selectAll"
	mFind          = "edit.find"
	mReplace       = "edit.replace"
	mFindNext      = "edit.findNext"
	mFindPrev      = "edit.findPrev"
	mNextMatch     = "edit.addNext"
	mToggleFiles   = "view.files"
	mToggleAgents  = "view.agents"
	mToggleTerm    = "view.terminal"
	mLanguage      = "view.language"
	mSoftWrap      = "view.softWrap"
	mNewTerm       = "term.new"
	mClearTerm     = "term.clear"
	mNextTerm      = "term.next"
	mPrevTerm      = "term.prev"
	mCloseTerminal = "term.close"
	mCloseTab      = "file.closeTab"
	mSplit         = "view.split"
	mSplitDown     = "view.splitDown"
	mSplitLeft     = "view.splitLeft"
	mSplitUp       = "view.splitUp"
	mConnectClaude = "agents.connect"
	mSettings      = "file.settings"
	mNewAgent      = "agents.new"
	mDisconnect    = "agents.disconnect"
	mRenameAgent   = "agents.rename"
	mNextTab       = "view.nextTab"
	mPrevTab       = "view.prevTab"
	mShowChanges   = "review.changes"
	mChangedFiles  = "review.files"
	mSemanticDiff  = "review.semantic"
	mNextChange    = "review.next"
	mPrevChange    = "review.prev"
	mBranches      = "view.branches"
)

// altZ is ⌥Z, Soft Wrap's key.
var altZ = flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'z', Mod: flatte.ModAlt}

func cmdChord(r rune, extra ...flatte.Mod) flatte.KeyEvent {
	m := flatte.ModSuper
	for _, x := range extra {
		m |= x
	}
	return flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: r, Mod: m}
}

// softWrapItem is Soft Wrap, ticked while on, in the View menu and the
// editor's context menu.
func (s *State) softWrapItem() flatte.MenuItem {
	item := flatte.MenuItem{ID: mSoftWrap, Label: "Soft Wrap", Checked: s.settings.cfg.Editor.SoftWrap}
	if s.line > 0 {
		// ⌥Z, in a window only: there Option and a letter type a character
		// unless the menu takes the chord. A terminal's Alt+Z is a shell's
		// too, so there it is the editor's own key (editorKey).
		item.Keys = []flatte.KeyEvent{altZ}
	}
	return item
}

// Menus is the menu bar (a window's native one). Items carry ⌘ chords only:
// a terminal never sends ⌘, so no shortcut there is taken from a shell or
// a text field.
func Menus(s *State) []flatte.Menu {
	f := s.currentFile()
	editing := f.ready()
	item := func(id, label string, key flatte.KeyEvent) flatte.MenuItem {
		return flatte.MenuItem{ID: id, Label: label, Keys: []flatte.KeyEvent{key}}
	}
	sep := flatte.MenuItem{Separator: true}
	save := item(mSave, "Save", cmdChord('s'))
	save.Disabled = !editing || !f.doc.Dirty()
	saveAll := item(mSaveAll, "Save All", cmdChord('s', flatte.ModAlt))
	saveAll.Disabled = len(s.dirtyFiles()) == 0
	edit := func(id, label string, key flatte.KeyEvent) flatte.MenuItem {
		it := item(id, label, key)
		it.Disabled = !s.canEditMenu(id)
		return it
	}
	files := item(mToggleFiles, s.filesTitle(), cmdChord('b'))
	files.Checked = !s.hideTree
	agents := item(mToggleAgents, "Agents", cmdChord('b', flatte.ModAlt))
	agents.Checked = !s.hideSessions
	termItem := item(mToggleTerm, "Terminal", cmdChord('j'))
	termItem.Checked = s.terms.open
	language := item(mLanguage, "Language…", cmdChord('l', flatte.ModShift))
	language.Disabled = !f.ready()
	softWrap := s.softWrapItem()
	closeTab := item(mCloseTab, "Close Tab", cmdChord('w'))
	closeTab.Disabled = s.tabIndex(s.currentFile().path) < 0
	if s.focused() == PaneTerminal {
		closeTab.Disabled = len(s.terms.list) == 0
	}
	nextTab := item(mNextTab, "Next Tab", cmdChord(']', flatte.ModShift))
	nextTab.Disabled = len(s.activeTabs()) < 2
	prevTab := item(mPrevTab, "Previous Tab", cmdChord('[', flatte.ModShift))
	prevTab.Disabled = len(s.activeTabs()) < 2
	splits := s.splitItems(s.focused() == PaneTerminal)
	changes := item(mShowChanges, "Show Changes", cmdChord('d', flatte.ModShift))
	if s.shownDiff() != nil {
		changes.Label = "Show File"
	}
	nextChange := item(mNextChange, "Next Change", cmdChord(']', flatte.ModAlt))
	prevChange := item(mPrevChange, "Previous Change", cmdChord('[', flatte.ModAlt))
	nextChange.Disabled, prevChange.Disabled = s.shownDiff() == nil, s.shownDiff() == nil
	semanticDiff := "Text Diff"
	if s.diffText {
		semanticDiff = "Semantic Diff"
	}
	connect := flatte.MenuItem{ID: mConnectClaude, Label: "Connect Claude Code…", Disabled: s.agents.url == ""}
	agentItems := []flatte.MenuItem{connect}
	switch {
	case s.agents.outdated:
		agentItems[0].Label = "Update Claude Code Connection…"
		agentItems = append(agentItems, flatte.MenuItem{ID: mDisconnect, Label: "Disconnect Claude Code"})
	case s.agents.installed:
		agentItems[0].Label = "Disconnect Claude Code"
	}
	rename := flatte.MenuItem{ID: mRenameAgent, Label: "Rename Session…", Disabled: s.currentSession() == nil}
	noTerm := len(s.terms.list) == 0
	closeTerm := flatte.MenuItem{ID: mCloseTerminal, Label: "Close Terminal", Disabled: noTerm}
	clear := item(mClearTerm, "Clear", cmdChord('k'))
	clear.Disabled = noTerm
	next := item(mNextTerm, "Next Terminal", cmdChord(']'))
	next.Disabled = len(s.terms.list) < 2
	prev := item(mPrevTerm, "Previous Terminal", cmdChord('['))
	prev.Disabled = len(s.terms.list) < 2
	branches := flatte.MenuItem{ID: mBranches, Label: "Branches…", Disabled: s.branches.info.Top == ""}
	return []flatte.Menu{
		{Title: "File", Items: []flatte.MenuItem{
			item(mOpen, "Open…", cmdChord('o')),
			item(mOpenFolder, "Open Folder…", cmdChord('o', flatte.ModShift)),
			{ID: mAddFolder, Label: "Add Folder to Projects…"},
			sep,
			item(mGoToFile, "Go to File…", cmdChord('p')),
			sep, save, saveAll,
			sep, item(mSettings, "Settings…", cmdChord(',')),
			sep, closeTab,
		}},
		{Title: "Edit", Items: []flatte.MenuItem{
			edit(mUndo, "Undo", cmdChord('z')),
			edit(mRedo, "Redo", cmdChord('z', flatte.ModShift)), sep,
			edit(mCut, "Cut", cmdChord('x')),
			edit(mCopy, "Copy", cmdChord('c')),
			edit(mPaste, "Paste", cmdChord('v')),
			edit(mSelectAll, "Select All", cmdChord('a')),
			sep,
			edit(mFind, "Find…", cmdChord('f')),
			edit(mReplace, "Replace…", cmdChord('f', flatte.ModAlt)),
			edit(mFindNext, "Find Next", cmdChord('g')),
			edit(mFindPrev, "Find Previous", cmdChord('g', flatte.ModShift)),
			sep,
			edit(mNextMatch, "Add Next Occurrence", cmdChord('d')),
		}},
		{Title: "View", Items: append([]flatte.MenuItem{files, agents, termItem, sep, language, softWrap, branches, sep, nextTab, prevTab, sep}, splits...)},
		{Title: "Review", Items: []flatte.MenuItem{item(mChangedFiles, "Changed Files", cmdChord('d', flatte.ModShift, flatte.ModAlt)), changes, sep, {ID: mSemanticDiff, Label: semanticDiff, Disabled: s.shownDiff() == nil}, sep, nextChange, prevChange}},
		{Title: "Agents", Items: append([]flatte.MenuItem{item(mNewAgent, "New Agent Session", cmdChord('n', flatte.ModAlt)), rename, sep}, agentItems...)},
		{Title: "Terminal", Items: []flatte.MenuItem{
			item(mNewTerm, "New Terminal", cmdChord('t')),
			closeTerm, sep, clear, sep, next, prev,
		}},
	}
}

// splitItems are the ways to split the terminal or the editor.
func (s *State) splitItems(term bool) []flatte.MenuItem {
	return s.splitItemsAt(s.currentFile().path, term)
}

func (s *State) splitItemsAt(path string, term bool) []flatte.MenuItem {
	what, off := "Editor", path == "" || s.filePaneCount() >= maxPanes
	if term {
		what, off = "Terminal", len(s.terminalOnlyPanes()) >= maxTermPanes
	}
	return []flatte.MenuItem{
		{ID: mSplit, Label: "Split " + what + " Right", Keys: []flatte.KeyEvent{cmdChord('\\')}, Disabled: off},
		{ID: mSplitDown, Label: "Split " + what + " Down", Keys: []flatte.KeyEvent{cmdChord('\\', flatte.ModShift)}, Disabled: off},
		{ID: mSplitLeft, Label: "Split " + what + " Left", Disabled: off},
		{ID: mSplitUp, Label: "Split " + what + " Up", Disabled: off},
	}
}

var fieldMenuCommands = map[string]string{
	mUndo: flatui.EditUndo, mRedo: flatui.EditRedo, mCut: flatui.EditCut,
	mCopy: flatui.EditCopy, mPaste: flatui.EditPaste, mSelectAll: flatui.EditSelectAll,
}

// canEditMenu reports whether the command has a target that can use it.
func (s *State) canEditMenu(id string) bool {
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
		return tm != nil && (id == mCopy && !tm.sel.Empty() || id == mPaste && !tm.exited)
	}
	if s.focused() != PaneEditor || !s.currentFile().ready() {
		return false
	}
	switch id {
	case mUndo:
		return s.currentFile().doc.CanUndo()
	case mRedo:
		return s.currentFile().doc.CanRedo()
	}
	return true
}

func (s *State) editMenu(id string, fx flatte.Effects[State]) {
	if !s.canEditMenu(id) {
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
	case mFind, mReplace:
		s.openFind(id == mReplace, fx)
	case mFindNext:
		s.stepMatch(1)
	case mFindPrev:
		s.stepMatch(-1)
	case mNextMatch:
		s.currentFile().doc.SelectNextMatch()
		s.ensureVisible()
	}
}

// menu runs a menu choice (from the bar, a toolbar button, or a shortcut).
func (s *State) menu(id string, fx flatte.Effects[State]) {
	s.notice = ""
	switch id {
	case mGoToFile:
		if s.activeOverlay() == overlayQuick {
			s.quick.move(1)
		} else {
			s.openQuick()
		}
	case mSave:
		s.save(fx)
	case mFind:
		if s.settingsShown() { // the settings' search
			s.focusSettingsSearch(fx)
			return
		}
		s.editMenu(id, fx)
	case mUndo, mRedo, mCut, mCopy, mPaste, mSelectAll, mReplace, mFindNext, mFindPrev, mNextMatch:
		s.editMenu(id, fx)
	case mLanguage:
		s.openLanguage()
	case mSoftWrap:
		s.toggleSoftWrap(fx)
	case mOpen:
		s.openDialog(false, fx)
	case mOpenFolder:
		s.openDialog(true, fx)
	case mAddFolder:
		s.addFolderDialog(fx)
	case mCloseTab: // ⌘W: the terminal when it has focus, else the tab
		if s.focused() == PaneTerminal {
			s.requestCloseTerminal(s.terms.cur, fx)
		} else {
			s.requestCloseTab(s.tabIndex(s.currentFile().path), fx)
		}
	case mSettings:
		s.openSettings(fx)
	case mNewAgent:
		s.newAgentSession(fx)
	case mRenameAgent:
		if sess := s.currentSession(); sess != nil {
			s.renameSession(sess)
		}
	case mDisconnect:
		s.disconnectClaude(fx)
	case mConnectClaude:
		if s.agents.installed && !s.agents.outdated {
			s.disconnectClaude(fx)
		} else {
			s.connectClaude(fx)
		}
	case mCopyPath:
		if p := s.copyPath(s.currentFile().path); p != "" {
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
	case mChangedFiles:
		s.openChanges(s.project(), "", fx)
	case mNextChange:
		s.stepChange(1)
	case mPrevChange:
		s.stepChange(-1)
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
	case mToggleFiles:
		s.hideTree = !s.hideTree
		s.leaveHidden()
	case mToggleAgents:
		s.hideSessions = !s.hideSessions
		s.leaveHidden()
	case mToggleTerm:
		s.toggleTerminal(fx)
	case mNewTerm:
		s.terms.open = true
		s.newTerminal(fx)
		s.focus.Select(int(PaneTerminal))
	case mCloseTerminal:
		s.requestCloseTerminal(s.terms.cur, fx)
	case mClearTerm, mNextTerm, mPrevTerm:
		r := map[string]rune{mClearTerm: 'k', mNextTerm: ']', mPrevTerm: '['}[id]
		s.terminalKey(cmdChord(r), fx)
	}
}

// visible reports whether pane p is shown.
func (s *State) visible(p Pane) bool {
	switch p {
	case PaneTree:
		return !s.hideTree
	case PaneSessions:
		return !s.hideSessions && s.wide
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
