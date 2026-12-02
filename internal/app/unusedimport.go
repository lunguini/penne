package app

import (
	"regexp"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

// unusedImportProblem is the Go compiler's word for an unused import, as
// gopls publishes it: `"os" imported and not used`, or `"os" imported as
// o and not used`.
var unusedImportProblem = regexp.MustCompile(`^"([^"]+)" imported (?:as \S+ )?and not used$`)

// importSpecLine is a line that is one import spec and nothing more: an
// optional name (or . or _), the path, an optional line comment.
var importSpecLine = regexp.MustCompile(`^(?:import\s+)?(?:[\p{L}_][\p{L}\p{N}_]*\s+|[._]\s+)?"([^"]+)"\s*(?://.*)?$`)

// unusedImportFixes offers, for an unused import on the caret's line of
// a Go file, to remove it: gopls has no fix of its own for the compiler's
// "imported and not used" (only Organize Imports, for the whole file).
func (s *State) unusedImportFixes(f *openFile) []fixAction {
	if f.lang != "go" || !f.ready() {
		return nil
	}
	line := s.quickFix.caret.Line
	for _, d := range f.diagnostics.line(line) {
		m := unusedImportProblem.FindStringSubmatch(d.message)
		if m == nil {
			continue
		}
		from, to, ok := unusedImportRemoval(f.doc.Text(), d.line, m[1])
		if !ok {
			continue
		}
		return []fixAction{{title: `Remove unused import "` + m[1] + `"`, icon: layout.IconLightBulb, run: func(s *State, fx flatte.Effects[State]) {
			s.replaceInFile(f, []editor.Replacement{{From: from, To: to}}, fx)
			s.ensureVisible()
		}}}
	}
	return nil
}

// unusedImportRemoval is the text to delete to remove the import of path
// on line i: the spec's line, or the whole declaration when it was its
// only spec (a block left with one spec keeps its parentheses, as gofmt
// does). ok is false when the line is not that spec alone (two specs on
// a line, say): nothing is offered then.
func unusedImportRemoval(t buffer.Text, i int, path string) (from, to buffer.Pos, ok bool) {
	if i < 0 || i >= t.Lines() {
		return from, to, false
	}
	spec := strings.TrimSpace(t.Line(i))
	m := importSpecLine.FindStringSubmatch(spec)
	if m == nil || m[1] != path {
		return from, to, false
	}
	first, last := i, i
	if !strings.HasPrefix(spec, "import") { // in a block: find its parentheses
		openAt, closeAt := -1, -1
		for k := i - 1; k >= 0; k-- {
			l := strings.TrimSpace(t.Line(k))
			if l == "import (" {
				openAt = k
				break
			}
			if !blockLine(l) {
				return from, to, false
			}
		}
		for k := i + 1; k < t.Lines(); k++ {
			l := strings.TrimSpace(t.Line(k))
			if l == ")" {
				closeAt = k
				break
			}
			if !blockLine(l) {
				return from, to, false
			}
		}
		if openAt < 0 || closeAt < 0 {
			return from, to, false
		}
		specs := 0
		for k := openAt + 1; k < closeAt; k++ {
			if importSpecLine.MatchString(strings.TrimSpace(t.Line(k))) {
				specs++
			}
		}
		if specs == 1 {
			first, last = openAt, closeAt
		}
	}
	// A declaration of its own takes a blank line around it along, so no
	// two blank lines are left.
	if first != i || strings.HasPrefix(spec, "import") {
		if last+1 < t.Lines() && strings.TrimSpace(t.Line(last+1)) == "" && first > 0 && strings.TrimSpace(t.Line(first-1)) == "" {
			last++
		}
	}
	if last+1 < t.Lines() {
		return buffer.Pos{Line: first}, buffer.Pos{Line: last + 1}, true
	}
	if first == 0 {
		return buffer.Pos{}, buffer.Pos{Line: last, Col: len(t.Line(last))}, true
	}
	return buffer.Pos{Line: first - 1, Col: len(t.Line(first - 1))}, buffer.Pos{Line: last, Col: len(t.Line(last))}, true
}

// blockLine is a line an import block may hold: a spec, a comment or
// nothing.
func blockLine(l string) bool {
	return l == "" || strings.HasPrefix(l, "//") || importSpecLine.MatchString(l)
}
