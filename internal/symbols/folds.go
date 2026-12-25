package symbols

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lang"
	"github.com/lunguini/penne/internal/syntax"
)

// Fold is a range of lines a fold can hide, the editor's own type: Start is
// its first line, which stays visible, and the lines after it through End
// are hidden. A fold whose End is Start hides nothing and is never
// reported.
type Fold = editor.Fold

// Structure is what one parse of a file gives: its definitions and the
// ranges a fold can hide.
type Structure struct {
	Symbols []Symbol
	Folds   []Fold
}

// Inspect parses source as lang (a grammar's name; plain text has none)
// and returns its definitions and foldable ranges, with tab columns between
// tab stops. Where the grammar does not say what folds, or cannot read the
// file, its indentation does.
func Inspect(lang, source string, tab int) Structure {
	return inspect(lang, source, inspectFolds, tab)
}

// foldables are the ranges of lines a fold can hide: what name's fold query
// captures (syntax.FoldQuery), or without one what the indentation shows.
// Everywhere a run of imports folds, one of line comments, a block comment,
// and what is between a region's markers. A start line keeps its widest
// range, so a chevron folds the construct that begins there. In a tree with
// errors the indentation helps the query out, but not for inner, an
// expression in a template.
// name is the language, which another's grammar (entry) may read.
func foldables(name string, tree *gotreesitter.Tree, entry *grammars.LangEntry, source []byte, tab int, inner bool) []Fold {
	root, lang := tree.RootNode(), entry.Language()
	if root == nil {
		return indentFolds(name, source, tab)
	}
	t, offside := newFoldText(name, source, tab), syntax.Offside(name)
	t.broken = root.HasErrorOrMissing()
	folds := t.asides(root, lang)
	q := foldQuery(name, entry)
	if q == nil {
		return settled(append(folds, t.indented(offside)...))
	}
	found := t.branches(t.captured(q, root, lang, offside))
	if t.broken && !inner {
		folds = append(folds, t.scanned(name)...)
		found = t.mended(found, offside)
	}
	return settled(append(folds, found...))
}

// foldKey is a fold query as it was written at a revision of the language
// folders (lang.Set.Revision): one changed in the user's is compiled again.
type foldKey struct{ lang, revision string }

// foldQueries are those compiled so far: nil for a language without one
// that compiles.
var foldQueries sync.Map // of func() *gotreesitter.Query, by foldKey

func foldQuery(name string, entry *grammars.LangEntry) *gotreesitter.Query {
	key := foldKey{name, lang.Now().Revision()}
	q, ok := foldQueries.Load(key)
	if !ok {
		q, _ = foldQueries.LoadOrStore(key, sync.OnceValue(func() *gotreesitter.Query {
			source, ok := syntax.FoldQuery(name)
			if !ok {
				return nil
			}
			q, _ := compileFolds(source, entry.Language()) // a test compiles every shipped one
			return q
		}))
	}
	return q.(func() *gotreesitter.Query)()
}

func compileFolds(source string, lang *gotreesitter.Language) (*gotreesitter.Query, error) {
	q, err := gotreesitter.NewQuery(source, lang)
	if err != nil {
		return nil, err
	}
	return q, nil
}

// captured is what q captures as @fold under root, a range for each match
// from its first capture to its last.
func (t *foldText) captured(q *gotreesitter.Query, root *gotreesitter.Node, lang *gotreesitter.Language, offside bool) []Fold {
	var folds []Fold
	cursor := q.Exec(root, lang, t.source)
	for m, ok := cursor.NextMatch(); ok; m, ok = cursor.NextMatch() {
		f := Fold{Start: -1}
		for _, c := range m.Captures {
			if c.Name != "fold" || c.Node == nil || c.Node == root {
				continue
			}
			start, end := rows(c.Node)
			if f.Start < 0 || start < f.Start {
				f.Start = start
			}
			f.End = max(f.End, end)
		}
		if f.Start < 0 || f.End <= f.Start {
			continue
		}
		if f = t.trimmed(f, offside); f.End > f.Start {
			folds = append(folds, f)
		}
	}
	return folds
}

