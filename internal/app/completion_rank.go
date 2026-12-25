package app

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/fuzzy"
)

// How suggestions rank, as IntelliJ ranks them: templates (live and
// postfix) go below the source's own items unless the word typed is a
// template's key whole. Then the word typed must match
// an item's filter text in order (fuzzy, case-folded). Of the matches,
// the whole text typed beats a prefix that matches case and all, which
// beats a prefix that matches only folded, which beats any other match; within that, items chosen before in
// this language (more often and lately: launchBonus over the accepted
// history) go first, then the one the source preselects, then what is
// nearer the caret (the enclosing definition, then the file; of prefixes
// that match case and all, this goes before the preselected), then a name
// that starts with an underscore below the others (a library's own, such as
// Pinia's _customProperties; not once one is typed), then letters whose case
// matches, then (for a fuzzy match) a better fuzzy score, and
// last the source's own order (a server's sortText).

// Locality: where a fallback word was seen.
const (
	localElsewhere = iota
	localFile      // in the file being edited
	localScope     // in the definition the caret is in
)

// acceptedLimit bounds a language's history of chosen suggestions.
const acceptedLimit = 200

// matchClass is how word matches target: 4 all of it, 3 a prefix with
// its case, 2 a prefix folded, 1 any other match (0: the word is empty).
func matchClass(word, target string) int {
	switch {
	case word == "":
		return 0
	case target == word:
		return 4
	case strings.HasPrefix(target, word):
		return 3
	case len(target) >= len(word) && utf8.ValidString(target[:len(word)]) && strings.EqualFold(target[:len(word)], word):
		return 2
	}
	return 1
}

// casedLetters counts the matched letters of target (at rune positions
// pos) whose case is word's.
func casedLetters(word, target string, pos []int) int {
	q, t := []rune(word), []rune(target)
	n := 0
	for k, p := range pos {
		if k < len(q) && p < len(t) && q[k] == t[p] {
			n++
		}
	}
	return n
}

// rankCompletion ranks items by word (their order is the source's), each by
// what of it the item would replace (completionItem.skip), with accepted the language's history of chosen labels, most recent first.
// It reads only its arguments, so it runs off the loop.
func rankCompletion(items []completionItem, word string, accepted []string) []fuzzy.Hit {
	type ranked struct {
		hit                              fuzzy.Hit
		tier, class, usage, local, cased int
		preselect, private               bool
	}
	out := make([]ranked, 0, len(items))
	matchers := map[int]*fuzzy.Matcher{} // by skip: one, or few
	all := word
	for i := range items {
		it := &items[i]
		if it.skip > len(all) {
			continue // the caret went back before what it replaces
		}
		word, m := all[it.skip:], matchers[it.skip]
		if m == nil {
			m = fuzzy.NewMatcher(word)
			matchers[it.skip] = m
		}
		target := orLabel(it.filter, *it)
		score, pos, ok := m.Match(target)
		if !ok {
			continue
		}
		class := matchClass(word, target)
		if class != 1 {
			score = 0 // a prefix: the source's order decides, not the letters' spread
		}
		tier := 1
		if it.template && class != 4 {
			tier = 0
		}
		out = append(out, ranked{
			hit:  fuzzy.Hit{Index: i, Score: score, Pos: pos},
			tier: tier, class: class, usage: launchBonus(accepted, it.label), local: it.local,
			cased: casedLetters(word, target, pos), preselect: it.preselect,
			private: strings.HasPrefix(target, "_") && !strings.HasPrefix(word, "_"),
		})
	}
	slices.SortStableFunc(out, func(a, b ranked) int {
		switch {
		case a.tier != b.tier:
			return b.tier - a.tier
		case a.class != b.class:
			return b.class - a.class
		case a.usage != b.usage:
			return b.usage - a.usage
		case a.class == 3 && a.local != b.local: // used near, as typed: over what the server would pick
			return b.local - a.local
		case a.preselect != b.preselect:
			if a.preselect {
				return -1
			}
			return 1
		case a.local != b.local:
			return b.local - a.local
		case a.private != b.private:
			if a.private {
				return 1
			}
			return -1
		case a.cased != b.cased:
			return b.cased - a.cased
		}
		return b.hit.Score - a.hit.Score // then the source's order (stable)
	})
	hits := make([]fuzzy.Hit, len(out))
	for i, r := range out {
		hits[i] = r.hit
	}
	return hits
}

// nearLines is how far from the caret a name counts as used near it.
const nearLines = 200

// markNear notes which of items, a server's, are names in the lines around
// pos. It runs off the loop.
func markNear(items []completionItem, text buffer.Text, pos buffer.Pos) {
	used := map[string]bool{}
	for i := max(pos.Line-nearLines, 0); i < min(pos.Line+nearLines+1, text.Lines()); i++ {
		line := text.Line(i)
		for col := 0; col < len(line); {
			end := wordEnd(line, col)
			if end == col {
				_, n := utf8.DecodeRuneInString(line[col:])
				col += n
				continue
			}
			if i != pos.Line || pos.Col < col || pos.Col > end { // not the word being typed
				used[line[col:end]] = true
			}
			col = end
		}
	}
	for i := range items {
		if it := &items[i]; it.local == localElsewhere && !it.template && used[orLabel(it.filter, *it)] {
			it.local = localFile
		}
	}
}

// bareKeyword reports word as one of lang's that a line may end with: Enter
// after it starts a new line, whatever is suggested.
func bareKeyword(lang, word string) bool {
	if lang == langVue {
		lang = langTypeScript // what its template's expressions and its script are written in
	}
	return slices.Contains(described(lang).Keywords, word)
}

// rememberAccepted puts label at the front of lang's history of chosen
// suggestions, kept with the workspace and bounded.
func (s *State) rememberAccepted(lang, label string) {
	if lang == "" || label == "" {
		return
	}
	if s.accepted == nil {
		s.accepted = map[string][]string{}
	}
	h := slices.Insert(s.accepted[lang], 0, strings.Clone(label)) // its own: the item's is a part of the server's whole answer
	s.accepted[lang] = h[:min(len(h), acceptedLimit)]
}

// cloneHistory copies a history by language (nil when empty).
func cloneHistory(h map[string][]string) map[string][]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string][]string, len(h))
	for lang, labels := range h {
		out[lang] = slices.Clone(labels[:min(len(labels), acceptedLimit)])
	}
	return out
}
