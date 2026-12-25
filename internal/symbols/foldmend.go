package symbols

import (
	"bytes"
	"slices"
	"sort"
	"strings"
)

// Half-typed code: a brace, quote or bracket not closed yet makes a tree
// that runs on over what follows, or breaks up around it. The indentation
// is right about most of the file then, so it has its say beside the query.

// shown is a range the indentation shows in a language with a fold query.
// It is sure where what follows it says that it ends there, and not where
// the statement may go on, as a signature over several lines does.
type shown struct {
	Fold
	sure bool
}

// standIns is the ranges the indentation shows, as a fold query would have
// them: the line that closes a block is hidden with it, and lines further
// in that no bracket, colon or keyword opens (an expression goes on there)
// are no block.
func (t *foldText) standIns(offside bool) map[int]shown {
	out := map[int]shown{}
	folds := t.indented(true)
	sort.Slice(folds, func(i, j int) bool { return folds[i].Start > folds[j].Start }) // what follows first
	for _, f := range folds {
		if t.literal[f.Start] {
			continue
		}
		next := f.End + 1
		for next < len(t.starts) && t.indent(next) < 0 {
			next++
		}
		var rest []byte
		closes := false
		if next < len(t.starts) && t.indent(next) == t.indent(f.Start) {
			rest, closes = afterCloser(t.line(next))
		}
		first := t.code(t.line(f.Start))
		s := shown{f, offside || closes}
		switch {
		case !closes:
			if !t.opens(first) {
				continue
			}
		case laterPart(string(rest)): // } else {
		case t.opens(rest): // it goes on: a signature's ") {" with its body, "}, {" by itself
			s.sure = false
			if body, ok := out[next]; ok && bytes.HasPrefix(bytes.TrimSpace(t.line(next)), []byte(")")) && !bytes.HasPrefix(rest, []byte(".")) {
				s = shown{Fold{Start: f.Start, End: body.End}, body.sure}
				if offside { // "):" is no block's own line
					delete(out, next)
				}
			}
		case !bytes.HasSuffix(first, []byte(":")): // what closes after a label (case x:) is what that is in
			s.End = next
		}
		out[f.Start] = s
	}
	for i := range t.starts {
		if _, ok := out[i]; ok || t.literal[i] || t.comments[i] || !bytes.HasSuffix(t.code(t.line(i)), []byte("{")) {
			continue
		}
		if end := t.switchEnd(i); end > i {
			out[i] = shown{Fold{Start: i, End: end}, true}
		}
	}
	return out
}

// switchEnd is the line that closes the switch line start opens, where its
// cases are as far in as itself (Go's way), or 0.
func (t *foldText) switchEnd(start int) int {
	own := t.indent(start)
	cases := false
	for i := start + 1; i < len(t.starts); i++ {
		in := t.indent(i)
		if in < 0 || in > own || t.comments[i] {
			if in > own && !cases {
				return 0
			}
			continue
		}
		line := bytes.TrimSpace(t.line(i))
		switch {
		case in < own:
			return 0
		case bytes.HasPrefix(line, []byte("case ")), bytes.HasPrefix(line, []byte("default:")):
			cases = true
		case cases && line[0] == '}':
			return i
		default:
			return 0
		}
	}
	return 0
}

// closers are the words that close a block, as a line's first.
var closers = []string{"end", "endif", "endef", "done", "fi", "esac"}

// afterCloser is what line has after the brackets, tag or word that close a
// block at its start, and whether it starts with one.
func afterCloser(line []byte) ([]byte, bool) {
	line = bytes.TrimSpace(line)
	if rest := bytes.TrimLeft(line, "}])"); len(rest) < len(line) {
		return bytes.TrimSpace(rest), true
	}
	if bytes.HasPrefix(line, []byte("</")) || bytes.HasPrefix(line, []byte("/>")) {
		return nil, true
	}
	word := line
	if i := bytes.IndexFunc(line, func(r rune) bool { return r < 'a' || r > 'z' }); i >= 0 {
		word = line[:i]
	}
	return line[len(word):], slices.Contains(closers, string(word))
}

// code is line without a comment at its end.
func (t *foldText) code(line []byte) []byte {
	if t.remark != "" {
		if i := bytes.Index(line, []byte(" "+t.remark)); i >= 0 {
			line = line[:i]
		}
	}
	return bytes.TrimSpace(line)
}

// opens reports a line whose end says that a block, or the rest of a list,
// follows.
func (t *foldText) opens(line []byte) bool {
	text := string(t.code(line))
	for _, end := range [...]string{"{", "(", "[", ",", ":", "=>", "->", " do", " then", "|"} {
		if strings.HasSuffix(text, end) && !strings.HasSuffix(text, "||") {
			return true
		}
	}
	return false
}

// lastOfHeader reports a range that starts on the last line of a statement's
// head written over several (an if's condition), and ends where that does.
func (t *foldText) lastOfHeader(f Fold, in map[int]shown) bool {
	for i := f.Start - 1; i >= 0 && t.indent(i) >= 0; i-- {
		if t.indent(i) < t.indent(f.Start) {
			return in[i].End == f.End && !t.opens(t.line(i))
		}
	}
	return false
}

// mended is what folds in a file whose tree has errors: the query's
// ranges, but the indentation's where it is sure, or where the query has
// none. Of two that cross, the query's is the one that ran on.
func (t *foldText) mended(query []Fold, offside bool) []Fold {
	type candidate struct {
		Fold
		query bool
	}
	in := t.standIns(offside)
	var all []candidate
	for _, f := range widest(query) {
		s, ok := in[f.Start]
		if ok && s.sure || t.indent(f.End) < t.indent(f.Start) && !t.lastOfHeader(f, in) {
			continue
		}
		delete(in, f.Start)
		all = append(all, candidate{f, true})
	}
	for _, s := range in {
		all = append(all, candidate{s.Fold, false})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Start < all[j].Start })
	drop := make([]bool, len(all))
	var around []int // the ranges the one looked at may be in
	for i, c := range all {
		for len(around) > 0 && all[around[len(around)-1]].End <= c.Start {
			around = around[:len(around)-1]
		}
		for len(around) > 0 && all[around[len(around)-1]].End < c.End {
			if outer := around[len(around)-1]; c.query && !all[outer].query {
				drop[i] = true
				break
			} else {
				drop[outer] = all[outer].query
				around = around[:len(around)-1]
			}
		}
		if !drop[i] {
			around = append(around, i)
		}
	}
	var folds []Fold
	for i, c := range all {
		if !drop[i] {
			folds = append(folds, c.Fold)
		}
	}
	return folds
}
