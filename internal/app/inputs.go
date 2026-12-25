package app

import (
	"slices"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
)

// textInput is the text field that has the keyboard, by its node's ID;
// nil when none has.
func (s *State) textInput() (string, *flatui.TextField) {
	if o := s.shownOverlay(); o != nil && o.field != nil {
		return o.field(s)
	}
	for _, pf := range paneFields {
		if pf.pane != s.focused() || pf.typing == nil {
			continue
		}
		if id, f, claimed := pf.typing(s); claimed {
			return id, f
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
	if pf := paneFieldOf(id); pf != nil {
		return pf.at(s, id)
	}
	return nil
}

// focusInput gives the field id the keyboard.
func (s *State) focusInput(id string, fx flatte.Effects[State]) {
	if pf := paneFieldOf(id); pf != nil && (pf.ready == nil || pf.ready(s)) {
		s.focus.Select(int(pf.pane))
		if pf.focus != nil {
			pf.focus(s, id, fx)
		}
	}
}

// paneField is a text field (or a set of them) in a pane, as the keyboard
// and the pointer find it: adding one is an entry in paneFields.
type paneField struct {
	pane Pane
	owns func(id string) bool // the field IDs it is
	// typing is the field with the keyboard while pane has the focus;
	// claimed false: not this entry's (the next one is asked).
	typing func(s *State) (id string, f *flatui.TextField, claimed bool)
	// at is field id when it can take the keyboard, else nil.
	at func(s *State, id string) *flatui.TextField
	// ready reports whether focus can give it the keyboard (nil: always).
	ready func(s *State) bool
	// focus makes field id the pane's own (after the pane is focused).
	focus func(s *State, id string, fx flatte.Effects[State])
}

// paneFieldOf is the entry that owns field id, nil for none.
func paneFieldOf(id string) *paneField {
	for i := range paneFields {
		if paneFields[i].owns(id) {
			return &paneFields[i]
		}
	}
	return nil
}

// fieldIDs is an owns for the IDs ids.
func fieldIDs(ids ...string) func(string) bool {
	return func(id string) bool { return slices.Contains(ids, id) }
}

// paneFields are the panes' text fields; for one pane, those asked first
// for the keyboard come first. Set at initialisation, as overlayTable.
var paneFields []paneField

func init() {
	paneFields = []paneField{
		{
			pane: PaneTree, owns: fieldIDs(idTreeEditName),
			typing: func(s *State) (string, *flatui.TextField, bool) {
				if s.treeEdit != nil && !s.treeEdit.committing {
					return idTreeEditName, &s.treeEdit.name, true
				}
				return "", nil, false
			},
			at: func(s *State, _ string) *flatui.TextField {
				if s.treeEdit != nil && !s.treeEdit.committing {
					return &s.treeEdit.name
				}
				return nil
			},
		},
		{
			pane: PaneTree, owns: fieldIDs(idTreeFindQuery),
			typing: func(s *State) (string, *flatui.TextField, bool) {
				if s.treeFind.active {
					return idTreeFindQuery, &s.treeFind.query, true
				}
				return "", nil, false
			},
			at: func(s *State, _ string) *flatui.TextField {
				if s.treeFind.active {
					return &s.treeFind.query
				}
				return nil
			},
		},
		{
			pane: PaneSessions, owns: fieldIDs(idAgentName),
			typing: func(s *State) (string, *flatui.TextField, bool) {
				if s.agents.renaming != "" {
					return idAgentName, &s.agents.name, true
				}
				return "", nil, false
			},
			at: func(s *State, _ string) *flatui.TextField {
				if s.agents.renaming != "" {
					return &s.agents.name
				}
				return nil
			},
		},
		{
			pane: PaneOutline, owns: fieldIDs(idOutlineFilter),
			typing: func(s *State) (string, *flatui.TextField, bool) {
				if s.outline.filterFocused {
					return idOutlineFilter, &s.outline.filter, true
				}
				return "", nil, false
			},
			at: func(s *State, _ string) *flatui.TextField {
				if s.focused() == PaneOutline && s.outline.filterFocused {
					return &s.outline.filter
				}
				return nil
			},
			focus: func(s *State, _ string, _ flatte.Effects[State]) { s.outline.filterFocused = true },
		},
		{
			pane: PaneGitLog, owns: fieldIDs(idLogQuery, idLogPath, idLogFind),
			typing: func(s *State) (string, *flatui.TextField, bool) {
				if s.gitLog.field != "" {
					return s.gitLog.field, s.logField(s.gitLog.field), true
				}
				return "", nil, false
			},
			at:    func(s *State, id string) *flatui.TextField { return s.logField(id) },
			focus: func(s *State, id string, _ flatte.Effects[State]) { s.gitLog.field = id },
		},
		{
			pane: PaneSearch, owns: fieldIDs(idSearchQuery, idSearchReplace, idSearchInclude, idSearchExclude),
			typing: func(s *State) (string, *flatui.TextField, bool) {
				if s.search.field != "" {
					return s.search.field, s.search.fieldOf(s.search.field), true
				}
				return "", nil, false
			},
			at: func(s *State, id string) *flatui.TextField {
				if s.toolOn(toolSearch) {
					return s.search.fieldOf(id)
				}
				return nil
			},
			focus: func(s *State, id string, _ flatte.Effects[State]) {
				s.search.field = id
				s.search.replacing = s.search.replacing || id == idSearchReplace
			},
		},
		{
			pane: PaneEditor, owns: func(id string) bool { return strings.HasPrefix(id, setPrefix) },
			typing: func(s *State) (string, *flatui.TextField, bool) {
				if s.settingsShown() && s.settings.field != "" {
					return setPrefix + s.settings.field, s.settings.fieldOf(s.settings.field), true
				}
				return "", nil, false
			},
			at: func(s *State, id string) *flatui.TextField {
				switch key := strings.TrimPrefix(id, setPrefix); key {
				case keyShell, keyAgentCommand, keyTextSize, keyCodeSize, keyFont, keyCodeFont, keyTermFont, keyTermSize:
					if s.settingsShown() {
						return s.settings.fieldOf(key)
					}
				}
				return nil
			},
			focus: func(s *State, id string, fx flatte.Effects[State]) {
				if key := strings.TrimPrefix(id, setPrefix); s.settings.field != key {
					s.commitField(fx)
					s.settings.field = key
				}
			},
		},
		{
			pane: PaneTerminal, owns: isTermFindQuery,
			typing: func(s *State) (string, *flatui.TextField, bool) {
				tm := s.terms.current()
				if tm == nil || !tm.find.open {
					return "", nil, false
				}
				if tm.find.focusedControl() == idFindQuery {
					return s.termFindID(tm, idFindQuery), &tm.find.query, true
				}
				return "", nil, true
			},
			at: func(s *State, _ string) *flatui.TextField {
				if tm := s.terms.current(); tm != nil && tm.find.open {
					return &tm.find.query
				}
				return nil
			},
			ready: func(s *State) bool { return s.terms.current() != nil },
			focus: func(s *State, _ string, _ flatte.Effects[State]) {
				tm := s.terms.current()
				tm.find.focused, tm.find.at = true, idFindQuery
			},
		},
		{
			pane: PaneEditor, owns: fieldIDs(idFindQuery, idFindReplace),
			typing: func(s *State) (string, *flatui.TextField, bool) {
				if !s.findShown() || !s.find.focused {
					return "", nil, false
				}
				switch at := s.find.focusedControl(); at {
				case idFindQuery:
					return at, &s.find.query, true
				case idFindReplace:
					return at, &s.find.repl, true
				}
				return "", nil, true
			},
			at: func(s *State, id string) *flatui.TextField {
				switch {
				case !s.findShown():
					return nil
				case id == idFindReplace:
					return &s.find.repl
				}
				return &s.find.query
			},
			focus: func(s *State, id string, _ flatte.Effects[State]) { s.find.focused, s.find.at = true, id },
		},
	}
}

// inputEvent gives ev to the focused field; it reports whether there is one
// that used it.
func (s *State) inputEvent(ev flatte.Event, fx flatte.Effects[State]) bool {
	id, f := s.textInput()
	if f == nil {
		return false
	}
	if s.pasteAsked(id, ev, fx) {
		return true
	}
	return s.fieldEvent(id, f, ev, fx)
}

// pasteAsked asks for the clipboard when ev is a paste in the text input
// id: it lands where it was asked for (requestPaste), not where the
// keyboard is when the clipboard answers.
func (s *State) pasteAsked(id string, ev flatte.Event, fx flatte.Effects[State]) bool {
	switch e := ev.(type) {
	case flatte.KeyEvent:
		if flatui.EditCommand(e) != flatui.EditPaste {
			return false
		}
	case flatte.MenuEvent:
		if e.Target != id || e.ID != flatui.EditPaste {
			return false
		}
	default:
		return false
	}
	s.requestPaste(fx)
	return true
}

func (s *State) fieldEvent(id string, f *flatui.TextField, ev flatte.Event, fx flatte.Effects[State]) bool {
	before := f.Value
	used := f.Handle(id, ev, fx)
	if f.Value != before {
		s.inputChanged(id, fx)
	}
	return used
}

// areaEvent gives ev to the text area laid out with id (the commit message
// or a merge's hand-written result): its keys, pointer, pastes and menu
// choices are the area's own (Textarea.Handle), undoable.
func (s *State) areaEvent(id string, a *flatui.Textarea, ev flatte.Event, fx flatte.Effects[State]) bool {
	return s.pasteAsked(id, ev, fx) || a.Handle(id, ev, fx)
}

// textDrag gives the text input or area with the keyboard a selection drag
// that began in it: the hosts keep a drag's motion and release targeted at
// it wherever the pointer goes. A release, or a motion with no button down,
// also reaches it from elsewhere (so a drag ends however its release lands)
// but goes on to the rest of the app, which may be holding something too.
func (s *State) textDrag(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Action == flatte.MousePress || isWheel(m.Button) {
		return false
	}
	held := m.Action == flatte.MouseMotion && m.Button != flatte.MouseNone
	if id, f := s.textInput(); f != nil && (m.Target == id || !held) {
		return s.fieldEvent(id, f, m, fx) && held
	}
	if id, a := s.typingArea(); a != nil && (m.Target == id || !held) {
		return s.areaEvent(id, a, m, fx) && held
	}
	return false
}

// areaAt is the text area id is, while it is shown and nothing is over it.
func (s *State) areaAt(id string) *flatui.Textarea {
	if s.activeOverlay() != overlayNone {
		if at, a := s.typingArea(); at == id {
			return a
		}
		return nil
	}
	switch id {
	case idCommitMessage:
		if s.toolOn(toolCommit) {
			return &s.commit.msg
		}
	case idMergeEditText:
		if mv := s.shownMerge(); mv != nil && mv.editing {
			return &mv.edit
		}
	}
	return nil
}

// areaMenu runs a choice from a text area's context menu, giving it the
// keyboard; it reports whether e is one.
func (s *State) areaMenu(e flatte.MenuEvent, fx flatte.Effects[State]) bool {
	a := s.areaAt(e.Target)
	if a == nil {
		return false
	}
	switch e.Target {
	case idCommitMessage:
		s.focus.Select(int(PaneCommit))
		s.commit.typing = true
	case idMergeEditText:
		s.focus.Select(int(PaneEditor))
	}
	return s.areaEvent(e.Target, a, e, fx)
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
	case idMoverQuery:
		s.mover.rank()
	case idRefPickQuery:
		s.refPick.rank()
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
	case idLogFind:
		s.gitLog.tree.scroll = glide{}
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
