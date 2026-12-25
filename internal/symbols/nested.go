package symbols

import (
	"strings"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/syntax"
)

// newStepsAt is newSteps for the language at pos: in a file that holds
// others (syntax.NestedIn), the tree is of the nested range around pos
// alone, with its places those of the whole file.
func newStepsAt(lang, source string, pos buffer.Pos) *steps {
	return newStepsIn(lang, source, pos, Lines{})
}

// newStepsIn is newStepsAt with l, the file's lines and nested ranges when
// the caller has them.
func newStepsIn(lang, source string, pos buffer.Pos, l Lines) *steps {
	if !syntax.Holds(lang) {
		return newSteps(lang, source)
	}
	l = l.of(lang, source)
	n, ok := l.Nested.At(pos)
	if !ok {
		return newSteps(lang, source)
	}
	return newNestedSteps(l.Lines, n)
}

func newNestedSteps(lines []string, n syntax.Nested) *steps {
	s := newSteps(n.Lang, syntax.Mask(lines, n))
	s.setLines(lines)
	return s
}

// nestedSteps is the steps of the nested range that holds r and more, when
// a file has one there.
func (st *Stepper) nestedSteps(r Span) *steps {
	n, ok := st.nested.At(r.From)
	if !ok || n.End.Less(r.To) || n.Start == r.From && n.End == r.To {
		return nil
	}
	if st.inner == nil {
		st.inner = map[syntax.Nested]*steps{}
	}
	s := st.inner[n]
	if s == nil {
		s = newNestedSteps(st.s.lines, n)
		st.inner[n] = s
	}
	return s
}

// inspectNested adds what lang's nested ranges hold to st: the
// definitions and fold ranges of each, and the elements around them.
func inspectNested(st *Structure, lang, source string, folds bool, tab int) {
	lines := strings.Split(source, "\n")
	found := syntax.NestedIn(lang, lines)
	for _, n := range found.Nested {
		if n.Lang == "" && (n.Expr || !folds) || n.Expr && (!folds || n.Start.Line == n.End.Line) {
			continue
		}
		mode := inspectSymbols
		switch {
		case n.Expr:
			mode = inspectInner
		case folds:
			mode = inspectFolds
		}
		in := inspect(n.Lang, syntax.Mask(lines, n), mode, tab)
		if !n.Expr { // an expression's names are not the file's definitions
			st.Symbols = append(st.Symbols, in.Symbols...)
		}
		st.Folds = append(st.Folds, in.Folds...)
	}
	if !folds {
		return
	}
	for _, e := range found.Elements {
		st.Folds = append(st.Folds, Fold{Start: e.Start, End: e.End})
	}
	st.Folds = append(st.Folds, regionsIn(lines, markupMarker)...)
	st.Folds = settled(st.Folds)
}
