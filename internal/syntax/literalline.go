package syntax

import "strings"

// lexicon is what the line-bound check of a language needs to know: its
// literals that run over lines (the check gives up near them) and the
// quirks that make a line's quotes unreliable.
type lexicon struct {
	// multi are the texts that open a comment or string running over
	// several lines; one before the caret leaves the answer to the parse.
	multi []string
	// tick says what a backtick is: a raw string of its own line (Go), a
	// template (JavaScript: not read here) or nothing.
	tick tickKind
	// directive: a line starting with # is a preprocessor line, whose
	// <angle> names read as strings.
	directive bool
	// slash: a lone "/" may start a regular expression holding any quote.
	slash bool
}

type tickKind int

const (
	tickNone tickKind = iota
	tickRaw
	tickTemplate
)

// lexicons are the languages whose double and single quoted strings end on
// their line (Rust, the shell, SQL and Ruby run them over lines), so the
// text before the caret on its line says whether it is in a comment or a
// string, unless a multi-line construct comes first.
var lexicons = map[string]lexicon{
	"go":         {multi: []string{"/*"}, tick: tickRaw},
	"c":          {multi: []string{"/*", `R"`}, directive: true},
	"cpp":        {multi: []string{"/*", `R"`}, directive: true},
	"java":       {multi: []string{"/*", `"""`}},
	"python":     {multi: []string{`"""`, `'''`}},
	"javascript": {multi: []string{"/*"}, tick: tickTemplate, slash: true},
	"typescript": {multi: []string{"/*"}, tick: tickTemplate, slash: true},
	"tsx":        {multi: []string{"/*"}, tick: tickTemplate, slash: true},
}

// LiteralOnLine says what the character before the caret at byte column
// col of line is in: InComment, InString, or "" for code, by reading the
// line alone (earlier are the lines above it, only checked for what could
// carry a literal over to this one). ok is false where it cannot tell:
// a language not listed, a block comment, raw or triple-quoted string near,
// a line continued by a backslash, a quote left open, a lone slash in
// JavaScript, the line's start. The answer is the parse's, which is
// 8-15 ms on a window cut through a function (see Enter's budget) against
// microseconds here.
func LiteralOnLine(language string, earlier []string, line string, col int) (kind string, ok bool) {
	lang := strings.ToLower(strings.TrimSpace(language))
	lx, listed := lexicons[lang]
	if !listed || col <= 0 {
		return "", false
	}
	col = min(col, len(line))
	for _, l := range earlier {
		if lx.carries(l) {
			return "", false
		}
	}
	if lx.opensMany(line[:col]) { // its own backticks and quotes are read below
		return "", false
	}
	if lx.directive && strings.HasPrefix(strings.TrimLeft(line, " \t"), "#") {
		return "", false
	}
	comment, _ := LineComment(lang)
	for i := 0; i < col; {
		c := line[i]
		switch {
		case comment != "" && strings.HasPrefix(line[i:], comment):
			return InComment, true
		case c == '"' || c == '\'' || c == '`' && lx.tick == tickRaw:
			end := closing(line, i)
			if end < 0 {
				return "", false // a string left open, or a digit separator
			}
			if col-1 <= end {
				return InString, true
			}
			i = end + 1
		case c == '`' && lx.tick == tickTemplate:
			return "", false
		case c == '/' && lx.slash:
			return "", false
		default:
			i++
		}
	}
	return "", true
}

// carries reports whether line holds what opens a literal running over
// lines, or ends in a backslash that continues it, or leaves a raw string
// open (an odd number of backticks).
func (lx lexicon) carries(line string) bool {
	if strings.HasSuffix(line, `\`) || lx.opensMany(line) {
		return true
	}
	switch lx.tick {
	case tickRaw:
		return strings.Count(line, "`")%2 == 1
	case tickTemplate:
		return strings.Contains(line, "`")
	}
	return false
}

// opensMany reports whether text holds what opens a comment or string
// running over lines.
func (lx lexicon) opensMany(text string) bool {
	for _, m := range lx.multi {
		if strings.Contains(text, m) {
			return true
		}
	}
	return false
}

// closing is the index of the quote that ends the string opened at i, or
// -1; a backslash escapes the next character except in a raw string.
func closing(line string, i int) int {
	q := line[i]
	for j := i + 1; j < len(line); j++ {
		switch {
		case line[j] == '\\' && q != '`':
			j++
		case line[j] == q:
			return j
		}
	}
	return -1
}
