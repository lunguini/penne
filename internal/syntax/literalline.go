package syntax

import (
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/lang"
)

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
	l := lang.For(language)
	lx := lexicon{l.Strings, l.Comments.BlockComment}
	if !lx.EndOnLine || col <= 0 {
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
	if lx.Preprocessor && strings.HasPrefix(strings.TrimLeft(line, " \t"), "#") {
		return "", false
	}
	comment := string(l.Comments.LineComment)
	for i := 0; i < col; {
		c := line[i]
		switch {
		case comment != "" && strings.HasPrefix(line[i:], comment):
			return InComment, true
		case c == '"' || c == '\'' || c == '`' && lx.Backtick == lang.Raw:
			end := closing(line, i)
			if end < 0 {
				return "", false // a string left open, or a digit separator
			}
			if col-1 <= end {
				return InString, true
			}
			i = end + 1
		case c == '`' && lx.Backtick == lang.Template:
			return "", false
		case c == '/' && lx.Regex:
			return "", false
		default:
			i++
		}
	}
	return "", true
}

// lexicon is what the check needs to know of a language: how its strings
// read, and its block comment, which may run over lines too.
type lexicon struct {
	lang.Strings
	block []string
}

// carries reports whether line holds what opens a literal running over
// lines, or ends in a backslash that continues it, or leaves a raw string
// open (an odd number of backticks).
func (lx lexicon) carries(line string) bool {
	if strings.HasSuffix(line, `\`) || lx.opensMany(line) {
		return true
	}
	switch lx.Backtick {
	case lang.Raw:
		return strings.Count(line, "`")%2 == 1
	case lang.Template:
		return strings.Contains(line, "`")
	}
	return false
}

// opensMany reports whether text holds what opens a comment or string
// running over lines.
func (lx lexicon) opensMany(text string) bool {
	return len(lx.block) > 0 && strings.Contains(text, lx.block[0]) ||
		slices.ContainsFunc(lx.Multiline, func(m string) bool { return strings.Contains(text, m) })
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
