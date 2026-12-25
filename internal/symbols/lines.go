package symbols

import (
	"strings"

	"github.com/lunguini/penne/internal/syntax"
)

// Lines is a file's lines with its nested ranges (syntax.NestedIn): what the
// questions on a script take from a reader that has them (a Resolver that
// read the file), so that it is not split nor scanned again for each. None,
// and both are made here.
type Lines struct {
	Lines  []string
	Nested syntax.Structure
}

// ReadLines is source split and scanned.
func ReadLines(lang, source string) Lines {
	lines := strings.Split(source, "\n")
	return Lines{Lines: lines, Nested: syntax.NestedIn(lang, lines)}
}

// of is l, or the file's own when l is none.
func (l Lines) of(lang, source string) Lines {
	if l.Lines == nil {
		return ReadLines(lang, source)
	}
	return l
}
