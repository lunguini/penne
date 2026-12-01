package symbols

import (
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
// and comments; other languages fold declarations and nodes with a body.
// A start line keeps its widest range, so a chevron folds the construct
// that begins there.
func foldables(root *gotreesitter.Node, lang *gotreesitter.Language, source []byte) []Fold {
	if root == nil {
		return nil
	}
	starts := lineStarts(source)
	byStart := map[int]int{}
	var comments []gotreesitter.Range
	add := func(start, end int) {
		if end <= start {
			return
		}
		if old, ok := byStart[start]; !ok || end > old {
			byStart[start] = end
		}
	}
	var walk func(n *gotreesitter.Node)
	walk = func(n *gotreesitter.Node) {
		if n == nil || !n.IsNamed() {
			return
		}
		kind := n.Type(lang)
		start, end := int(n.StartPoint().Row), int(n.EndPoint().Row)
		switch {
		case kind == "comment":
			if end > start {
				add(start, end) // a block comment
			}
			if int(n.StartPoint().Column) == firstNonSpace(source, starts, start) && strings.HasPrefix(n.Text(source), "//") {
				comments = append(comments, n.Range()) // a line comment on its own line
			}
		case end > start && (goFold(kind) || genericFold(kind) || hasBody(n, lang, add)):
			add(start, end)
		}
		for i := 0; i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i))
		}
	}
	walk(root)
	commentRuns(comments, add)
	var folds []Fold
	for start, end := range byStart {
		folds = append(folds, Fold{Start: start, End: end})
	}
	sort.Slice(folds, func(i, j int) bool {
		if folds[i].Start != folds[j].Start {
			return folds[i].Start < folds[j].Start
		}
		return folds[i].End < folds[j].End
	})
	return folds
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
		"import_declaration", "import_from_statement", "const_declaration", "var_declaration":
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
func commentRuns(comments []gotreesitter.Range, add func(int, int)) {
	sort.Slice(comments, func(i, j int) bool { return comments[i].StartByte < comments[j].StartByte })
	runStart, runEnd := -1, -1
	for _, c := range comments {
		start, end := int(c.StartPoint.Row), int(c.EndPoint.Row)
		if runStart >= 0 && start == runEnd+1 {
			runEnd = end
			continue
		}
		add(runStart, runEnd)
		runStart, runEnd = start, end
	}
	add(runStart, runEnd)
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
