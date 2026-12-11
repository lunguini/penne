package app

import (
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
)

type overlay int

const (
	overlayNone overlay = iota
	overlayQuick
	overlayLanguage
	overlayBranches
	overlaySymbols
	overlayFont
	overlayDiffOverflow
	overlayFindWin
	overlayNavigation
	overlayRenamePreview
	overlayPrompt        // a one-line prompt: Rename
	overlayHierarchy     // a call or type hierarchy (hierarchy.go)
	overlayCommitHistory // the Commit pane's recent messages (commit.go)
	overlaySwitcher      // the workspace switcher (workspaceswitch.go)
	overlayCrumbs        // a breadcrumb's sibling list (crumbs.go)
)

func (s *State) activeOverlay() overlay {
	if dv := s.shownDiff(); dv != nil && dv.diffOverflow {
		return overlayDiffOverflow
	}
	switch {
	case s.diffSymbolsOpen():
		return overlaySymbols
	case s.branches.open:
		return overlayBranches
	case s.switcher.open:
		return overlaySwitcher
	case s.language.open:
		return overlayLanguage
	case s.settings.fontPick.key != "" && s.settingsShown():
		return overlayFont
	case s.quick.open:
		return overlayQuick
	case s.findWin.open:
		return overlayFindWin
	case s.navigation != nil:
		return overlayNavigation
	case s.renamePreview != nil && s.renamePreview.open:
		return overlayRenamePreview
	case s.prompt.open:
		return overlayPrompt
	case s.hierarchy != nil:
		return overlayHierarchy
	case s.commit.histOpen:
		return overlayCommitHistory
	case s.crumbs.open:
		return overlayCrumbs
	}
	return overlayNone
}

func (s *State) closeOverlay() {
	switch s.activeOverlay() {
	case overlayQuick:
		s.closeQuick()
	case overlayFindWin:
		s.closeFindWindow()
	case overlayLanguage:
		s.closeLanguage()
	case overlayBranches:
		s.closeBranches()
	case overlaySwitcher:
		s.closeSwitcher()
	case overlaySymbols:
		s.closeDiffSymbols(s.shownDiff())
	case overlayFont:
		s.closeFontPicker()
	case overlayDiffOverflow:
		if dv := s.shownDiff(); dv != nil {
			dv.diffOverflow = false
		}
	case overlayNavigation:
		s.closeNavigation()
	case overlayRenamePreview:
		s.closeRenamePreview()
	case overlayPrompt:
		s.closePrompt()
	case overlayHierarchy:
		s.closeHierarchy()
	case overlayCommitHistory:
		s.commit.histOpen = false
	case overlayCrumbs:
		s.closeCrumbs()
	}
}

// textInput is the text field that has the keyboard, by its node's ID;
// nil when none has.
func (s *State) textInput() (string, *flatui.TextField) {
	switch s.activeOverlay() {
	case overlayLanguage:
		return idLanguageQuery, &s.language.query
	case overlayQuick:
		return idQuickOpenQuery, &s.quick.query
	case overlayFindWin:
		sr := &s.findWin.search
		return s.sid(sr, sr.field), sr.fieldOf(sr.field)
	case overlayFont:
		return idFontQuery, &s.settings.fontPick.query
	case overlayBranches:
		switch {
		case s.branches.busy != nil || s.branches.confirming != nil:
			return "", nil
		case s.branches.mode != "":
			return idBranchInput, &s.branches.input
		}
		return idBranchQuery, &s.branches.query
	case overlaySymbols:
		return s.id(idDiffSymbolsQuery), &s.shownDiff().symbols.query
	case overlayPrompt:
		return idPromptField, &s.prompt.query
	case overlaySwitcher:
		return idSpaceQuery, &s.switcher.query
	}
	switch {
	case s.focused() == PaneTree && s.treeEdit != nil && !s.treeEdit.committing:
		return idTreeEditName, &s.treeEdit.name
	case s.focused() == PaneTree && s.treeFind.active:
		return idTreeFindQuery, &s.treeFind.query
	case s.focused() == PaneSessions && s.agents.renaming != "":
		return idAgentName, &s.agents.name
	case s.focused() == PaneOutline && s.outline.filterFocused:
		return idOutlineFilter, &s.outline.filter
	case s.focused() == PaneGitLog && s.gitLog.field != "":
		return s.gitLog.field, s.logField(s.gitLog.field)
	case s.focused() == PaneSearch && s.search.field != "":
		return s.search.field, s.search.fieldOf(s.search.field)
	case s.focused() == PaneEditor && s.settingsShown() && s.settings.field != "":
		return setPrefix + s.settings.field, s.settings.fieldOf(s.settings.field)
	case s.focused() == PaneTerminal && s.terms.current() != nil && s.terms.current().find.open:
		if tm := s.terms.current(); tm.find.focusedControl() == idFindQuery {
			return s.termFindID(tm, idFindQuery), &tm.find.query
		}
	case s.focused() == PaneEditor && s.findShown() && s.find.focused:
		switch at := s.find.focusedControl(); at {
		case idFindQuery:
			return at, &s.find.query
		case idFindReplace:
			return at, &s.find.repl
		}
	}
	return "", nil
}

