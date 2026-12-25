// Package fuzzy ranks paths against a typed query the way quick-open
// pickers do: the query's characters must appear in order (case-folded),
// and matches score higher when they are contiguous, start words, or fall
// in the file name rather than its folders.
package fuzzy

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Scoring weights. A matched character is worth scoreMatch; boundaries and
// runs add to it; gaps between matched characters cost.
const (
	scoreMatch       = 16
	bonusBoundary    = 10 // after a separator, or at the start
	bonusSeparator   = 8  // after '_', '-', '.', ' '
	bonusCamel       = 8  // a capital after a lower-case letter
	bonusConsecutive = 8
	penaltyGapStart  = 3
	penaltyGapMax    = 10
	bonusBasename    = 20 // the whole match is in the file name
	bonusStem        = 30 // the query is the file name without extension
	bonusExactName   = 40 // the query is the whole file name
)

// Match reports whether query's characters appear in target in order,
// ignoring case, with a score (higher is better) and the matched rune
// indexes into target. An empty query matches everything with score 0.
func Match(query, target string) (score int, pos []int, ok bool) {
	return NewMatcher(query).Match(target)
}

// Matcher matches one query against many targets.
type Matcher struct {
	q []rune
	m matcher
}

// NewMatcher returns the Matcher of query.
func NewMatcher(query string) *Matcher { return &Matcher{q: foldRunes(query)} }

// Match is Match of the matcher's query.
func (m *Matcher) Match(target string) (score int, pos []int, ok bool) {
	if len(m.q) == 0 {
		return 0, nil, true
	}
	return m.m.match(m.q, target)
}

// Words reports whether each word of query is in target as one run of
// characters, or as runs that start words of target one after another ("gtf" and
// "gotofile" in "Go to File"), in order, ignoring case: a match for
// phrases, where letters scattered through them mean nothing.
func Words(query, target string) bool {
	t := []rune(target)
	for word := range strings.FieldsSeq(query) {
		q := foldRunes(word)
		if !contains(t, q) && !wordRuns(t, q) {
			return false
		}
	}
	return true
}

func contains(t, folded []rune) bool {
	for i := 0; i+len(folded) <= len(t); i++ {
		if foldEqual(t[i:i+len(folded)], folded) {
			return true
		}
	}
	return false
}

// wordRuns matches q to t in runs that start words, each in the word after
// the one before it. ends[i] is whether the q taken so far can end just
// before t[i].
func wordRuns(t, q []rune) bool {
	ends, next := make([]bool, len(t)+1), make([]bool, len(t)+1)
	for k, r := range q {
		clear(next)
		found := false
		here := false // whether a shorter match ends in the word before this place
		for i := range t {
			here = here || ends[i]
			start := boundary(t, i) > 0
			if fold(t[i]) == r && (ends[i] || start && (here || k == 0)) {
				next[i+1], found = true, true
			}
			if start {
				here = false
			}
		}
		if !found {
			return false
		}
		ends, next = next, ends
	}
	return true
}

// matcher reuses its rune buffer across targets (Rank matches thousands).
type matcher struct {
	t    []rune
	a, b []int32
}

func (m *matcher) match(q []rune, target string) (score int, pos []int, ok bool) {
	score, best, ok := m.score(q, target)
	if !ok {
		return 0, nil, false
	}
	pos = make([]int, len(best))
	for i, p := range best {
		pos[i] = int(p)
	}
	return score, pos, true
}

// score is match without copying the positions out; best aliases the
// matcher's buffers until the next call.
func (m *matcher) score(q []rune, target string) (score int, best []int32, ok bool) {
	if !subsequence(q, target) {
		return 0, nil, false
	}
	m.t = m.t[:0]
	for _, r := range target {
		m.t = append(m.t, r)
	}
	t := m.t
	base := strings.LastIndexByte(target, '/') + 1
	baseRune := utf8.RuneCountInString(target[:base])

	best, ok = window(q, t, 0, m.grow(&m.a, len(q)))
	if !ok {
		return 0, nil, false
	}
	score = scorePositions(q, t, best, baseRune)
	if baseRune > 0 && int(best[0]) < baseRune {
		if bp, bok := window(q, t, baseRune, m.grow(&m.b, len(q))); bok {
			if bs := scorePositions(q, t, bp, baseRune); bs > score {
				score, best = bs, bp
			}
		}
	}
	return score, best, true
}

