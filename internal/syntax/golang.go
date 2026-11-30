package syntax

import (
	"strings"

	"github.com/odvcencio/gotreesitter"
)

// goPass resolves the hints Penne's Go query (queries/go.scm) leaves for
// what a query cannot decide on its own:
//
//   - @variable.operand, a selector's left side, is a package when it is
//     the name of one of the imports (a heuristic: a local that shadows an
//     import still reads as the package, and a chunk after the first of a
//     long file sees no imports);
//   - @string.format, a printf-style format string, has its verbs cut out
//     as @string.special;
//   - a @comment documents what follows when docComments says so.
//
// It runs over the resolved ranges once, so it costs a scan of them and
// of the comment and format-string bytes.
func goPass(rs []gotreesitter.HighlightRange, src []byte) []gotreesitter.HighlightRange {
	imports := goImports(rs, src)
	docs := docComments(rs, src)
	out := rs[:0:0]
	for i, r := range rs {
		switch r.Capture {
		case "variable.operand":
			r.Capture = "variable"
			if imports[string(src[r.StartByte:r.EndByte])] {
				r.Capture = "module"
			}
		case "comment":
			if docs[i] {
				r.Capture = "comment.documentation"
			}
		case "string.format":
			out = appendCut(out, r, formatVerbs(src[r.StartByte:r.EndByte]), "string.special", "string")
			continue
		}
		out = append(out, r)
	}
	return out
}

// appendCut appends r cut at the byte ranges cuts (relative to r's start,
// sorted, disjoint): the cuts as capture in, the rest as capture rest.
func appendCut(out []gotreesitter.HighlightRange, r gotreesitter.HighlightRange, cuts [][2]int, in, rest string) []gotreesitter.HighlightRange {
	at := r.StartByte
	piece := func(start, end uint32, capture string) {
		if start < end {
			out = append(out, gotreesitter.HighlightRange{StartByte: start, EndByte: end, Capture: capture, PatternIndex: r.PatternIndex})
		}
	}
	for _, c := range cuts {
		s, e := r.StartByte+uint32(c[0]), r.StartByte+uint32(c[1])
		piece(at, s, rest)
		piece(s, e, in)
		at = e
	}
	piece(at, r.EndByte, rest)
	return out
}

// goImports is the set of names the file's imports bind: an import's
// alias, else the name its path conventionally gives.
func goImports(rs []gotreesitter.HighlightRange, src []byte) map[string]bool {
	var names map[string]bool
	for i, r := range rs {
		if r.Capture != "string.import" {
			continue
		}
		name := goImportName(src[r.StartByte:r.EndByte])
		if i > 0 && rs[i-1].Capture == "module" && blankBetween(src, rs[i-1].EndByte, r.StartByte) {
			name = string(src[rs[i-1].StartByte:rs[i-1].EndByte]) // an alias; "_" and "." bind nothing usable
		}
		if name == "" || name == "_" || name == "." {
			continue
		}
		if names == nil {
			names = map[string]bool{}
		}
		names[name] = true
	}
	return names
}

// blankBetween reports whether src[from:to] is spaces and tabs only.
func blankBetween(src []byte, from, to uint32) bool {
	for _, c := range src[from:to] {
		if c != ' ' && c != '\t' {
			return false
		}
	}
	return true
}

// goImportName is the package name an import path (with its quotes)
// conventionally binds: its last element, skipping a major version
// (/v2, .v3) and a "go-" prefix or "-go" suffix. A path whose name is not
// an identifier gives "".
func goImportName(quoted []byte) string {
	if len(quoted) < 2 {
		return ""
	}
	path := string(quoted[1 : len(quoted)-1])
	elems := strings.Split(path, "/")
	name := elems[len(elems)-1]
	if majorVersion(name) && len(elems) > 1 {
		name = elems[len(elems)-2]
	}
	if i := strings.LastIndex(name, ".v"); i > 0 && majorVersion(name[i+1:]) {
		name = name[:i]
	}
	name = strings.TrimPrefix(name, "go-")
	name = strings.TrimSuffix(strings.TrimSuffix(name, "-go"), ".go")
	if !identifier(name) {
		return ""
	}
	return name
}

