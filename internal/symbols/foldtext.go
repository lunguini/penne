package symbols

import (
	"bytes"

	"github.com/lunguini/penne/internal/syntax"
)

// foldText is a file's lines as folding reads them: how far each is
// indented, and which are only comment.
type foldText struct {
	source   []byte
	starts   []int // of each line
	tab      int
	remark   string // what starts a line comment, "" when that is not known
	comments map[int]bool
	literal  map[int]bool // the lines of a string after its first
	broken   bool         // the tree has errors
	parts    map[int]int  // by the line a statement starts on, that of its next part (else, catch)
	partOf   map[int]int  // the other way round
}

func newFoldText(lang string, source []byte, tab int) *foldText {
	remark, _ := syntax.LineComment(lang)
	return &foldText{source: source, starts: lineStarts(source), tab: max(tab, 1), remark: remark, comments: map[int]bool{}, literal: map[int]bool{}, parts: map[int]int{}, partOf: map[int]int{}}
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

// runsOn reports a block comment on lines start to end in which another
// starts a line: the first was never closed, and took in what follows it.
func (t *foldText) runsOn(start, end int, text string) bool {
	if lineComment(text) {
		return false
	}
	for i := start + 1; i <= end; i++ {
		if bytes.HasPrefix(bytes.TrimSpace(t.line(i)), []byte(text[:2])) {
			return true
		}
	}
	return false
}

// quote notes a string on lines start to end, unless its text is less far
// in than it: that one was never closed, and took in what follows it.
func (t *foldText) quote(start, end int) {
	own := t.indent(start)
	for i := start + 1; i <= end; i++ {
		if in := t.indent(i); in >= 0 && in < own {
			return
		}
	}
	for i := start + 1; i <= end; i++ {
		t.literal[i] = true
	}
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
// indentation, its comments and its regions.
func indentFolds(lang string, source []byte, tab int) []Fold {
	t, offside := newFoldText(lang, source, tab), syntax.Offside(lang)
	folds := t.scanned(lang)
	if _, ok := syntax.FoldQuery(lang); ok {
		return settled(append(folds, t.mended(nil, offside)...))
	}
	return settled(append(folds, t.indented(offside)...))
}

// scanned is the runs of line comments, block comments and regions as the
// lines alone show them. It notes the lines that are only comment.
func (t *foldText) scanned(lang string) []Fold {
	var folds, comments, marks []Fold
	var markText []string
	add := func(start, end int) {
		if end > start {
			folds = append(folds, Fold{Start: start, End: end})
		}
	}
	from, to, block := syntax.BlockComment(lang)
	in := false // in a block comment
	start := 0
	for i := range t.starts {
		line := bytes.TrimSpace(t.line(i))
		remark := t.remark != "" && bytes.HasPrefix(line, []byte(t.remark))
		if !in && (remark || bytes.HasPrefix(line, []byte("#"))) {
			switch text := string(line); {
			case regionMarker.MatchString(text):
				marks, markText = append(marks, Fold{Start: i, End: i}), append(markText, text)
				t.comment(i, i)
			case remark:
				comments = append(comments, Fold{Start: i, End: i})
				t.comment(i, i)
			}
			continue
		}
		if block && bytes.HasPrefix(line, []byte(from)) { // in one already: that was never closed
			in, start, line = true, i, line[len(from):]
		}
		if in {
			if at := bytes.Index(line, []byte(to)); at >= 0 {
				in = false
				if len(bytes.TrimSpace(line[at+len(to):])) == 0 {
					t.comment(start, i)
					add(start, i)
				}
			}
		}
	}
	commentRuns(comments, add)
	return append(folds, pairRegions(marks, markText)...)
}
