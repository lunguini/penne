package diff

import (
	"context"
	"unicode"
	"unicode/utf8"

	"github.com/lunguini/penne/internal/buffer"
)

// LongWords is the bytes from which two lines are not compared word by
// word: the token diff of minified code or a data dump costs more than its
// marks are worth.
const LongWords = 2048

// Words compares two versions of one line token by token (words, runs of
// space, single symbols) and returns the byte ranges that changed on each
// side, merged where they touch. ok is false when the lines share too
// little for marks to help (under 40% of the longer line's non-space
// text), or either is past LongWords: the whole line is the change.
func Words(a, b string) (ra, rb [][2]int, ok bool) {
	return WordsContext(context.Background(), a, b)
}

// WordsContext is Words with cancellation of its token diff.
func WordsContext(ctx context.Context, a, b string) (ra, rb [][2]int, ok bool) {
	if max(len(a), len(b)) >= LongWords {
		return nil, nil, false
	}
	ta, tb := tokens(a), tokens(b)
	sa, sb := make([]string, len(ta)), make([]string, len(tb))
	for i, t := range ta {
		sa[i] = a[t[0]:t[1]]
	}
	for i, t := range tb {
		sb[i] = b[t[0]:t[1]]
	}
	shared := 0
	add := func(rs [][2]int, r [2]int) [][2]int {
		if n := len(rs); n > 0 && rs[n-1][1] == r[0] {
			rs[n-1][1] = r[1]
			return rs
		}
		return append(rs, r)
	}
	ops := LinesContext(ctx, sa, sb)
	if ctx.Err() != nil {
		return nil, nil, false
	}
	for _, op := range ops {
		switch op.Kind {
		case Equal:
			for _, t := range ta[op.A0:op.A1] {
				shared += solid(a[t[0]:t[1]])
			}
		case Delete:
			ra = add(ra, [2]int{ta[op.A0][0], ta[op.A1-1][1]})
		case Insert:
			rb = add(rb, [2]int{tb[op.B0][0], tb[op.B1-1][1]})
		}
	}
	if ra != nil && rb != nil && shared*5 < max(solid(a), solid(b))*2 {
		return nil, nil, false
	}
	return ra, rb, true
}

// tokens splits s into words (letters, digits, _), runs of space, and
// single other runes, as byte ranges.
func tokens(s string) [][2]int {
	var out [][2]int
	class := func(r rune) int {
		switch {
		case buffer.WordRune(r):
			return 1
		case unicode.IsSpace(r):
			return 2
		}
		return 0
	}
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		c, j := class(r), i+n
		for c != 0 && j < len(s) {
			r2, n2 := utf8.DecodeRuneInString(s[j:])
			if class(r2) != c {
				break
			}
			j += n2
		}
		out = append(out, [2]int{i, j})
		i = j
	}
	return out
}

// solid counts s's bytes that are not space.
func solid(s string) int {
	n := 0
	for _, r := range s {
		if !unicode.IsSpace(r) {
			n += utf8.RuneLen(r)
		}
	}
	return n
}

// Pairs maps each removed line that a change replaces to the added line
// in its place (the k-th removed to the k-th added): the lines word
// marks compare.
func Pairs(ops []Op) map[int]int {
	out := map[int]int{}
	for i := 0; i+1 < len(ops); i++ {
		if ops[i].Kind != Delete || ops[i+1].Kind != Insert {
			continue
		}
		d, in := ops[i], ops[i+1]
		for k := range min(d.A1-d.A0, in.B1-in.B0) {
			out[d.A0+k] = in.B0 + k
		}
	}
	return out
}

// Unfold replaces the folds open chooses with the lines they hide.
func Unfold(rows []Row, open func(Row) bool) []Row {
	var out []Row
	for i, r := range rows {
		if r.Kind != Fold || !open(r) {
			if out != nil {
				out = append(out, r)
			}
			continue
		}
		if out == nil {
			out = append(make([]Row, 0, len(rows)+r.N), rows[:i]...)
		}
		for k := range r.N {
			out = append(out, Row{Kind: Same, A: r.A + k, B: r.B + k})
		}
	}
	if out == nil {
		return rows
	}
	return out
}
