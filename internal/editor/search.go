package editor

import (
	"regexp"
	"slices"
	"sort"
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

	// A plain-text query also searches as a substring (much faster than
	// the regexp on long files): lit is the query, lower-cased when
	// folding; ASCII lines only, since the regexp's Unicode case folding
	// (K matches the Kelvin sign) differs from ASCII folding.
	lit  string
	fold bool
	word bool
}

// A Searcher is immutable once built, so one can search on another
// goroutine while the app keeps using it.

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
	sr := &Searcher{re: re, regex: o.Regex}
	if !o.Regex && isASCII(query) {
		sr.lit, sr.fold, sr.word = query, !o.Case, o.Word
		if sr.fold {
			sr.lit = strings.ToLower(query)
		}
	}
	return sr, nil
}

// FindAll lists every match in t, in order, up to limit (truncated is true
// when it stopped there). Empty matches (a regex like "x*") are skipped.
func (s *Searcher) FindAll(t buffer.Text, limit int) (ms []Match, truncated bool) {
	if s.re == nil {
		return nil, false
	}
	var low []byte
	for l := 0; l < t.Lines(); l++ {
		ms = s.appendLine(ms, t, l, &low)
		if len(ms) > limit {
			return ms[:limit], true
		}
	}
	return ms, false
}

// Update returns what FindAll(t, limit) would after edit e, given ms and
// truncated, FindAll's result before it: the edited lines are searched
// again and the matches below them shift, so the cost follows the edit,
// not the file. When the list was truncated (the first limit matches), an
// edit past its last match changes nothing, and otherwise the search
// continues from the edge of what is known until the list is full again.
func (s *Searcher) Update(ms []Match, truncated bool, t buffer.Text, e Edit, limit int) ([]Match, bool) {
	if s.re == nil {
		return nil, false
	}
	if e.Lines == 0 { // the zero Edit: nothing changed (a real edit leaves a line)
		return ms, truncated
	}
	// resume is the first line (new coordinates) whose matches are not
	// all known: none for a complete list.
	resume := -1
	if truncated {
		last := ms[len(ms)-1].From.Line
		switch {
		case last < e.From:
			// The listed matches stand, but whether more follow is only known
			// by looking: from the last listed line, which may be cut short.
			out := ms[:sort.Search(len(ms), func(i int) bool { return ms[i].From.Line >= last })]
			return s.fill(slices.Clone(out), t, last, limit)
		case last > e.To:
			resume = last + e.Delta() // that line may have been cut short
		default:
			resume = e.From + e.Lines // the edited lines are searched in full
		}
	}
	a := sort.Search(len(ms), func(i int) bool { return ms[i].From.Line >= e.From })
	b := sort.Search(len(ms), func(i int) bool { return ms[i].From.Line > e.To })
	delta := e.Delta()
	out := make([]Match, 0, len(ms)-(b-a)+e.Lines)
	out = append(out, ms[:a]...)
	var low []byte
	for l := e.From; l < e.From+e.Lines && l < t.Lines(); l++ {
		out = s.appendLine(out, t, l, &low)
	}
	for _, m := range ms[b:] {
		m.From.Line += delta
		m.To.Line += delta
		if resume >= 0 && m.From.Line >= resume {
			break
		}
		out = append(out, m)
	}
	if resume < 0 {
		resume = t.Lines()
	}
	return s.fill(out, t, resume, limit)
}

// fill continues a search from line l until it has more than limit
// matches (truncating to limit) or reaches the end.
func (s *Searcher) fill(out []Match, t buffer.Text, l, limit int) ([]Match, bool) {
	var low []byte
	for ; l < t.Lines() && len(out) <= limit; l++ {
		out = s.appendLine(out, t, l, &low)
	}
	if len(out) > limit {
		return out[:limit], true
	}
	return out, false
}

// appendLine appends line l's matches; low is scratch for case folding.
func (s *Searcher) appendLine(ms []Match, t buffer.Text, l int, low *[]byte) []Match {
	line := t.Line(l)
	if s.lit != "" && isASCII(line) {
		return s.appendLiteral(ms, line, l, low)
	}
	for _, sub := range s.re.FindAllStringSubmatchIndex(line, -1) {
		if sub[0] != sub[1] {
			ms = append(ms, Match{From: buffer.Pos{Line: l, Col: sub[0]}, To: buffer.Pos{Line: l, Col: sub[1]}, sub: sub})
		}
	}
	return ms
}

// appendLiteral finds lit in an ASCII line: leftmost, non-overlapping, and
// for a whole-word search only where \b would hold at both ends (the word
// test the regexp uses: ASCII letters, digits, '_').
func (s *Searcher) appendLiteral(ms []Match, line string, l int, low *[]byte) []Match {
	hay := line
	if s.fold {
		b := append((*low)[:0], line...) //nolint:gocritic // reuses the caller's buffer on purpose
		for i, c := range b {
			if 'A' <= c && c <= 'Z' {
				b[i] = c + 'a' - 'A'
			}
		}
		*low = b
		hay = string(b)
	}
	for at := 0; at <= len(hay)-len(s.lit); {
		i := strings.Index(hay[at:], s.lit)
		if i < 0 {
			break
		}
		from, to := at+i, at+i+len(s.lit)
		if s.word && (!wordBoundary(line, from) || !wordBoundary(line, to)) {
			at = from + 1
			continue
		}
		ms = append(ms, Match{From: buffer.Pos{Line: l, Col: from}, To: buffer.Pos{Line: l, Col: to}})
		at = to
	}
	return ms
}

// wordBoundary is RE2's \b at byte i of an ASCII line.
func wordBoundary(line string, i int) bool {
	before := i > 0 && isWordByte(line[i-1])
	after := i < len(line) && isWordByte(line[i])
	return before != after
}

func isWordByte(c byte) bool {
	return c == '_' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Replacement is what replacing m with repl inserts: repl itself, or for a
// regex search repl with $1, ${name} expanded from the match.
func (s *Searcher) Replacement(t buffer.Text, m Match, repl string) string {
	return s.ReplacementIn(t.Line(m.From.Line), m, repl)
}

// ReplacementIn is Replacement for m found in line (the text of its line):
// a match kept apart from its text (a Find in Files hit) expands from it.
func (s *Searcher) ReplacementIn(line string, m Match, repl string) string {
	if s.re == nil || !s.regex || m.sub == nil {
		return repl
	}
	return string(s.re.ExpandString(nil, repl, line, m.sub))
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
// as one undo step. Ranges must be in text order and not overlap. By
// default it leaves one cursor after the first replacement; keepSelections
// instead moves every selection endpoint with the edits.
func (d *View) ReplaceRanges(ms []Match, texts []string, keepSelections bool) Edit {
	if len(ms) == 0 {
		return Edit{}
	}
	if len(ms) != len(texts) {
		panic("editor: ReplaceRanges needs one text per range")
	}
	cs := make([]change, len(ms))
	for i, m := range ms {
		cs[i] = change{from: m.From, to: m.To, s: texts[i]}
	}
	return d.applyChanges(cs, groupNone, keepSelections)
}

// isSingleLine reports text a find field can seed from (no line break).
func isSingleLine(s string) bool { return s != "" && !strings.Contains(s, "\n") }

// SeedQuery is the primary selection's text when it can seed a search (one
// line, not empty), else "".
func (d *View) SeedQuery() string {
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
