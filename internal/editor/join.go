package editor

import (
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/buffer"
)

// JoinRules say how a language's lines join beyond the plain case.
type JoinRules struct {
	// LineComment is the language's line-comment prefix ("" when it has
	// none): joining two comment lines drops the second's.
	LineComment string
	// BlockStar: a block comment's lines begin with "*", which joining drops.
	BlockStar bool
	// Quotes are the quote characters whose string literals, joined across a
	// "+", become one: "a" + "b" is "ab".
	Quotes string
}

// JoinLines joins each selection's line with the next one, or the lines a
// multi-line selection covers into one: the line break and the next line's
// leading blanks go for one space, none beside an opening or closing
// bracket, and a comment's prefix or a string literal's quote and "+" go
// with them (IntelliJ's ⌃⇧J). Selections that share a line join it once.
// The caret ends where the last line break was.
func (d *View) JoinLines(rules JoinRules) Edit {
	type group struct{ first, last int }
	spans := make([]group, len(d.sels))
	last := d.text.Lines() - 1
	for i, sel := range d.sels {
		a, b := lineSpan(sel)
		if a == b {
			b = a + 1
		}
		spans[i] = group{a, min(b, last)}
	}
	// Selections sharing a line join it once: one selection stands for them.
	var kept []Sel
	var cs []change
	primary := 0
	for k := 0; k < len(spans); {
		g := spans[k]
		j := k + 1
		for ; j < len(spans) && spans[j].first <= g.last; j++ {
			g.last = max(g.last, spans[j].last)
		}
		if k <= d.primary && d.primary < j {
			primary = len(kept)
		}
		kept = append(kept, d.sels[k])
		at := buffer.Pos{Line: g.first}
		if g.last <= g.first {
			cs = append(cs, change{from: at, to: at, noop: true})
		} else {
			joined, back := d.joined(g.first, g.last, rules)
			cs = append(cs, change{from: at, to: buffer.Pos{Line: g.last, Col: len(d.text.Line(g.last))}, s: joined, back: back})
		}
		k = j
	}
	if !slices.ContainsFunc(cs, func(c change) bool { return !c.noop }) {
		return Edit{}
	}
	d.sels, d.primary = kept, primary
	return d.apply(cs, groupNone)
}

// joined is lines first..last as one line, and how many bytes from its end
// the last join was.
func (d *View) joined(first, last int, rules JoinRules) (text string, back int) {
	text = d.text.Line(first)
	at := len(text)
	for l := first + 1; l <= last; l++ {
		text, at = joinPair(text, d.text.Line(l), rules)
	}
	return text, len(text) - at
}

// joinPair is left followed by right as one line, and where in it they
// meet.
func joinPair(left, right string, rules JoinRules) (string, int) {
	l, r := strings.TrimRight(left, " \t"), strings.TrimLeft(right, " \t")
	switch {
	case r == "":
		return l, len(l)
	case l == "":
		return left + r, len(left)
	}
	trimmed := strings.TrimLeft(l, " \t")
	if c := rules.LineComment; c != "" && strings.HasPrefix(trimmed, c) && strings.HasPrefix(r, c) {
		if r = strings.TrimLeft(strings.TrimPrefix(r, c), " \t"); r == "" {
			return l, len(l)
		}
		return l + " " + r, len(l)
	}
	if rules.BlockStar && (strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*")) &&
		!strings.HasSuffix(l, "*/") && strings.HasPrefix(r, "*") && !strings.HasPrefix(r, "*/") {
		if r = strings.TrimLeft(r[1:], " \t"); r == "" {
			return l, len(l)
		}
		return l + " " + r, len(l)
	}
	if plus, ok := strings.CutSuffix(l, "+"); ok {
		quoted := strings.TrimRight(plus, " \t")
		for _, q := range rules.Quotes {
			if strings.HasSuffix(quoted, string(q)) && strings.HasPrefix(r, string(q)) && len(quoted) > 1 {
				head := quoted[:len(quoted)-1]
				return head + r[1:], len(head)
			}
		}
	}
	sep := " "
	if strings.HasSuffix(l, "(") || strings.HasSuffix(l, "[") || strings.ContainsAny(r[:1], ")],;") {
		sep = ""
	}
	return l + sep + r, len(l)
}
