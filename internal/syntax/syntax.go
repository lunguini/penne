// Package syntax turns source text into highlight spans. It owns no UI
// state and picks no colors: it reports what each span is (a Kind), and the
// app maps kinds to a palette for the host's appearance.
package syntax

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// Kind is what a span of code is. Unclassified text stays KindNone.
type Kind uint8

const (
	KindNone Kind = iota
	KindKeyword
	KindString
	KindEscape
	KindComment
	KindNumber
	KindConstant
	KindType
	KindFunction // a function's or method's name where it is declared
	KindBuiltin
	KindProperty
	KindOperator
	KindPunctuation
	KindTag
	KindAttribute
	KindHeading
	KindLink
	KindControl
	KindMethod // a function or method called: queries capture calls as @function.call or @function.method.call
	KindVariable
	KindParameter
	KindDocComment
	KindPreprocessor
	KindAnnotation
	KindNamespace     // a package or module name
	KindTodo          // a TODO or FIXME marker in a comment, to the end of its line
	KindLabel         // a jump label
	KindFormatVerb    // a formatting verb such as %v
	KindStructTag     // a Go struct tag
	KindTypeParameter // a generic type parameter declaration
)

// Span is a highlighted byte range [Start, End) within one line.
type Span struct {
	Start, End int
	Kind       Kind
}

// Result is a highlighted file: Lines[i] holds the spans of line i, sorted
// and non-overlapping. Lang is the language used.
type Result struct {
	Lang  string
	Lines [][]Span
}

// PlainText is the explicit choice that disables syntax highlighting.
const PlainText = "plain"

// AvailableLanguage is a language with a highlight query.
type AvailableLanguage struct {
	Name  string
	Label string
}

// MaxBytes bounds what one Highlight call parses. Long files are
// highlighted in chunks (see Chunks), so this only stops a single huge
// chunk, such as minified code with no line breaks, which shows plain.
const MaxBytes = 2 << 20

// Highlight detects the language of path and highlights lines (the file's
// lines without line endings). ok is false when the language is unknown,
// has no highlight query, or the text is too large; the caller shows plain
// text. Safe for concurrent use.
func Highlight(path string, lines []string) (r Result, ok bool) {
	lang, ok := Language(path)
	if !ok {
		return Result{}, false
	}
	return HighlightLanguage(path, lang, lines)
}

// HighlightLanguage highlights lines as lang, regardless of path's suffix.
func HighlightLanguage(path, lang string, lines []string) (r Result, ok bool) {
	return highlightFrom(lang, lines, hosts[lang].start())
}

// highlightFrom is HighlightLanguage for lines that start in state st of a
// file holding other languages (see host).
func highlightFrom(lang string, lines []string, st hostState) (r Result, ok bool) {
	src := strings.Join(lines, "\n")
	if len(src) > MaxBytes {
		return Result{}, false
	}
	hl, name, ok := highlighterForName(lang)
	if !ok {
		return Result{}, false
	}
	// A file ends with a line break, and a grammar that ends a node at the
	// break (INI's setting, nginx's block) reads the last line only with it.
	b := append([]byte(src), '\n')
	var ranges []gotreesitter.HighlightRange
	if h := hosts[name]; h != nil {
		ranges = h.highlight(hl, b, lines, st)
	} else {
		ranges = hl.ranges(name, b)
	}
	return Result{Lang: name, Lines: split(ranges, lines)}, true
}

// ranges is b's captures in the highlighter's language, name, with that
// language's own passes over them.
func (hl *highlighter) ranges(name string, b []byte) []gotreesitter.HighlightRange {
	var tree *gotreesitter.Tree
	var ranges []gotreesitter.HighlightRange
	hl.mu.Lock()
	if name == "markdown" {
		// Markdown's block query colors a heading's whole inline span; the
		// inline layer must win inside it, so keep the tree to find those
		// spans and merge the two layers rather than append them.
		ranges, tree = hl.h.HighlightIncremental(b, nil)
	} else {
		ranges = hl.h.Highlight(b)
	}
	hl.mu.Unlock()
	if name == "go" {
		ranges = goPass(ranges, b)
	}
	if name == "kotlin" || name == "bash" {
		ranges = stringEscapePass(ranges, b, name)
	}
	if name == "properties" {
		ranges = dotenvExportPass(ranges, b)
	}
	if name == "markdown" {
		ranges = markdownInline(ranges, tree, hl.lang, b)
	}
	if tree != nil {
		tree.Release()
	}
	return todoPass(ranges, b)
}

