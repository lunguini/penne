package app

import (
	"slices"
	"strings"
	"unicode/utf8"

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
// nearer the caret (the enclosing definition, then the file), then letters
// whose case matches, then (for a fuzzy match) a better fuzzy score, and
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

// rankCompletion ranks items by word (their order is the source's), with
// accepted the language's history of chosen labels, most recent first.
// It reads only its arguments, so it runs off the loop.
func rankCompletion(items []completionItem, word string, accepted []string) []fuzzy.Hit {
	type ranked struct {
		hit                              fuzzy.Hit
		tier, class, usage, local, cased int
		preselect                        bool
	}
	out := make([]ranked, 0, len(items))
	for i, it := range items {
		target := orLabel(it.filter, it)
		score, pos, ok := fuzzy.Match(word, target)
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
		case a.preselect != b.preselect:
			if a.preselect {
				return -1
			}
			return 1
		case a.local != b.local:
			return b.local - a.local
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

// rememberAccepted puts label at the front of lang's history of chosen
// suggestions, kept with the workspace and bounded.
func (s *State) rememberAccepted(lang, label string) {
	if lang == "" || label == "" {
		return
	}
	if s.accepted == nil {
		s.accepted = map[string][]string{}
	}
	h := slices.Insert(s.accepted[lang], 0, label)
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