// subsequence is the allocation-free pre-check most targets fail.
func subsequence(q []rune, target string) bool {
	qi := 0
	for _, r := range target {
		if fold(r) == q[qi] {
			qi++
			if qi == len(q) {
				return true
			}
		}
	}
	return false
}

// window finds the match ending earliest at or after lo, then walks back
// from that end to the latest start, which keeps the match tight.
func window(q, t []rune, lo int, pos []int32) ([]int32, bool) {
	qi, end := 0, -1
	for i := lo; i < len(t); i++ {
		if fold(t[i]) == q[qi] {
			qi++
			if qi == len(q) {
				end = i
				break
			}
		}
	}
	if end < 0 {
		return nil, false
	}
	qi = len(q) - 1
	for i := end; i >= lo && qi >= 0; i-- {
		if fold(t[i]) == q[qi] {
			pos[qi] = int32(i)
			qi--
		}
	}
	return pos, true
}

func (m *matcher) grow(buf *[]int32, n int) []int32 {
	if cap(*buf) < n {
		*buf = make([]int32, n)
	}
	return (*buf)[:n]
}

func scorePositions(q, t []rune, pos []int32, baseRune int) int {
	score := 0
	for k, p := range pos {
		score += scoreMatch
		p := int(p)
		b := boundary(t, p)
		if k == 0 {
			score += 2 * b
			continue
		}
		prev := int(pos[k-1])
		if p == prev+1 {
			score += max(b, bonusConsecutive)
			continue
		}
		score += b - min(penaltyGapStart+p-prev-2, penaltyGapMax)
	}
	if int(pos[0]) >= baseRune {
		score += bonusBasename
		name := t[baseRune:]
		switch {
		case foldEqual(name, q):
			score += bonusExactName
		case foldEqual(stem(name), q):
			score += bonusStem
		}
	}
	return score
}

func boundary(t []rune, i int) int {
	if i == 0 {
		return bonusBoundary
	}
	prev, cur := t[i-1], t[i]
	switch {
	case prev == '/' || prev == '\\':
		return bonusBoundary
	case prev == '_' || prev == '-' || prev == '.' || prev == ' ':
		return bonusSeparator
	case unicode.IsLower(prev) && unicode.IsUpper(cur):
		return bonusCamel
	}
	return 0
}

func stem(name []rune) []rune {
	if i := slices.Index(name, '.'); i > 0 {
		return name[:i]
	}
	return name
}

func foldEqual(a, folded []rune) bool {
	if len(a) != len(folded) {
		return false
	}
	for i, r := range a {
		if fold(r) != folded[i] {
			return false
		}
	}
	return true
}

func fold(r rune) rune {
	if r < utf8.RuneSelf {
		if 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r
	}
	return unicode.ToLower(r)
}

func foldRunes(s string) []rune {
	rs := []rune(s)
	for i, r := range rs {
		rs[i] = fold(r)
	}
	return rs
}

// Hit is one ranked item: its index in the input, score, and matched rune
// positions.
type Hit struct {
	Index, Score int
	Pos          []int
}

// Rank matches query against items and returns the hits best first (ties:
// shorter item, then input order), at most limit of them (all when limit
// <= 0). An empty query returns the items in input order.
func Rank(query string, items []string, limit int) []Hit {
	if limit <= 0 || limit > len(items) {
		limit = len(items)
	}
	if query == "" {
		hits := make([]Hit, limit)
		for i := range hits {
			hits[i].Index = i
		}
		return hits
	}
	var hits []Hit
	var m matcher
	q := foldRunes(query)
	for i, it := range items {
		if s, _, ok := m.score(q, it); ok {
			hits = append(hits, Hit{Index: i, Score: s})
		}
	}
	slices.SortFunc(hits, func(a, b Hit) int {
		if a.Score != b.Score {
			return b.Score - a.Score
		}
		if la, lb := len(items[a.Index]), len(items[b.Index]); la != lb {
			return la - lb
		}
		return a.Index - b.Index
	})
	hits = hits[:min(limit, len(hits))]
	for i := range hits {
		_, hits[i].Pos, _ = m.match(q, items[hits[i].Index])
	}
	return hits
}
