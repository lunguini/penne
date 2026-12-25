package symbols

import (
	"bytes"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/syntax"
)

// foldText is a file's lines as folding reads them: how far each is
// indented, and which are only comment.
type foldText struct {
	source   []byte
	starts   []int // of each line
	tab      int
	comments map[int]bool
	parts    map[int]int // by the line a statement starts on, that of its next part (else, catch)
	partOf   map[int]int // the other way round
}

func newFoldText(source []byte, tab int) *foldText {
	return &foldText{source: source, starts: lineStarts(source), tab: max(tab, 1), comments: map[int]bool{}, parts: map[int]int{}, partOf: map[int]int{}}
}

func (t *foldText) comment(start, end int) {
	for i := start; i <= end; i++ {
		t.comments[i] = true
	}
}

// part notes that a statement on line start goes on with another part on
// line at, when that is as far in: one further in is written as a part of
// the line above.
func (t *foldText) part(start, at int) {
	if t.indent(start) != t.indent(at) {
		return
	}
	if old, ok := t.parts[start]; !ok || at < old {
		t.parts[start] = at
	}
	if old, ok := t.partOf[at]; !ok || start < old {
		t.partOf[at] = start
	}
}

// branches is folds with those of a statement's part ending before the next.
func (t *foldText) branches(folds []Fold) []Fold {
	if len(t.parts) == 0 {
		return folds
	}
	for i, f := range folds {
		at, ok := t.parts[f.Start]
		if !ok || f.End < at {
			at = f.End
			if start, ok := t.partOf[at]; !ok || start > f.Start {
				continue
			}
		}
		folds[i] = t.trimmed(Fold{Start: f.Start, End: at - 1}, false)
	}
	return folds
}

// line is line i's text, without its break.
func (t *foldText) line(i int) []byte {
	end := len(t.source)
	if i+1 < len(t.starts) {
		end = t.starts[i+1] - 1
	}
	return t.source[t.starts[i]:end]
}

// indent is the columns before line i's text, -1 for a blank line.
func (t *foldText) indent(i int) int {
	col := 0
	for _, b := range t.line(i) {
		switch b {
		case ' ':
			col++
		case '\t':
			col += t.tab - col%t.tab
		case '\r', '\f', '\v':
		default:
			return col
		}
	}
	return -1
}

// trimmed is f without the blank lines at its end and the comments there
// that stand outside it, which grammars may count in. In an offside
// language a comment indented as f's text is goes with it, where the
// grammar ends f before.
func (t *foldText) trimmed(f Fold, offside bool) Fold {
	own := t.indent(f.Start)
	for f.End > f.Start {
		if in := t.indent(f.End); in >= 0 && (in > own || !t.comments[f.End]) {
			break
		}
		f.End--
	}
	if !offside {
		return f
	}
	for i := f.End + 1; i < len(t.starts); i++ {
		in := t.indent(i)
		if in >= 0 && (!t.comments[i] || in <= own) {
			break
		}
		if in >= 0 {
			f.End = i
		}
	}
	return f
}

// indented is the ranges the indentation shows: a line and the deeper ones
// after it, up to the next that is not. That line, which often closes the
// block, stays visible. A comment neither starts a range nor ends one; the
// blank lines before the line that ends one go with it, but not in an
// offside language.
func (t *foldText) indented(offside bool) []Fold {
	type open struct{ line, indent, last int }
	var folds []Fold
	var stack []open
	closeTo := func(indent int) {
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if len(stack) > 0 {
				p := &stack[len(stack)-1]
				p.last = max(p.last, top.last)
			}
			if top.last > top.line {
				folds = append(folds, Fold{Start: top.line, End: top.last})
			}
		}
	}
	for i := range t.starts {
		in := t.indent(i)
		switch {
		case in < 0:
		case t.comments[i]: // it is of the innermost range it is deeper than
			for j := len(stack) - 1; j >= 0; j-- {
				if stack[j].indent < in {
					stack[j].last = i
					break
				}
			}
		default:
			closeTo(in)
			stack = append(stack, open{i, in, i})
		}
	}
	closeTo(0)
	if offside {
		return folds
	}
	text := len(t.starts) // the first line with text after the one looked at
	after := map[int]int{}
	for i := len(t.starts) - 1; i >= 0; i-- {
		if t.indent(i) >= 0 {
			if text < len(t.starts) && text > i+1 {
				after[i] = text - 1
			}
			text = i
		}
	}
	for i, f := range folds {
		if end, ok := after[f.End]; ok {
			folds[i].End = end
		}
	}
	return folds
}

// indentFolds is what folds in source without a tree of it: by its
// indentation, its runs of line comments and its regions.
func indentFolds(lang string, source []byte, tab int) []Fold {
	t := newFoldText(source, tab)
	var folds, comments, marks []Fold
	var markText []string
	prefix, _ := syntax.LineComment(lang)
	from, to, block := syntax.BlockComment(lang)
	in := false // in a block comment
	start := 0
	for i := range t.starts {
		line := bytes.TrimSpace(t.line(i))
		if !in && (prefix != "" && bytes.HasPrefix(line, []byte(prefix)) || bytes.HasPrefix(line, []byte("#"))) {
			text := string(line)
			switch {
			case regionMarker.MatchString(text):
				marks, markText = append(marks, Fold{Start: i, End: i}), append(markText, text)
				t.comment(i, i)
			case prefix != "" && strings.HasPrefix(text, prefix):
				comments = append(comments, Fold{Start: i, End: i})
				t.comment(i, i)
			}
			continue
		}
		if !in && block && bytes.HasPrefix(line, []byte(from)) {
			in, start, line = true, i, line[len(from):]
		}
		if in {
			if at := bytes.Index(line, []byte(to)); at >= 0 {
				in = false
				if len(bytes.TrimSpace(line[at+len(to):])) == 0 {
					t.comment(start, i)
					folds = append(folds, Fold{Start: start, End: i})
				}
			}
		}
	}
	commentRuns(comments, func(start, end int) { folds = append(folds, Fold{Start: start, End: end}) })
	folds = append(folds, pairRegions(marks, markText)...)
	return settled(slices.DeleteFunc(append(folds, t.indented(syntax.Offside(lang))...), func(f Fold) bool { return f.End <= f.Start }))
}
