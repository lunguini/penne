package lang

import (
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
)

// Values a file may write in more than one way read whatever VS Code reads:
// a pack's odd one is left out, not an error. What is wrong with one is its
// wrong, which only a language's own file is held to (check).

// ParseConfiguration reads a VS Code language-configuration.json.
func ParseConfiguration(b []byte) (Configuration, error) {
	var c Configuration
	err := config.DecodeJSONC(b, &c)
	return c, err
}

// Pair is an opener and the closer typed with it: brackets, quotes. It is
// written ["(", ")"] or {"open": "(", "close": ")", "notIn": ["string"]}.
type Pair struct {
	Open, Close string
	// NotIn lists the kinds of text where typing Open does not close it.
	NotIn []string
}

// Kinds of text a pair's NotIn names.
const (
	InString  = "string"
	InComment = "comment"
)

// IsQuote reports whether the pair's opener and closer are one character.
func (p Pair) IsQuote() bool { return p.Open == p.Close }

func (p Pair) empty() bool { return p.Open == "" || p.Close == "" }

// UnmarshalJSON reads either form; anything else is the empty pair.
func (p *Pair) UnmarshalJSON(raw []byte) error {
	*p = Pair{}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		if len(list) == 2 {
			p.Open, p.Close = list[0], list[1]
		}
		return nil
	}
	var obj struct {
		Open, Close string
		NotIn       []string
	}
	if json.Unmarshal(raw, &obj) == nil {
		*p = Pair(obj)
	}
	return nil
}

func (p Pair) wrong() error {
	if p.empty() {
		return errors.New(`a pair is ["(", ")"] or {"open": "(", "close": ")"}`)
	}
	for _, k := range p.NotIn {
		if k != InString && k != InComment {
			return errors.New(`notIn takes "string" and "comment"`)
		}
	}
	return nil
}

// Comment is a line comment's mark: "//" or {"comment": "//"}.
type Comment string

// UnmarshalJSON reads either form; anything else is none.
func (c *Comment) UnmarshalJSON(raw []byte) error {
	*c = Comment(textOf(raw, "comment"))
	return nil
}

func (c Comment) wrong() error {
	if c == "" {
		return errors.New(`a line comment is "//" or {"comment": "//"}`)
	}
	return nil
}

// Pattern is a regular expression: "…" or {"pattern": "…", "flags": "i"}.
type Pattern string

// UnmarshalJSON reads either form; anything else is none.
func (p *Pattern) UnmarshalJSON(raw []byte) error {
	*p = Pattern(textOf(raw, "pattern"))
	if *p != "" && strings.Contains(textIn(raw, "flags"), "i") {
		*p = "(?i)" + *p
	}
	return nil
}

// Regexp is p, nil for none or one Go's regular expressions cannot read.
func (p Pattern) Regexp() *regexp.Regexp {
	if p == "" {
		return nil
	}
	re, err := regexp.Compile(string(p))
	if err != nil {
		return nil
	}
	return re
}

func (p Pattern) wrong() error {
	if p == "" {
		return errors.New("this is not a pattern")
	}
	if _, err := regexp.Compile(string(p)); err != nil {
		return errors.New("Penne cannot read this pattern (" + strings.TrimPrefix(err.Error(), "error parsing regexp: ") + ")")
	}
	return nil
}

// UnusedPattern is a pattern of VS Code's that Penne only keeps: it may be
// one Go's regular expressions cannot read.
type UnusedPattern string

// UnmarshalJSON reads what Pattern reads.
func (p *UnusedPattern) UnmarshalJSON(raw []byte) error {
	*p = UnusedPattern(textOf(raw, "pattern"))
	return nil
}

func (UnusedPattern) wrong() error { return nil }

// textOf reads a value written as a string or as an object holding it under
// key; anything else is "".
func textOf(raw []byte, key string) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return textIn(raw, key)
}

func textIn(raw []byte, key string) (s string) {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) == nil {
		_ = json.Unmarshal(obj[key], &s)
	}
	return s
}

// Body is a template's, in snippet syntax ($1, ${2:default}, $0), a tab in
// it being a level of indentation: a string, or a list of its lines.
type Body string

// UnmarshalJSON reads either form; anything else is none.
func (b *Body) UnmarshalJSON(raw []byte) error {
	*b = ""
	var lines []string
	if json.Unmarshal(raw, &lines) == nil {
		*b = Body(strings.Join(lines, "\n"))
		return nil
	}
	_ = json.Unmarshal(raw, (*string)(b))
	return nil
}

func (b Body) wrong() error {
	if strings.TrimSpace(string(b)) == "" {
		return errors.New("the body is empty")
	}
	depth := 0
	for i := 0; i < len(b); i++ {
		switch {
		case b[i] == '\\':
			i++
		case b[i] == '$' && i+1 < len(b) && b[i+1] == '{':
			depth++
			i++
		case b[i] == '}' && depth > 0:
			depth--
		}
	}
	if depth != 0 {
		return errors.New("a ${ is not closed")
	}
	return nil
}

// ValidTemplate reports why body under the abbreviation key is no template:
// key must be a word, body a snippet whose ${…} close.
func ValidTemplate(key, body string) error {
	first, _ := utf8.DecodeRuneInString(key)
	if key == "" || unicode.IsDigit(first) || strings.ContainsFunc(key, func(r rune) bool { return !buffer.WordRune(r) }) {
		return errors.New("the abbreviation is not a word")
	}
	return Body(body).wrong()
}

// Extension is a file name's ending, with its dot.
type Extension string

func (e Extension) wrong() error {
	if len(e) < 2 || e[0] != '.' || strings.ContainsAny(string(e), `/\*?`) {
		return errors.New(`an extension is written ".go"`)
	}
	return nil
}

func (m Moves) wrong() error {
	if m != MovesFiles && m != MovesFolders {
		return errors.New(`"movesFiles" is "files" or "folders"`)
	}
	return nil
}

func (f Feature) wrong() error {
	if !slices.Contains(Features, f) {
		names := make([]string, len(Features))
		for i, x := range Features {
			names[i] = string(x)
		}
		return errors.New("a server is asked for " + strings.Join(names, ", "))
	}
	return nil
}

// Glob is a pattern of file names: * is any text, ? a character.
type Glob string

// Match reports whether name fits g.
func (g Glob) Match(name string) bool { ok, _ := path.Match(string(g), name); return ok }

func (g Glob) wrong() error {
	if _, err := path.Match(string(g), ""); err != nil || g == "" || strings.Contains(string(g), "/") {
		return errors.New(`a pattern of names is written "*_test.go"`)
	}
	return nil
}