// stringEscapePass separates escapes from string captures for grammars that
// keep them inside string_content, where a query cannot capture the bytes.
func stringEscapePass(rs []gotreesitter.HighlightRange, src []byte, lang string) []gotreesitter.HighlightRange {
	var out []gotreesitter.HighlightRange
	for i, r := range rs {
		var cuts [][2]int
		if KindOf(r.Capture) == KindString {
			text := src[r.StartByte:r.EndByte]
			quoted := len(text) > 0 && text[0] == '"'
			rawKotlin := lang == "kotlin" && len(text) >= 3 && text[1] == '"' && text[2] == '"'
			if quoted && !rawKotlin {
				for at := 0; at+1 < len(text); {
					if text[at] != '\\' {
						at++
						continue
					}
					end := at + 2
					valid := false
					switch lang {
					case "bash":
						valid = strings.ContainsRune("abefnrtv\\\"$`", rune(text[at+1]))
					case "kotlin":
						switch text[at+1] {
						case 't', 'b', 'n', 'r', '\'', '"', '\\', '$':
							valid = true
						case 'u':
							end = at + 6
							valid = end <= len(text) && hexBytes(text[at+2:end])
						}
					}
					if !valid {
						at++
						continue
					}
					cuts = append(cuts, [2]int{at, end})
					at = end
				}
			}
		}
		if len(cuts) == 0 {
			if out != nil {
				out = append(out, r)
			}
			continue
		}
		if out == nil {
			out = append(make([]gotreesitter.HighlightRange, 0, len(rs)+len(cuts)*2), rs[:i]...)
		}
		out = appendCut(out, r, cuts, "string.escape", r.Capture)
	}
	if out == nil {
		return rs
	}
	return out
}

// dotenvExportPass reads a .env file's `export KEY=value` in the properties
// grammar, which takes "export" for the key and "KEY=value" for its value:
// the prefix becomes a keyword, and the value splits at its first "=" into
// the key, the operator and the value. Lines without the prefix stay as
// they are.
func dotenvExportPass(rs []gotreesitter.HighlightRange, src []byte) []gotreesitter.HighlightRange {
	var out []gotreesitter.HighlightRange
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if i+1 >= len(rs) || KindOf(r.Capture) != KindProperty || string(src[r.StartByte:r.EndByte]) != "export" || KindOf(rs[i+1].Capture) != KindString {
			if out != nil {
				out = append(out, r)
			}
			continue
		}
		value := rs[i+1]
		eq := bytes.IndexByte(src[value.StartByte:value.EndByte], '=')
		if eq <= 0 {
			if out != nil {
				out = append(out, r)
			}
			continue
		}
		if out == nil {
			out = append(make([]gotreesitter.HighlightRange, 0, len(rs)+3), rs[:i]...)
		}
		eqAt := value.StartByte + uint32(eq)
		out = append(out,
			gotreesitter.HighlightRange{StartByte: r.StartByte, EndByte: r.EndByte, Capture: "keyword", PatternIndex: r.PatternIndex},
			gotreesitter.HighlightRange{StartByte: value.StartByte, EndByte: eqAt, Capture: "property", PatternIndex: value.PatternIndex},
			gotreesitter.HighlightRange{StartByte: eqAt, EndByte: eqAt + 1, Capture: "operator", PatternIndex: value.PatternIndex},
			gotreesitter.HighlightRange{StartByte: eqAt + 1, EndByte: value.EndByte, Capture: "string", PatternIndex: value.PatternIndex})
		i++
	}
	if out == nil {
		return rs
	}
	return out
}

