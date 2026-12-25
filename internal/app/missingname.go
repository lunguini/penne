package app

import (
	"regexp"
	"slices"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/modules"
)

// missingName is TypeScript's word for a name that nothing declares: in a
// script, and in a component's template, whose names are its instance's.
var missingName = regexp.MustCompile(`^(?:Cannot find name|Property) '([\w$]+)'(?:\.| does not exist on type)`)

// missingCodes are the numbers of those problems, the second of each pair
// with a guess at the name meant.
var missingCodes = []string{"2304", "2552", "2339", "2551"}

// missingFixes offers to declare, in the <script setup> of f, a component,
// the name at the caret's problem that the server says is missing. The
// files are read by what comes back, off the loop.
func (s *State) missingFixes(f *openFile) func() []fixAction {
	none := func() []fixAction { return nil }
	if f.lang != langVue {
		return none
	}
	caret := s.quickFix.caret
	var name string
	var at buffer.Pos
	for _, d := range f.diagnostics.line(caret.Line) {
		m := missingName.FindStringSubmatch(d.message)
		if m == nil || !slices.Contains(missingCodes, d.code) {
			continue
		}
		on := caret.Col >= d.from && caret.Col <= d.to
		if name == "" || on {
			name, at = m[1], buffer.Pos{Line: d.line, Col: d.from}
		}
		if on {
			break
		}
	}
	if name == "" {
		return none
	}
	if on, ok := f.diagnostics.at(caret.Line, caret.Col); ok && on.from != at.Col && f.diagnostics.covers(caret.Line, caret.Col) {
		return none // the caret is at another problem
	}
	ask, unit := s.scriptAsk(f, at), s.indentOf(f)
	if ask == nil {
		return none
	}
	return func() []fixAction {
		m, ok := ask.r.Missing(ask.file, at, unit)
		if !ok || m.Name != name {
			return nil
		}
		title := "Create ref " + name
		if m.Function {
			title = "Create function " + name
		}
		return []fixAction{{title: title, icon: layout.IconLightBulb, after: true, run: func(s *State, fx flatte.Effects[State]) {
			s.declareMissing(f, m, fx)
		}}}
	}
}

// declareMissing adds m to f and puts the caret where it is to be written.
func (s *State) declareMissing(f *openFile, m modules.Missing, fx flatte.Effects[State]) {
	reps := make([]editor.Replacement, len(m.Edits))
	for i, e := range m.Edits {
		reps[i] = editor.Replacement{From: e.At, To: e.At, Text: e.Text}
	}
	s.replaceInFile(f, reps, fx)
	if _, _, _, seen := s.paneView(s.pane).positionPoint(m.Caret, false); !seen {
		s.settlePlace() // the edit is no navigation; going to it is
		s.openAt(place{path: f.path, line: m.Caret.Line + 1, col: m.Caret.Col + 1}, fx)
		return
	}
	s.viewForFile(f).SetCursor(m.Caret, false)
	s.ensureVisible()
}
