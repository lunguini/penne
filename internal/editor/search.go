package editor

import (
	"regexp"
	"strings"

	"github.com/lunguini/penne/internal/buffer"
)

// SearchOptions are a search's toggles.
type SearchOptions struct {
	Case  bool // match case exactly
	Regex bool // the query is a regular expression (RE2 syntax)
	Word  bool // match whole words only
}

// Match is one occurrence: [From, To) within one line, with the submatch
// byte offsets (line-relative) a regex replacement expands from.
type Match struct {
	From, To buffer.Pos
	sub      []int
}

// Searcher finds a compiled query in text. Matches never span lines.
type Searcher struct {
	re    *regexp.Regexp
	regex bool
}

// NewSearcher compiles query; err reports an invalid regular expression
// (with Regex set) for the app to show. An empty query matches nothing.
func NewSearcher(query string, o SearchOptions) (*Searcher, error) {
	if query == "" {
		return &Searcher{}, nil
	}
	pat := query
	if !o.Regex {
		pat = regexp.QuoteMeta(query)
	}
	if o.Word {
		pat = `\b(?:` + pat + `)\b`
	}
	if !o.Case {
		pat = "(?i)" + pat
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return nil, err
	}
	return &Searcher{re: re, regex: o.Regex}, nil
}

// FindAll lists every match in t, in order, up to limit (truncated is true
// when it stopped there). Empty matches (a regex like "x*") are skipped.
func (s *Searcher) FindAll(t buffer.Text, limit int) (ms []Match, truncated bool) {
	if s.re == nil {
		return nil, false
	}
	for l := 0; l < t.Lines(); l++ {
		line := t.Line(l)
		for _, sub := range s.re.FindAllStringSubmatchIndex(line, -1) {
			if sub[0] == sub[1] {
				continue
			}
			if len(ms) == limit {
				return ms, true
			}
			ms = append(ms, Match{From: buffer.Pos{Line: l, Col: sub[0]}, To: buffer.Pos{Line: l, Col: sub[1]}, sub: sub})
		}
	}
	return ms, false
}

// Replacement is what replacing m with repl inserts: repl itself, or for a
// regex search repl with $1, ${name} expanded from the match.
func (s *Searcher) Replacement(t buffer.Text, m Match, repl string) string {
	if s.re == nil || !s.regex || m.sub == nil {
		return repl
	}
	return string(s.re.ExpandString(nil, repl, t.Line(m.From.Line), m.sub))
}

// At is the index of the first match at or after p, wrapping to 0; -1 when
// there are none.
func At(ms []Match, p buffer.Pos) int {
	if len(ms) == 0 {
		return -1
	}
	for i, m := range ms {
		if !m.From.Less(p) {
			return i
		}
	}
	return 0
}

// ReplaceRanges replaces each range [ms[i].From, ms[i].To) with texts[i]
// as one undo step, leaving one cursor after the first replacement. Ranges
// must be in text order and not overlap.
func (d *Doc) ReplaceRanges(ms []Match, texts []string) Edit {
	if len(ms) == 0 {
		return Edit{}
	}
	cs := make([]change, len(ms))
	for i, m := range ms {
		cs[i] = change{from: m.From, to: m.To, s: texts[i]}
	}
	return d.apply(cs, groupNone)
}

// isSingleLine reports text a find field can seed from (no line break).
func isSingleLine(s string) bool { return s != "" && !strings.Contains(s, "\n") }

// SeedQuery is the primary selection's text when it can seed a search (one
// line, not empty), else "".
func (d *Doc) SeedQuery() string {
	from, to, ok := d.Selection()
	if !ok {
		return ""
	}
	s := d.text.Slice(from, to)
	if !isSingleLine(s) {
		return ""
	}
	return s
}