// inputAt is the text field id is, nil when it is none or something is over
// it.
func (s *State) inputAt(id string) *flatui.TextField {
	if at, f := s.textInput(); f != nil && at == id {
		return f
	}
	if s.activeOverlay() != overlayNone {
		return nil // the filter of the branch panel while it asks for a name
	}
	return s.paneInputAt(id)
}

func (s *State) paneInputAt(id string) *flatui.TextField {
	switch id {
	case idTreeFindQuery:
		if s.treeFind.active {
			return &s.treeFind.query
		}
	case idTreeEditName:
		if s.treeEdit != nil && !s.treeEdit.committing {
			return &s.treeEdit.name
		}
	case idAgentName:
		if s.agents.renaming != "" {
			return &s.agents.name
		}
	case idOutlineFilter:
		if s.focused() == PaneOutline && s.outline.filterFocused {
			return &s.outline.filter
		}
	case idLogQuery, idLogPath:
		return s.logField(id)
	case idSearchQuery, idSearchReplace, idSearchInclude, idSearchExclude:
		if s.toolOn(toolSearch) {
			return s.search.fieldOf(id)
		}
	case idFindQuery, idFindReplace:
		if !s.findShown() {
			return nil
		}
		if id == idFindReplace {
			return &s.find.repl
		}
		return &s.find.query
	}
	if isTermFindQuery(id) {
		if tm := s.terms.current(); tm != nil && tm.find.open {
			return &tm.find.query
		}
	}
	if key, ok := strings.CutPrefix(id, setPrefix); ok && s.settingsShown() {
		switch key {
		case keyShell, keyAgentCommand, keyTextSize, keyCodeSize, keyFont, keyCodeFont, keyTermFont, keyTermSize:
			return s.settings.fieldOf(key)
		}
	}
	return nil
}

// focusInput gives the field id the keyboard.
func (s *State) focusInput(id string, fx flatte.Effects[State]) {
	switch id {
	case idTreeFindQuery:
		s.focus.Select(int(PaneTree))
	case idTreeEditName:
		s.focus.Select(int(PaneTree))
	case idAgentName:
		s.focus.Select(int(PaneSessions))
	case idOutlineFilter:
		s.focus.Select(int(PaneOutline))
		s.outline.filterFocused = true
	case idSearchQuery, idSearchReplace, idSearchInclude, idSearchExclude:
		s.focus.Select(int(PaneSearch))
		s.search.field = id
		s.search.replacing = s.search.replacing || id == idSearchReplace
	case idFindQuery, idFindReplace:
		s.focus.Select(int(PaneEditor))
		s.find.focused, s.find.at = true, id
	case idLogQuery, idLogPath:
		s.focus.Select(int(PaneGitLog))
		s.gitLog.field = id
	}
	if isTermFindQuery(id) {
		if tm := s.terms.current(); tm != nil {
			s.focus.Select(int(PaneTerminal))
			tm.find.focused, tm.find.at = true, idFindQuery
		}
	}
	if key, ok := strings.CutPrefix(id, setPrefix); ok {
		s.focus.Select(int(PaneEditor))
		if s.settings.field != key {
			s.commitField(fx)
			s.settings.field = key
		}
	}
}

