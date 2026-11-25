package semdiff

import "sort"

type renameCandidate struct {
	from       string
	to         string
	count      int
	declared   bool
	first      int
	lineSet    map[int]bool
	consistent bool
}

func findRenames(changes []Change, oldSide, newSide parsedSide, moved [2]map[int]bool) []Rename {
	oldNames, newNames := identifierNames(oldSide.tokens), identifierNames(newSide.tokens)
	byFrom := make(map[string]*renameCandidate)
	for _, change := range changes {
		if changeHasError(change, 0, oldSide) || changeHasError(change, 1, newSide) {
			continue
		}
		oldTokens := unmoved(tokensIn(oldSide.tokens, lineRange(oldSide.starts, oldSide.lineCount, change.A0, change.A1, oldSide.source)), moved[0])
		newTokens := unmoved(tokensIn(newSide.tokens, lineRange(newSide.starts, newSide.lineCount, change.B0, change.B1, newSide.source)), moved[1])
		for _, edit := range editsBetween(oldTokens, newTokens) {
			n := min(len(edit.deleted), len(edit.inserted))
			for i := 0; i < n; i++ {
				oldToken, newToken := edit.deleted[i], edit.inserted[i]
				if !oldToken.identifier || !newToken.identifier || oldToken.text == newToken.text {
					continue
				}
				candidate := byFrom[oldToken.text]
				if candidate == nil {
					candidate = &renameCandidate{from: oldToken.text, to: newToken.text, first: newToken.start, lineSet: make(map[int]bool), consistent: true}
					byFrom[oldToken.text] = candidate
				} else if candidate.to != newToken.text {
					candidate.consistent = false
				}
				candidate.count++
				candidate.lineSet[newToken.line0] = true
				candidate.first = min(candidate.first, newToken.start)
			}
		}
	}
	for _, old := range oldSide.symbols {
		if !symbolTouched(old, 0, changes) {
			continue
		}
		for _, new := range newSide.symbols {
			candidate := byFrom[old.nameKey]
			if candidate == nil || new.nameKey != candidate.to || old.kind != new.kind {
				continue
			}
			candidate.declared = true
		}
	}
	var candidates []*renameCandidate
	for _, candidate := range byFrom {
		if !candidate.consistent || !candidate.declared && candidate.count < 2 {
			continue
		}
		if newNames[candidate.from] || oldNames[candidate.to] {
			continue
		}
		candidates = append(candidates, candidate)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].first != candidates[j].first {
			return candidates[i].first < candidates[j].first
		}
		if candidates[i].from != candidates[j].from {
			return candidates[i].from < candidates[j].from
		}
		return candidates[i].to < candidates[j].to
	})
	out := make([]Rename, 0, len(candidates))
	for _, candidate := range candidates {
		lines := make([]int, 0, len(candidate.lineSet))
		for line := range candidate.lineSet {
			lines = append(lines, line)
		}
		sort.Ints(lines)
		out = append(out, Rename{From: candidate.from, To: candidate.to, Count: candidate.count, Lines: lines})
	}
	return out
}

func identifierNames(tokens []leafToken) map[string]bool {
	names := make(map[string]bool)
	for _, token := range tokens {
		if token.identifier {
			names[token.text] = true
		}
	}
	return names
}