// majorVersion reports a "v" and digits, as in a module's /v2.
func majorVersion(s string) bool {
	if len(s) < 2 || s[0] != 'v' {
		return false
	}
	for _, c := range []byte(s[1:]) {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func identifier(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range []byte(s) {
		letter := c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !letter && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// docComments finds the comments that document a declaration: a run of
// comments each on its own line, with no blank line inside it or between
// it and the line that starts the declaration (func, type, const, var or
// package, or the name of a type, constant, field or interface method in a
// group). It reads that from the ranges, which costs far less than a query
// pattern anchoring comments to declarations.
func docComments(rs []gotreesitter.HighlightRange, src []byte) map[int]bool {
	var doc map[int]bool
	for i := len(rs) - 2; i >= 0; i-- {
		r, next := rs[i], rs[i+1]
		if r.Capture != "comment" || !ownLine(src, r.StartByte) || lineBreaks(src, r.EndByte, next.StartByte) != 1 {
			continue
		}
		if doc[i+1] || ownLine(src, next.StartByte) && startsDeclaration(next, src) {
			if doc == nil {
				doc = map[int]bool{}
			}
			doc[i] = true
		}
	}
	return doc
}

// startsDeclaration reports whether r is the first token of a declaration.
func startsDeclaration(r gotreesitter.HighlightRange, src []byte) bool {
	switch r.Capture {
	case "type.definition", "constant", "property.definition", "function":
		return true
	case "keyword", "keyword.import":
		switch string(src[r.StartByte:r.EndByte]) {
		case "func", "type", "const", "var", "package":
			return true
		}
	}
	return false
}

// lineBreaks counts the line breaks between src[from] and src[to], or -1
// when something other than white space comes between.
func lineBreaks(src []byte, from, to uint32) int {
	n := 0
	for _, c := range src[from:to] {
		switch c {
		case '\n':
			n++
		case ' ', '\t', '\r':
		default:
			return -1
		}
	}
	return n
}

// ownLine reports whether only spaces and tabs come before src[at] on
// its line.
func ownLine(src []byte, at uint32) bool {
	for i := int(at) - 1; i >= 0 && src[i] != '\n'; i-- {
		if src[i] != ' ' && src[i] != '\t' {
			return false
		}
	}
	return true
}

// formatVerbs finds fmt's verbs in s, a piece of a format string:
// %[flags][width][.precision]verb, where width and precision may be * and
// an argument index [n] may come before either or the verb; %% too.
func formatVerbs(s []byte) [][2]int {
	var out [][2]int
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			continue
		}
		j := i + 1
		for j < len(s) && strings.IndexByte("+-# 0", s[j]) >= 0 {
			j++
		}
		j = skipArgIndex(s, j)
		j = skipNumber(s, j)
		if j < len(s) && s[j] == '.' {
			j = skipNumber(s, skipArgIndex(s, j+1))
		}
		j = skipArgIndex(s, j)
		if j < len(s) && (s[j] == '%' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z') {
			out = append(out, [2]int{i, j + 1})
			i = j
		}
	}
	return out
}

// skipArgIndex skips an explicit argument index such as [2] at s[j].
func skipArgIndex(s []byte, j int) int {
	if j >= len(s) || s[j] != '[' {
		return j
	}
	k := j + 1
	for k < len(s) && s[k] >= '0' && s[k] <= '9' {
		k++
	}
	if k < len(s) && s[k] == ']' && k > j+1 {
		return k + 1
	}
	return j
}

// skipNumber skips a width or precision: digits, or a * taken from the
// arguments.
func skipNumber(s []byte, j int) int {
	if j < len(s) && s[j] == '*' {
		return j + 1
	}
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	return j
}