func hexBytes(b []byte) bool {
	for _, c := range b {
		if !isHexDigit(c) {
			return false
		}
	}
	return true
}

func isHexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

type highlighter struct {
	mu   sync.Mutex // a Highlighter's query cursor is not documented as concurrency-safe
	h    *gotreesitter.Highlighter
	lang *gotreesitter.Language
}

// queries holds Penne's own highlight queries, queries/<language>.scm.
// An override replaces the bundled query. A file whose first line is
// "; extends" appends focused captures after the bundled query, so they
// win same-range overlaps without copying the grammar's full query; with a
// name, "; extends <base>", the lines of queries/<base>.scm come first.
// A base adds only its own lines (and its bases'), never its grammar's
// bundled query; a base no grammar is named after starts with "_".
//
//go:embed queries/*.scm
var queries embed.FS

// highlightQuery is the query Penne highlights e's language with. A file
// whose bases do not resolve leaves the bundled query (a test keeps every
// shipped file resolving).
func highlightQuery(e *grammars.LangEntry) string {
	q, err := composeQuery(queries, e.Name, e.HighlightQuery)
	if err != nil {
		return e.HighlightQuery
	}
	return q
}

const extendsLine = "; extends"

// composeQuery is name's query from fsys's queries/<name>.scm over the
// grammar's bundled query.
func composeQuery(fsys fs.FS, name, bundled string) (string, error) {
	q, err := fs.ReadFile(fsys, "queries/"+name+".scm")
	if errors.Is(err, fs.ErrNotExist) {
		return bundled, nil // no Penne query: the grammar's own
	}
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(string(q), "\n")
	if first != extendsLine && !strings.HasPrefix(first, extendsLine+" ") {
		return string(q), nil
	}
	own, err := queryLines(fsys, name, map[string]bool{})
	if err != nil {
		return "", err
	}
	return bundled + "\n" + own, nil
}

// queryLines is name's own lines after its "; extends" line, preceded by
// its base's, recursively.
func queryLines(fsys fs.FS, name string, seen map[string]bool) (string, error) {
	if seen[name] {
		return "", fmt.Errorf("query %s extends itself", name)
	}
	seen[name] = true
	q, err := fs.ReadFile(fsys, "queries/"+name+".scm")
	if err != nil {
		return "", fmt.Errorf("query base %s: %w", name, err)
	}
	first, rest, _ := strings.Cut(string(q), "\n")
	if first != extendsLine && !strings.HasPrefix(first, extendsLine+" ") {
		return string(q), nil // a plain base: all of it
	}
	base := strings.TrimSpace(strings.TrimPrefix(first, extendsLine))
	if base == "" {
		return rest, nil
	}
	inherited, err := queryLines(fsys, base, seen)
	if err != nil {
		return "", err
	}
	return inherited + rest, nil
}

// highlighters are those built so far, by language name: each is built once,
// by the first text to be highlighted in it, which waits for no other's.
var highlighters sync.Map // of func() *highlighter (nil: unsupported)

// languageOf is the grammar path's text is highlighted by, nil for none. It
// is only named here: building it takes tens of milliseconds.
func languageOf(path string) *grammars.LangEntry {
	if plainText(path) {
		return nil
	}
	if lang := namedLanguage(path); lang != "" {
		return languageNamed(lang)
	}
	e := grammars.DetectLanguage(path)
	if lang := suffixedLanguage(path, e); lang != "" {
		return languageNamed(lang)
	}
	return highlighted(e)
}

// languageNamed is languageOf for a language's name or alias.
func languageNamed(name string) *grammars.LangEntry {
	if name == "" || name == PlainText {
		return nil
	}
	return highlighted(grammars.DetectLanguageByName(name))
}

func highlighted(e *grammars.LangEntry) *grammars.LangEntry {
	if e == nil || e.HighlightQuery == "" {
		return nil
	}
	return e
}

