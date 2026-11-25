package semdiff

import (
	"encoding/binary"
	"sort"
	"strings"
)

type moveCandidate struct {
	move   Move
	symbol bool
}

func findMoves(changes []Change, oldSide, newSide parsedSide, oldLines, newLines []string) []Move {
	if len(changes) < 2 || len(changes) > 512 {
		// Fragmented diffs can produce too many plausible block pairs to check
		// within a review frame. Leave them unlabelled.
		return nil
	}
	newByName := make(map[string][]int, len(newSide.symbols))
	newByBody := make(map[string][]int, len(newSide.symbols))
	newByExact := make(map[string][]int, len(newSide.symbols))
	for j, symbol := range newSide.symbols {
		nameKey := symbol.kind + "\x00" + symbol.qualified
		newByName[nameKey] = append(newByName[nameKey], j)
		bodyKey := symbol.kind + "\x00" + tokenSequenceKey(symbol.bodyKeys)
		newByBody[bodyKey] = append(newByBody[bodyKey], j)
		exactKey := nameKey + "\x00" + tokenSequenceKey(symbol.keys)
		newByExact[exactKey] = append(newByExact[exactKey], j)
	}
	var candidates []moveCandidate
	for _, old := range oldSide.symbols {
		fromChange, a0, a1 := containingChange(changes, 0, old.line0, old.line1, oldLines)
		if fromChange < 0 || changeHasError(changes[fromChange], 0, oldSide) {
			continue
		}
		nameKey := old.kind + "\x00" + old.qualified
		exactKey := nameKey + "\x00" + tokenSequenceKey(old.keys)
		candidateIndexes := append([]int(nil), newByExact[exactKey]...)
		if len(newByName[nameKey]) <= 128 {
			candidateIndexes = append(candidateIndexes, newByName[nameKey]...)
		}
		bodyKey := old.kind + "\x00" + tokenSequenceKey(old.bodyKeys)
		if len(newByBody[bodyKey]) <= 128 {
			candidateIndexes = append(candidateIndexes, newByBody[bodyKey]...)
		}
		sort.Ints(candidateIndexes)
		lastCandidate := -1
		for _, j := range candidateIndexes {
			if j == lastCandidate {
				continue
			}
			lastCandidate = j
			new := newSide.symbols[j]
			toChange, b0, b1 := containingChange(changes, 1, new.line0, new.line1, newLines)
			if toChange < 0 || toChange == fromChange || changeHasError(changes[toChange], 1, newSide) {
				continue
			}
			sameName := old.qualified == new.qualified
			exact := sameStrings(old.keys, new.keys)
			bodyEqual := sameStrings(old.bodyKeys, new.bodyKeys)
			shared := orderedShare(old.keys, new.keys)
			denom := max(len(old.keys), len(new.keys))
			edited := !exact && sameName && denom > 0 && shared*100 >= denom*70
			if !sameName && !bodyEqual && !exact || !exact && !bodyEqual && !edited {
				continue
			}
			if exact && occurrences(newSide.tokens, old.keys) > 1 {
				continue
			}
			name := old.qualified
			candidates = append(candidates, moveCandidate{
				move:   Move{A0: a0, A1: a1, B0: b0, B1: b1, Name: name, Edited: edited},
				symbol: true,
			})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].symbol != candidates[j].symbol {
			return candidates[i].symbol
		}
		wi := candidates[i].move.A1 - candidates[i].move.A0
		wj := candidates[j].move.A1 - candidates[j].move.A0
		if wi != wj {
			return wi > wj
		}
		if candidates[i].move.A0 != candidates[j].move.A0 {
			return candidates[i].move.A0 < candidates[j].move.A0
		}
		return candidates[i].move.B0 < candidates[j].move.B0
	})
	usedA, usedB := make([]bool, len(oldLines)), make([]bool, len(newLines))
	var accepted []moveCandidate
	for _, candidate := range candidates {
		if !freeLines(usedA, candidate.move.A0, candidate.move.A1) || !freeLines(usedB, candidate.move.B0, candidate.move.B1) {
			continue
		}
		markLines(usedA, candidate.move.A0, candidate.move.A1)
		markLines(usedB, candidate.move.B0, candidate.move.B1)
		accepted = append(accepted, candidate)
	}
	newRuns := make(map[string][]int)
	for j, newChange := range changes {
		if newChange.B0 == newChange.B1 || changeHasError(newChange, 1, newSide) || substantialLines(newLines[newChange.B0:newChange.B1]) < 3 {
			continue
		}
		keys := tokenKeys(tokensIn(newSide.tokens, lineRange(newSide.starts, newSide.lineCount, newChange.B0, newChange.B1, newSide.source)))
		if len(keys) > 0 {
			sig := tokenSequenceKey(keys)
			newRuns[sig] = append(newRuns[sig], j)
		}
	}
	for i, oldChange := range changes {
		if oldChange.A0 == oldChange.A1 || changeHasError(oldChange, 0, oldSide) {
			continue
		}
		oldKeys := tokenKeys(tokensIn(oldSide.tokens, lineRange(oldSide.starts, oldSide.lineCount, oldChange.A0, oldChange.A1, oldSide.source)))
		if substantialLines(oldLines[oldChange.A0:oldChange.A1]) < 3 || len(oldKeys) == 0 {
			continue
		}
		destinations := newRuns[tokenSequenceKey(oldKeys)]
		if len(destinations) != 1 || occurrences(newSide.tokens, oldKeys) > 1 {
			continue
		}
		for _, j := range destinations {
			newChange := changes[j]
			if i == j || newChange.B0 == newChange.B1 || changeHasError(newChange, 1, newSide) {
				continue
			}
			if !freeLines(usedA, oldChange.A0, oldChange.A1) || !freeLines(usedB, newChange.B0, newChange.B1) {
				continue
			}
			candidate := moveCandidate{move: Move{A0: oldChange.A0, A1: oldChange.A1, B0: newChange.B0, B1: newChange.B1}}
			markLines(usedA, candidate.move.A0, candidate.move.A1)
			markLines(usedB, candidate.move.B0, candidate.move.B1)
			accepted = append(accepted, candidate)
		}
	}
	sort.SliceStable(accepted, func(i, j int) bool {
		if accepted[i].move.A0 != accepted[j].move.A0 {
			return accepted[i].move.A0 < accepted[j].move.A0
		}
		return accepted[i].move.B0 < accepted[j].move.B0
	})
	moves := make([]Move, len(accepted))
	for i := range accepted {
		moves[i] = accepted[i].move
	}
	return moves
}

