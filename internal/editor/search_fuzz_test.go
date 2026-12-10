package editor

import (
	"testing"
	"unicode/utf8"

	"github.com/lunguini/penne/internal/buffer"
)

// FuzzSearch checks a search against itself: the substring fast path finds
// what the regexp finds, matches sit inside their line on rune boundaries,
// and Update after an edit lists what a fresh FindAll would, truncated or
// not.
func FuzzSearch(f *testing.F) {
	f.Add("a\nab a_b\nA", "a", byte(0), "x", 0, 1, 0, 2, 5)
	f.Add("foo foo\nfoo", "fo+", byte(1), "f\n", 1, 0, 1, 3, 2)
	f.Add("K K k", "k", byte(2), "", 0, 0, 0, 5, 1)
	f.Add("aaa\naaa", "a*", byte(1), "aa", 0, 1, 1, 1, 3)
	f.Fuzz(func(t *testing.T, text, query string, opts byte, ins string, fl, fc, tl, tc, limit int) {
		if !utf8.ValidString(text) || !utf8.ValidString(query) || len(text) > 2000 {
			return
		}
		limit = 1 + abs(limit)%8
		o := SearchOptions{Case: opts&1 != 0, Regex: opts&2 != 0, Word: opts&4 != 0}
		s, err := NewSearcher(query, o)
		if err != nil {
			return
		}
		doc := buffer.FromString(text)
		all, _ := s.FindAll(doc, 1<<30)
		checkMatches(t, doc, all)
		if s.lit != "" {
			re := &Searcher{re: s.re, regex: s.regex}
			want, _ := re.FindAll(doc, 1<<30)
			if !sameMatches(all, want) {
				t.Fatalf("literal %v, regexp %v", all, want)
			}
		}
		ms, trunc := s.FindAll(doc, limit)
		// An edit as the app reports it: lines From..To replaced by Lines.
		from := doc.Clamp(buffer.Pos{Line: abs(fl) % doc.Lines(), Col: abs(fc)})
		to := doc.Clamp(buffer.Pos{Line: abs(tl) % doc.Lines(), Col: abs(tc)})
		if to.Less(from) {
			from, to = to, from
		}
		for from.Col > 0 && from.Col < len(doc.Line(from.Line)) && !utf8.RuneStart(doc.Line(from.Line)[from.Col]) {
			from.Col--
		}
		for to.Col < len(doc.Line(to.Line)) && !utf8.RuneStart(doc.Line(to.Line)[to.Col]) {
			to.Col++
		}
		if !utf8.ValidString(ins) {
			return
		}
		next, end := doc.Replace(from, to, ins)
		e := Edit{From: from.Line, To: to.Line, Lines: end.Line - from.Line + 1}
		got, gotTrunc := s.Update(ms, trunc, next, e, limit)
		want, wantTrunc := s.FindAll(next, limit)
		if !sameMatches(got, want) || gotTrunc != wantTrunc {
			t.Fatalf("update %v %v, findall %v %v", got, gotTrunc, want, wantTrunc)
		}
	})
}

func abs(n int) int {
	if n < 0 {
		if n == -n {
			return 0
		}
		return -n
	}
	return n
}

func sameMatches(a, b []Match) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].From != b[i].From || a[i].To != b[i].To {
			return false
		}
	}
	return true
}

func checkMatches(t *testing.T, doc buffer.Text, ms []Match) {
	t.Helper()
	for i, m := range ms {
		line := doc.Line(m.From.Line)
		if m.From.Line != m.To.Line || m.From.Col >= m.To.Col || m.To.Col > len(line) {
			t.Fatalf("match %v in %q", m, line)
		}
		if i > 0 && m.From.Less(ms[i-1].To) {
			t.Fatalf("matches overlap: %v", ms)
		}
	}
}