// highlighterForName is name's highlighter, built when it is the first to be
// asked for: off the loop.
func highlighterForName(name string) (*highlighter, string, bool) {
	e := languageNamed(name)
	if e == nil {
		return nil, "", false
	}
	build, ok := highlighters.Load(e.Name)
	if !ok {
		build, _ = highlighters.LoadOrStore(e.Name, sync.OnceValue(func() *highlighter {
			h, err := gotreesitter.NewHighlighter(e.Language(), highlightQuery(e))
			if err != nil {
				return nil
			}
			return &highlighter{h: h, lang: e.Language()}
		}))
	}
	hl := build.(func() *highlighter)()
	return hl, e.Name, hl != nil
}

// ResolveLanguage returns the canonical grammar name for a name or alias.
// Plain Text is a valid explicit choice; unknown names are not.
func ResolveLanguage(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if strings.EqualFold(name, PlainText) || strings.EqualFold(name, "plain text") {
		return PlainText, true
	}
	if e := languageNamed(name); e != nil {
		return e.Name, true
	}
	return "", false
}

// Languages lists grammars that have highlighting queries, by display name.
func Languages() []AvailableLanguage {
	var out []AvailableLanguage
	for _, e := range grammars.AllLanguages() {
		if e.HighlightQuery != "" {
			out = append(out, AvailableLanguage{Name: e.Name, Label: grammars.DisplayName(&e)})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Label != out[j].Label {
			return out[i].Label < out[j].Label
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// split cuts whole-source byte ranges into per-line spans: a range crossing
// lines (a block comment) becomes one span per line, and overlapping ranges
// are trimmed so each byte has at most one kind (the earlier range wins).
func split(ranges []gotreesitter.HighlightRange, lines []string) [][]Span {
	starts := make([]int, len(lines)) // byte offset of each line in the joined source
	off := 0
	for i, l := range lines {
		starts[i] = off
		off += len(l) + 1
	}
	out := make([][]Span, len(lines))
	sort.SliceStable(ranges, func(i, j int) bool { return ranges[i].StartByte < ranges[j].StartByte })
	covered := 0 // source bytes before this already have a kind
	for _, r := range ranges {
		k := KindOf(r.Capture)
		start, end := max(int(r.StartByte), covered), int(r.EndByte)
		if k == KindNone || start >= end {
			continue
		}
		covered = end
		line := sort.Search(len(starts), func(i int) bool { return starts[i] > start }) - 1
		for ; line >= 0 && line < len(lines) && starts[line] < end; line++ {
			s := max(start-starts[line], 0)
			e := min(end-starts[line], len(lines[line]))
			if s < e {
				out[line] = append(out[line], Span{Start: s, End: e, Kind: k})
			}
		}
	}
	return out
}

// KindOf maps a tree-sitter capture name (e.g. "keyword.return",
// "string.escape", "function.method") to a Kind. Unknown names are KindNone.
func KindOf(capture string) Kind {
	switch capture {
	case "keyword.operator":
		return KindOperator
	case "keyword.directive", "preproc", "preprocessor", "directive", "include":
		return KindPreprocessor
	case "string.escape", "escape", "string.special", "character.special", "regex", "regexp", "string.regex", "string.regexp":
		return KindEscape
	case "format.verb":
		return KindFormatVerb
	case "struct.tag":
		return KindStructTag
	case "type.parameter":
		return KindTypeParameter
	case "string.special.regex", "string.special.regexp":
		return KindEscape
	case "string.special.key":
		return KindProperty
	case "string.special.url", "string.special.uri", "markup.link.label":
		return KindLink
	case "variable.builtin", "function.builtin", "type.builtin", "module.builtin", "constant.builtin":
		return KindBuiltin
	case "boolean":
		return KindConstant
	case "annotation", "decorator", "attribute.decorator", "attribute.annotation":
		return KindAnnotation
	case "text.title", "markup.heading":
		return KindHeading
	case "text.uri", "text.reference", "markup.link", "markup.link.url":
		return KindLink
	case "text.literal", "markup.raw":
		return KindString
	case "comment.todo", "comment.fixme":
		return KindTodo
	case "label":
		return KindLabel
	case "delimiter":
		return KindPunctuation
	case "variable.other.member":
		return KindProperty
	}
	if (strings.HasPrefix(capture, "function.") || capture == "method.builtin") && strings.HasSuffix(capture, ".builtin") {
		return KindBuiltin
	}
	if strings.HasPrefix(capture, "keyword.control.") && !strings.HasPrefix(capture, "keyword.control.import") {
		return KindControl
	}
	if strings.HasPrefix(capture, "keyword.conditional") || strings.HasPrefix(capture, "keyword.repeat") ||
		strings.HasPrefix(capture, "keyword.exception") || capture == "keyword.return" {
		return KindControl
	}
	if strings.HasPrefix(capture, "constant.numeric") {
		return KindNumber
	}
	if strings.HasPrefix(capture, "constant.character.escape") {
		return KindEscape
	}
	if strings.HasPrefix(capture, "constant.builtin") || capture == "constant.language" || capture == "constant.null" {
		return KindBuiltin
	}
	if capture == "constant.character" {
		return KindString
	}
	if capture == "comment.documentation" || capture == "comment.doc" || strings.HasPrefix(capture, "comment.documentation.") || strings.HasPrefix(capture, "comment.doc.") {
		return KindDocComment
	}
	head, _, _ := strings.Cut(capture, ".")
	switch head {
	case "keyword":
		switch capture {
		case "keyword.control", "keyword.conditional", "keyword.return", "keyword.repeat", "keyword.exception":
			return KindControl
		}
		return KindKeyword
	case "conditional", "repeat", "exception", "control":
		return KindControl
	case "storageclass":
		return KindKeyword
	case "string", "character":
		return KindString
	case "comment":
		return KindComment
	case "parameter":
		return KindParameter
	case "preproc", "preprocessor", "directive":
		return KindPreprocessor
	case "number", "float":
		return KindNumber
	case "constant":
		return KindConstant
	case "type", "constructor":
		return KindType
	case "function", "method":
		// A declaration's name is a function, method or not; a use of one
		// is a call (KindMethod), as IntelliJ colours them.
		if isCallCapture(capture) {
			return KindMethod
		}
		return KindFunction
	case "module", "namespace":
		return KindNamespace
	case "variable":
		if capture == "variable.parameter" || strings.HasPrefix(capture, "variable.parameter.") {
			return KindParameter
		}
		if capture == "variable.member" {
			return KindProperty
		}
		return KindVariable
	case "property", "field":
		return KindProperty
	case "operator":
		return KindOperator
	case "punctuation":
		return KindPunctuation
	case "tag":
		return KindTag
	case "attribute":
		return KindAttribute
	case "markup":
		if strings.HasPrefix(capture, "markup.heading") {
			return KindHeading
		}
		if strings.HasPrefix(capture, "markup.raw") {
			return KindString
		}
	}
	return KindNone
}

// isCallCapture reports a capture that names a call: function.call,
// function.method.call, method.call, and their refinements.
func isCallCapture(capture string) bool {
	for _, call := range [...]string{"function.call", "function.method.call", "method.call"} {
		if capture == call || strings.HasPrefix(capture, call+".") {
			return true
		}
	}
	return false
}

// DisplayName is how a language is named to people (the status bar): the
// grammar's name as editors spell it, "Plain Text" for none.
func DisplayName(lang string) string {
	if lang == "" || lang == PlainText {
		return "Plain Text"
	}
	if n, ok := displayNames[lang]; ok {
		return n
	}
	return strings.ToUpper(lang[:1]) + lang[1:]
}

var displayNames = map[string]string{
	"go": "Go", "gomod": "Go Module", "gosum": "Go Checksums", "javascript": "JavaScript", "typescript": "TypeScript",
	"tsx": "TSX", "jsx": "JSX", "python": "Python", "rust": "Rust", "markdown": "Markdown", "json": "JSON",
	"yaml": "YAML", "toml": "TOML", "bash": "Shell", "fish": "Fish", "html": "HTML", "css": "CSS", "scss": "SCSS",
	"c": "C", "cpp": "C++", "c_sharp": "C#", "java": "Java", "kotlin": "Kotlin", "swift": "Swift", "ruby": "Ruby",
	"php": "PHP", "sql": "SQL", "lua": "Lua", "make": "Makefile", "dockerfile": "Dockerfile", "xml": "XML",
	"vue": "Vue", "svelte": "Svelte", "zig": "Zig", "elixir": "Elixir", "haskell": "Haskell", "ocaml": "OCaml",
	"proto": "Protocol Buffers", "graphql": "GraphQL", "hcl": "HCL", "terraform": "Terraform", "nix": "Nix",
	"vimdoc": "Vim Help", "diff": "Diff", "gitignore": "Ignore",
	"json5": "JSON5", "ini": "INI", "properties": "Properties", "editorconfig": "EditorConfig", "git_config": "Git Config",
	"gitattributes": "Git Attributes", "nginx": "Nginx", "desktop": "Desktop Entry",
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

func wordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// todoPass marks a TODO or FIXME in a comment, from the marker to the end
// of its line, as GoLand does (the word in any case, on its own).
func todoPass(rs []gotreesitter.HighlightRange, src []byte) []gotreesitter.HighlightRange {
	var out []gotreesitter.HighlightRange // nil until a marker is found
	for i, r := range rs {
		var at int
		if k := KindOf(r.Capture); k == KindComment || k == KindDocComment {
			at = todoMarker(src[r.StartByte:r.EndByte])
		} else {
			at = -1
		}
		if at < 0 {
			if out != nil {
				out = append(out, r)
			}
			continue
		}
		if out == nil {
			out = append(make([]gotreesitter.HighlightRange, 0, len(rs)+4), rs[:i]...)
		}
		text := src[r.StartByte:r.EndByte]
		end := len(text)
		if nl := strings.IndexByte(string(text[at:]), '\n'); nl >= 0 {
			end = at + nl
		}
		out = appendCut(out, r, [][2]int{{at, end}}, "comment.todo", r.Capture)
	}
	if out == nil {
		return rs
	}
	return out
}

// todoMarker is the offset of the first "todo" or "fixme" word in a
// comment, in any case, or -1.
func todoMarker(text []byte) int {
	for i := range text {
		if i > 0 && wordByte(text[i-1]) {
			continue
		}
		for _, m := range [...]string{"todo", "fixme"} {
			end := i + len(m)
			if end <= len(text) && strings.EqualFold(string(text[i:end]), m) && (end == len(text) || !wordByte(text[end])) {
				return i
			}
		}
	}
	return -1
}

// Overlay puts over over base: every span of over replaces the parts of
// base's spans under it (those are cut at its ends), so what over says wins
// where it speaks and base shows everywhere else. Both are sorted and
// non-overlapping, as is the result. Spans of over that overlap (a server
// may) win in order.
func Overlay(base, over []Span) []Span {
	if len(over) == 0 {
		return base
	}
	out := make([]Span, 0, len(base)+len(over))
	for _, b := range base {
		pos := b.Start
		for _, o := range over {
			if o.End <= pos || o.Start >= b.End {
				continue
			}
			if o.Start > pos {
				out = append(out, Span{Start: pos, End: o.Start, Kind: b.Kind})
			}
			pos = max(pos, o.End)
		}
		if pos < b.End {
			out = append(out, Span{Start: pos, End: b.End, Kind: b.Kind})
		}
	}
	out = append(out, over...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	for i := 1; i < len(out); i++ {
		if out[i].Start < out[i-1].End {
			out[i-1].End = out[i].Start
		}
	}
	return slices.DeleteFunc(out, func(s Span) bool { return s.Start >= s.End })
}