// containingChange is the change that holds lines [line0,line1) of a side,
// and the part of them in it: a line diff often matches a block's closing
// bracket with another's, so bracket and blank lines may lie outside.
func containingChange(changes []Change, side, line0, line1 int, lines []string) (change, from, to int) {
	for i, change := range changes {
		from, to := change.A0, change.A1
		if side == 1 {
			from, to = change.B0, change.B1
		}
		from, to = max(from, line0), min(to, line1)
		if from < to && substantialLines(lines[from:to]) > 0 &&
			substantialLines(lines[line0:from]) == 0 && substantialLines(lines[to:line1]) == 0 {
			return i, from, to
		}
	}
	return -1, 0, 0
}

func occurrences(tokens []leafToken, keys []string) int {
	if len(keys) == 0 || len(keys) > len(tokens) {
		return 0
	}
	prefix := make([]int, len(keys))
	for i, matched := 1, 0; i < len(keys); i++ {
		for matched > 0 && keys[i] != keys[matched] {
			matched = prefix[matched-1]
		}
		if keys[i] == keys[matched] {
			matched++
			prefix[i] = matched
		}
	}
	count, matched := 0, 0
	for _, token := range tokens {
		for matched > 0 && token.key != keys[matched] {
			matched = prefix[matched-1]
		}
		if token.key == keys[matched] {
			matched++
			if matched == len(keys) {
				count++
				matched = prefix[matched-1]
			}
		}
	}
	return count
}

func tokenSequenceKey(keys []string) string {
	var builder strings.Builder
	var length [binary.MaxVarintLen64]byte
	for _, key := range keys {
		n := binary.PutUvarint(length[:], uint64(len(key)))
		builder.Write(length[:n])
		builder.WriteString(key)
	}
	return builder.String()
}

func substantialLines(lines []string) int {
	n := 0
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" || onlyBraces(s) {
			continue
		}
		n++
	}
	return n
}

func onlyBraces(s string) bool {
	for _, r := range s {
		switch r {
		case '{', '}', '[', ']', '(', ')', ',', ';':
		default:
			return false
		}
	}
	return true
}

func freeLines(used []bool, from, to int) bool {
	from, to = max(from, 0), min(to, len(used))
	for i := from; i < to; i++ {
		if used[i] {
			return false
		}
	}
	return true
}

func markLines(used []bool, from, to int) {
	for i := max(from, 0); i < min(to, len(used)); i++ {
		used[i] = true
	}
}

func linkMoves(result *Result) {
	for i, move := range result.Moves {
		for changeIndex := range result.Changes {
			change := &result.Changes[changeIndex]
			if move.A0 < change.A1 && change.A0 < move.A1 {
				change.From = append(change.From, i)
			}
			if move.B0 < change.B1 && change.B0 < move.B1 {
				change.To = append(change.To, i)
			}
		}
	}
}