// asides is what folds under root whatever the language: runs of imports,
// of line comments, block comments and regions. It notes the lines that are
// only comment.
func (t *foldText) asides(root *gotreesitter.Node, lang *gotreesitter.Language) []Fold {
	var folds []Fold
	var comments, marks []Fold
	var markText []string
	add := func(start, end int) {
		if end > start {
			folds = append(folds, Fold{Start: start, End: end})
		}
	}
	var walk func(n *gotreesitter.Node)
	walk = func(n *gotreesitter.Node) {
		if n == nil || !n.IsNamed() {
			return
		}
		kind := n.Type(lang)
		if strings.Contains(kind, "comment") || strings.HasPrefix(kind, "preproc_") && strings.HasSuffix(kind, "region") {
			start, end := rows(n)
			if !strings.Contains(kind, "comment") {
				end = start // C#'s #endregion counts the blank lines after it in
			}
			text := n.Text(t.source)
			if t.runsOn(start, end, text) {
				t.broken = true
				return
			}
			own := int(n.StartPoint().Column) == firstNonSpace(t.source, t.starts, start)
			if own {
				t.comment(start, end)
			}
			if regionMarker.MatchString(text) {
				marks, markText = append(marks, Fold{Start: start, End: end}), append(markText, text)
				return
			}
			add(start, end) // a block comment
			if start == end && own && lineComment(text) {
				comments = append(comments, Fold{Start: start, End: end}) // a line comment on its own line
			}
			return
		}
		if t.broken && strings.Contains(kind, "string") && !n.HasErrorOrMissing() {
			if start, end := rows(n); end > start {
				t.quote(start, end)
			}
		}
		imports := -1 // where the run of imports the children are in starts
		last := 0
		row, parted := int(n.StartPoint().Row), false
		for i := range n.ChildCount() {
			child := n.Child(i)
			if child == nil {
				continue
			}
			if at := int(child.StartPoint().Row); !parted && at > row && laterPart(child.Type(lang)) && !oneStatement(kind) {
				parted = true
				t.part(row, at)
			}
			if !child.IsNamed() {
				continue
			}
			switch from, to := rows(child); {
			case importKind(child.Type(lang)):
				if imports < 0 {
					imports = from
				}
				last = to
			case imports >= 0 && !strings.Contains(child.Type(lang), "comment"):
				add(imports, last)
				imports = -1
			}
			walk(child)
		}
		if imports >= 0 {
			add(imports, last)
		}
	}
	walk(root)
	commentRuns(comments, add)
	return append(folds, pairRegions(marks, markText)...)
}

// laterPart reports a node, or a keyword, that goes on with the statement it
// is in after a part of it that folds alone: else, elif, catch, finally and
// their like, as grammars name them.
func laterPart(kind string) bool {
	kind = strings.TrimPrefix(kind, "preproc_")
	for _, word := range [...]string{"else", "elif", "elsif", "catch", "except", "rescue", "finally", "ensure", "after_block"} {
		if strings.HasPrefix(kind, word) {
			return true
		}
	}
	return false
}

// oneStatement reports the statements whose else is no part apart: a case's
// is one of its branches, a guard's its whole body.
func oneStatement(kind string) bool {
	return strings.HasPrefix(kind, "case") || strings.HasPrefix(kind, "guard") || kind == "conditional_expression"
}

// settled is folds as the editor takes them: one at a start line, its
// widest, sorted by it. Where a range's last line starts another (`} else {`,
// `}).then(() => {`) that line stays out of it, or the second would show
// without its beginning.
func settled(folds []Fold) []Fold {
	folds = widest(folds)
	at := func(line int) (Fold, bool) {
		i, ok := slices.BinarySearchFunc(folds, line, func(f Fold, line int) int { return f.Start - line })
		if !ok {
			return Fold{}, false
		}
		return folds[i], true
	}
	for i, f := range folds {
		for next, ok := at(f.End); ok && f.End > f.Start && next.End > f.End; next, ok = at(f.End) {
			f.End--
		}
		folds[i] = f
	}
	return slices.DeleteFunc(folds, func(f Fold) bool { return f.End <= f.Start })
}

