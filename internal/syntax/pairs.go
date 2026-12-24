package syntax

import "strings"

// Pair is an opener and the closer typed with it: brackets, quotes.
type Pair struct {
	Open, Close string
	// NotIn lists the kinds of text where typing Open does not close it
	// ("string", "comment"), as a language configuration's notIn.
	NotIn []string
}

// Pairs is what a language does with brackets and quotes as they are typed.
type Pairs struct {
	// Auto are the pairs closed as the opener is typed (autoClosingPairs).
	Auto []Pair
	// Surround are the pairs typing the opener over a selection wraps it in
	// (surroundingPairs).
	Surround []Pair
}

// Kinds of text a pair's NotIn names.
const (
	InString  = "string"
	InComment = "comment"
)

var (
	brackets    = []Pair{{Open: "{", Close: "}"}, {Open: "[", Close: "]"}, {Open: "(", Close: ")"}}
	doubleQuote = Pair{Open: `"`, Close: `"`, NotIn: []string{InString}}
	singleQuote = Pair{Open: "'", Close: "'", NotIn: []string{InString, InComment}}
	backtick    = Pair{Open: "`", Close: "`", NotIn: []string{InString, InComment}}
)

// noSingleQuote are the languages whose apostrophe is not a quote pair: a
// Rust lifetime, an OCaml type variable or a Lisp quote, ahead of a name.
var noSingleQuote = map[string]bool{"rust": true, "ocaml": true, "commonlisp": true, "elisp": true, "scheme": true, "clojure": true, "haskell": true}

// noBacktick are the languages whose backtick means nothing to a string.
var noBacktick = map[string]bool{"c": true, "cpp": true, "java": true, "rust": true, "json": true, "yaml": true, "toml": true, "css": true, "scss": true, "less": true, "kotlin": true, "swift": true, "html": true, "vue": true, "svelte": true, "astro": true, "xml": true, "sql": true, "csharp": true, "ini": true, "properties": true}

// jsonLike are the languages whose strings are double-quoted only.
var jsonLike = map[string]bool{"json": true}

// PairsFor is language's bracket and quote pairs. Plain text and the
// unknown language close brackets alone; Markdown adds the backtick and
// wraps a selection in emphasis marks; JSON has no apostrophe string.
func PairsFor(language string) Pairs {
	lang := strings.ToLower(strings.TrimSpace(language))
	auto := append([]Pair(nil), brackets...)
	switch lang {
	case "", PlainText:
		return Pairs{Auto: auto, Surround: surround(auto, nil)}
	case "markdown", "markdown_inline":
		auto = append(auto, Pair{Open: "`", Close: "`", NotIn: []string{InString, InComment}})
		return Pairs{Auto: auto, Surround: surround(brackets, []Pair{
			{Open: `"`, Close: `"`}, {Open: "'", Close: "'"}, {Open: "`", Close: "`"},
			{Open: "*", Close: "*"}, {Open: "_", Close: "_"}, {Open: "~", Close: "~"},
		})}
	}
	auto = append(auto, doubleQuote)
	quotes := []Pair{{Open: `"`, Close: `"`}}
	if !noSingleQuote[lang] && !jsonLike[lang] {
		auto = append(auto, singleQuote)
		quotes = append(quotes, Pair{Open: "'", Close: "'"})
	}
	if !noBacktick[lang] {
		auto = append(auto, backtick)
		quotes = append(quotes, Pair{Open: "`", Close: "`"})
	}
	return Pairs{Auto: auto, Surround: surround(brackets, quotes)}
}

func surround(first, second []Pair) []Pair {
	out := make([]Pair, 0, len(first)+len(second))
	for _, p := range first {
		out = append(out, Pair{Open: p.Open, Close: p.Close})
	}
	return append(out, second...)
}

// IsQuote reports whether the pair's opener and closer are one character.
func (p Pair) IsQuote() bool { return p.Open == p.Close }

// Indent is how a language's lines open a block: what Enter at the end of
// such a line indents, and which closers typed on a line of their own go
// back to their opener's indentation.
type Indent struct {
	// Opens are the last characters of a line (code, not a comment) that
	// open a block; Dedents the closers that go back to their opener's line.
	Opens, Dedents string
	// Labels: a line that begins with "case " or "default" and ends with ":"
	// opens one too (the switch's arms).
	Labels bool
}

// labelled are the languages with switch labels that end in a colon.
var labelled = map[string]bool{"c": true, "cpp": true, "go": true, "java": true, "javascript": true, "typescript": true, "tsx": true, "kotlin": true, "swift": true, "csharp": true, "php": true}

// IndentFor is language's indentation rules: none for plain text and
// Markdown, whose lines keep their indentation as they are.
func IndentFor(language string) Indent {
	lang := strings.ToLower(strings.TrimSpace(language))
	switch lang {
	case "", PlainText, "markdown", "markdown_inline":
		return Indent{}
	case "python":
		return Indent{Opens: ":([{", Dedents: ")]}"}
	case "yaml":
		return Indent{Opens: ":"}
	}
	return Indent{Opens: "{([", Dedents: "})]", Labels: labelled[lang]}
}

// Opening reports whether a line ending in r opens a block.
func (in Indent) Opening(r rune) bool { return strings.ContainsRune(in.Opens, r) }

// Dedent reports whether typing r on a line of its own goes back to its
// opener's indentation.
func (in Indent) Dedent(r rune) bool { return strings.ContainsRune(in.Dedents, r) }

// Closing is the closer typed with the bracket open, or 0 when open is not
// one.
func Closing(open rune) rune {
	switch open {
	case '{':
		return '}'
	case '[':
		return ']'
	case '(':
		return ')'
	}
	return 0
}
