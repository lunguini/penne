package symbols

import (
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/penne/internal/editor"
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
// and returns its definitions and foldable ranges. A file with no grammar,
// or too large, has neither.
func Inspect(lang, source string) Structure {
	return inspect(lang, source, true)
}

// foldables are the ranges of lines a fold can hide. In Go they are the
// declarations, bodies, composite literals, import and const/var groups,
// and comments; other languages fold declarations, nodes with a body,
// objects and lists, and elements. Everywhere a run of imports folds, one
// of line comments, and what is between a region's markers. A start line
// keeps its widest range, so a chevron folds the construct that begins
// there.
func foldables(root *gotreesitter.Node, lang *gotreesitter.Language, source []byte) []Fold {
	if root == nil {
		return nil
	}
	starts := lineStarts(source)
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
		start, end := rows(n)
		switch {
		case strings.Contains(kind, "comment") || strings.HasPrefix(kind, "preproc_") && strings.HasSuffix(kind, "region"):
			text := n.Text(source)
			if regionMarker.MatchString(text) {
				marks, markText = append(marks, Fold{Start: start, End: end}), append(markText, text)
				return
			}
			add(start, end) // a block comment
			if start == end && int(n.StartPoint().Column) == firstNonSpace(source, starts, start) && lineComment(text) {
				comments = append(comments, Fold{Start: start, End: end}) // a line comment on its own line
			}
			return
		case end > start && n != root && (goFold(kind) || genericFold(kind) || hasBody(n, lang, add)):
			add(start, end)
		}
		imports := -1 // where the run of imports the children are in starts
		last := 0
		for i := 0; i < n.NamedChildCount(); i++ {
			child := n.NamedChild(i)
			if child == nil {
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
	folds = append(folds, pairRegions(marks, markText)...)
	return widest(folds)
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

// goFold reports the Go constructs with their own fold: a function or
// method (its body included), any block (an if, for or switch body), a
// composite literal's braces, an import or const/var group, and a type
// declaration (a struct or interface body).
func goFold(kind string) bool {
	switch kind {
	case "function_declaration", "method_declaration", "block", "literal_value",
		"import_declaration", "const_declaration", "var_declaration", "type_declaration":
		return true
	}
	return false
}

// genericFold reports the declaration and body kinds other grammars share.
func genericFold(kind string) bool {
	switch kind {
	case "function_definition", "function_declaration", "method_definition", "method_declaration",
		"class_declaration", "class_definition", "struct_item", "interface_declaration", "enum_declaration",
		"trait_declaration", "impl_item", "module", "namespace_declaration",
		"block", "statement_block", "compound_statement",
		"if_statement", "for_statement", "while_statement", "switch_statement", "try_statement",
		"import_declaration", "import_from_statement", "const_declaration", "var_declaration",
		"interface_body", "enum_body", "object_type", "switch_body",
		"object", "array", "dictionary", "list", "arguments",
		"element", "jsx_element", "jsx_self_closing_element", "jsx_fragment":
		return true
	}
	return false
}

// hasBody adds the body of a node that has one (a function's or a
// control statement's), across more than one line, and reports whether it
// did. The node's own kind may fold too; the widest range at a start line
// wins.
func hasBody(n *gotreesitter.Node, lang *gotreesitter.Language, add func(int, int)) bool {
	for _, field := range []string{"body", "block", "consequence"} {
		body := n.ChildByFieldName(field, lang)
		if body == nil {
			continue
		}
		start, end := int(body.StartPoint().Row), int(body.EndPoint().Row)
		if end > start {
			add(start, end)
			return true
		}
	}
	return false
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