// widest is folds sorted by start line, the widest at each.
func widest(folds []Fold) []Fold {
	sort.Slice(folds, func(i, j int) bool {
		if folds[i].Start != folds[j].Start {
			return folds[i].Start < folds[j].Start
		}
		return folds[i].End > folds[j].End
	})
	return slices.CompactFunc(folds, func(a, b Fold) bool { return a.Start == b.Start })
}

// rows is n's first and last line; a node that ends with its line's break
// does not reach the next line.
func rows(n *gotreesitter.Node) (start, end int) {
	start, end = int(n.StartPoint().Row), int(n.EndPoint().Row)
	if end > start && n.EndPoint().Column == 0 {
		end--
	}
	return start, end
}

// lineComment reports the text of a comment that ends with its line.
func lineComment(text string) bool {
	return !strings.HasPrefix(text, "/*") && !strings.HasPrefix(text, "<!--") && !strings.HasPrefix(text, "{-") && !strings.HasPrefix(text, "(*")
}

// importKind reports a node that brings in another file's names.
func importKind(kind string) bool {
	switch kind {
	case "import_statement", "import_from_statement", "future_import_statement", "import_declaration", "import_header",
		"use_declaration", "using_directive", "preproc_include", "import_spec_list", "namespace_use_declaration":
		return true
	}
	return false
}

// regionMarker is a comment that starts or ends a region, as editors know
// them: "#region Name", "// region Name", "<!-- #region -->" and their
// endregion. A MARK is a heading, not a region.
var (
	regionMarker = regexp.MustCompile(`^(?:/[/*]+|#|--|;+|<!--)?\s*#?(?:pragma\s+)?(end)?region\b`)
	markupMarker = regexp.MustCompile(`^\s*<!--\s*#?(end)?region\b`)
)

// pairRegions is the ranges between start markers and their ends: marks
// are the markers' lines and text their comments. One without the other is
// a comment that happens to say region.
func pairRegions(marks []Fold, text []string) []Fold {
	var open []int
	var out []Fold
	for i, m := range marks {
		if regionMarker.FindStringSubmatch(text[i])[1] == "" {
			open = append(open, m.Start)
			continue
		}
		if len(open) == 0 {
			continue
		}
		if start := open[len(open)-1]; m.End > start {
			out = append(out, Fold{Start: start, End: m.End})
		}
		open = open[:len(open)-1]
	}
	return out
}

// regionsIn is pairRegions for the lines that marker matches.
func regionsIn(lines []string, marker *regexp.Regexp) []Fold {
	var marks []Fold
	var text []string
	for i, l := range lines {
		if strings.Contains(l, "region") && marker.MatchString(l) {
			marks, text = append(marks, Fold{Start: i, End: i}), append(text, strings.TrimSpace(l))
		}
	}
	return pairRegions(marks, text)
}

// commentRuns folds runs of two or more line comments on consecutive
// lines, from the first to the last.
func commentRuns(comments []Fold, add func(int, int)) {
	sort.Slice(comments, func(i, j int) bool { return comments[i].Start < comments[j].Start })
	for i := 0; i < len(comments); {
		j := i
		for j+1 < len(comments) && comments[j+1].Start == comments[j].End+1 {
			j++
		}
		add(comments[i].Start, comments[j].End)
		i = j + 1
	}
}

// lineStarts is the byte offset of each line of source.
func lineStarts(source []byte) []int {
	starts := []int{0}
	for i, b := range source {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

// firstNonSpace is the column of the first non-blank byte of line.
func firstNonSpace(source []byte, starts []int, line int) int {
	if line < 0 || line >= len(starts) {
		return 0
	}
	i := starts[line]
	for i < len(source) && (source[i] == ' ' || source[i] == '\t') {
		i++
	}
	return i - starts[line]
}