// inputEvent gives ev to the focused field; it reports whether there is one
// that used it.
func (s *State) inputEvent(ev flatte.Event, fx flatte.Effects[State]) bool {
	id, f := s.textInput()
	if f == nil {
		return false
	}
	switch e := ev.(type) {
	case flatte.KeyEvent:
		if flatui.EditCommand(e) == flatui.EditPaste {
			s.requestPaste(fx)
			return true
		}
	case flatte.MenuEvent:
		if e.Target == id && e.ID == flatui.EditPaste {
			s.requestPaste(fx)
			return true
		}
	}
	return s.fieldEvent(id, f, ev, fx)
}

func (s *State) fieldEvent(id string, f *flatui.TextField, ev flatte.Event, fx flatte.Effects[State]) bool {
	before := f.Value
	used := f.Handle(id, ev, fx)
	if m, ok := ev.(flatte.MouseEvent); ok && used && m.Action == flatte.MousePress && m.HasCaret && !m.Clear {
		s.fieldDrag = f
	}
	if f.Value != before {
		s.inputChanged(id, fx)
	}
	return used
}

// dragField keeps a selection drag with the field through release.
func (s *State) dragField(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	f := s.fieldDrag
	if f == nil {
		return false
	}
	leftRelease := m.Action == flatte.MouseRelease && (m.Button == flatte.MouseLeft || m.Button == flatte.MouseNone)
	if leftRelease || m.Action == flatte.MouseMotion && m.Button == flatte.MouseNone {
		// Cell hosts can release outside the field, without a caret.
		f.HandleMouse(m.Target, flatte.MouseEvent{
			Target: m.Target, Action: flatte.MouseRelease, Button: flatte.MouseLeft, HasCaret: true,
		})
		s.fieldDrag = nil
		return true
	}
	if m.Action == flatte.MouseMotion {
		if _, focused := s.textInput(); focused == f {
			s.inputEvent(m, fx)
		}
		return true
	}
	return false
}

// inputMenu runs a choice from a field's context menu; it reports whether e
// is one.
func (s *State) inputMenu(e flatte.MenuEvent, fx flatte.Effects[State]) bool {
	if s.inputAt(e.Target) == nil {
		return false
	}
	s.focusInput(e.Target, fx)
	return s.inputEvent(e, fx)
}

// inputCommand runs a clipboard or undo chord in the focused field, before
// anything else takes the key.
func (s *State) inputCommand(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	return flatui.EditCommand(k) != "" && s.inputEvent(k, fx)
}

func (s *State) pasteField(id string, f *flatui.TextField, text string, fx flatte.Effects[State]) {
	switch {
	case id == idFindQuery || id == idFindReplace || isTermFindQuery(id): // the first line
		text, _, _ = strings.Cut(strings.ReplaceAll(text, "\r", "\n"), "\n")
	case id == idAgentName:
		text = strings.Join(strings.Fields(text), " ")
	}
	s.fieldEvent(id, f, flatte.PasteEvent{Text: text}, fx)
}

// inputChanged follows a change of field id's text.
func (s *State) inputChanged(id string, fx flatte.Effects[State]) {
	if tm := s.terms.current(); tm != nil && isTermFindQuery(id) {
		s.termSearch(tm, true, fx) // incremental search
		return
	}
	switch id {
	case idLanguageQuery:
		s.language.rank()
	case idFontQuery:
		s.settings.fontPick.rank(s.settings.fonts.families)
	case idQuickOpenQuery:
		s.quick.acceptWhenReady = false
		if s.quick.preview != nil && s.quick.symbolMode() != quickFileSymbols {
			s.restoreQuickPreview()
			s.quick.preview = nil
		}
		s.rerank(fx)
	case idBranchQuery:
		s.branches.cursor, s.branches.top = 0, 0
		s.branchClamp()
	case s.id(idDiffSymbolsQuery):
		s.shownDiff().symbols.rank()
	case idFindQuery:
		s.requestFind(true, fx) // incremental search
	case idLogQuery, idLogPath:
		s.logTyped(fx)
	case idOutlineFilter:
		s.outline.scroll = glide{}
		s.outline.selected, s.outline.caret = "", ""
	case idTreeFindQuery:
		if s.treeFind.query.Value == "" {
			s.endTreeFind()
		} else {
			s.refreshTreeFind(fx)
		}
	}
}
