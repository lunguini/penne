package app

import (
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
)

// textInput is the text field that has the keyboard, by its node's ID;
// nil when none has.
func (s *State) textInput() (string, *flatui.TextField) {
	switch {
	case s.language.open:
		return idLanguageQuery, &s.language.query
	case s.quick.open:
		return idQuickOpenQuery, &s.quick.query
	case s.branches.open:
		switch {
		case s.branches.busy != nil || s.branches.confirming != nil:
			return "", nil
		case s.branches.mode != "":
			return idBranchInput, &s.branches.input
		}
		return idBranchQuery, &s.branches.query
	case s.diffSymbolsOpen():
		return s.id(idDiffSymbolsQuery), &s.shownDiff().symbols.query
	case s.focused() == PaneTree && s.treeEdit != nil && !s.treeEdit.committing:
		return idTreeEditName, &s.treeEdit.name
	case s.focused() == PaneSessions && s.agents.renaming != "":
		return idAgentName, &s.agents.name
	case s.focused() == PaneEditor && s.settingsShown() && s.settings.field != "":
		return setPrefix + s.settings.field, s.settings.fieldOf(s.settings.field)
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
	if s.language.open || s.quick.open || s.branches.open || s.diffSymbolsOpen() {
		return nil // the filter of the branch panel while it asks for a name
	}
	switch id {
	case idTreeEditName:
		if s.treeEdit != nil && !s.treeEdit.committing {
			return &s.treeEdit.name
		}
	case idAgentName:
		if s.agents.renaming != "" {
			return &s.agents.name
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
	if key, ok := strings.CutPrefix(id, setPrefix); ok && s.settingsShown() {
		switch key {
		case keyShell, keyAgentCommand, keyTextSize, keyCodeSize, keyFont, keyCodeFont:
			return s.settings.fieldOf(key)
		}
	}
	return nil
}

// focusInput gives the field id the keyboard.
func (s *State) focusInput(id string, fx flatte.Effects[State]) {
	switch id {
	case idTreeEditName:
		s.focus.Select(int(PaneTree))
	case idAgentName:
		s.focus.Select(int(PaneSessions))
	case idFindQuery, idFindReplace:
		s.focus.Select(int(PaneEditor))
		s.find.focused, s.find.at = true, id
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
	before := f.Value
	used := f.Handle(id, ev, fx)
	if f.Value != before {
		s.inputChanged(id, fx)
	}
	return used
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

// inputPaste pastes text in the focused field.
func (s *State) inputPaste(text string, fx flatte.Effects[State]) bool {
	switch id, _ := s.textInput(); id {
	case idFindQuery, idFindReplace: // the first line
		text, _, _ = strings.Cut(strings.ReplaceAll(text, "\r", "\n"), "\n")
	case idAgentName:
		text = strings.Join(strings.Fields(text), " ")
	}
	return s.inputEvent(flatte.PasteEvent{Text: text}, fx)
}

// inputChanged follows a change of field id's text.
func (s *State) inputChanged(id string, fx flatte.Effects[State]) {
	switch id {
	case idLanguageQuery:
		s.language.rank()
	case idQuickOpenQuery:
		s.rerank(fx)
	case idBranchQuery:
		s.branches.cursor, s.branches.top = 0, 0
		s.branchClamp()
	case s.id(idDiffSymbolsQuery):
		s.shownDiff().symbols.rank()
	case idFindQuery:
		s.requestFind(true, fx) // incremental search
	}
}
