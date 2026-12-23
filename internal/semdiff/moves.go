package semdiff

import (
	"bytes"
	"sort"
	"strings"
)

type moveName struct {
	kind, name, nodeType string
}

func moveSymbolName(symbol rawSymbol) moveName {
	return moveName{symbol.kind, symbol.qualified, symbol.nodeType}
}

func moveSymbols(budget *workBudget, symbols []rawSymbol) map[moveName]int {
	names := make(map[moveName]int)
	for i, symbol := range symbols {
		budget.take(1)
		if !symbol.fileLevel {
			continue
		}
		key := moveSymbolName(symbol)
		if _, exists := names[key]; exists {
			names[key] = -1
		} else {
			names[key] = i
		}
	}
	return names
}

func findMoves(budget *workBudget, changes []Change, a, b parsedSide, oldLines, newLines []string) []Move {
	if len(changes) < 2 || len(changes) > 512 {
		return nil
	}
	if a.language == "go" && (packageName(a.tokens) == "" || packageName(a.tokens) != packageName(b.tokens)) {
		return nil
	}
	oldNames, newNames := moveSymbols(budget, a.symbols), moveSymbols(budget, b.symbols)
	usedA, usedB := make([]bool, len(oldLines)), make([]bool, len(newLines))
	var moves []Move
	add := func(move Move) {
		budget.take(move.A1 - move.A0 + move.B1 - move.B0)
		if freeLines(usedA, move.A0, move.A1) && freeLines(usedB, move.B0, move.B1) {
			markLines(usedA, move.A0, move.A1)
			markLines(usedB, move.B0, move.B1)
			moves = append(moves, move)
		}
	}
	for i, old := range a.symbols {
		budget.take(1)
		name := moveSymbolName(old)
		j, ok := newNames[name]
		if !old.fileLevel || oldNames[name] != i || !ok || j < 0 {
			continue
		}
		new := b.symbols[j]
		from, a0, a1 := containingChange(budget, changes, 0, old, oldLines)
		to, b0, b1 := containingChange(budget, changes, 1, new, newLines)
		if from < 0 || to < 0 || from == to || changeHasError(changes[from], 0, a) || changeHasError(changes[to], 1, b) {
			continue
		}
		if !wholeLines(a, old.start, old.end) || !wholeLines(b, new.start, new.end) {
			continue
		}
		at := tokensIn(a.tokens, [2]int{old.start, old.end})
		bt := tokensIn(b.tokens, [2]int{new.start, new.end})
		budget.take(len(at) + len(bt))
		exact := equalMoveLines(budget, oldLines[old.line0:old.line1], newLines[new.line0:new.line1]) && sameTreePaths(at, bt)
		if !exact && !editedDeclarationMove(budget, a, b, old, new, at, bt) {
			continue
		}
		add(Move{A0: a0, A1: a1, B0: b0, B1: b1, Name: old.qualified, Edited: !exact, anyOrder: anyOrder(a.language, old.kind, old.name)})
	}
	if a.language == "go" {
		addDocumentedMoves(budget, changes, a, b, add)
	}
	if a.language == "go" {
		addStatementMoves(budget, changes, a, b, oldNames, newNames, add)
	}
	sort.Slice(moves, func(i, j int) bool { return moves[i].A0 < moves[j].A0 })
	return moves
}

// addDocumentedMoves adds the declarations that moved with their doc
// comment, neither of them changed: the comment is part of the move.
func addDocumentedMoves(budget *workBudget, changes []Change, a, b parsedSide, add func(Move)) {
	newNames := make(map[moveName]int)
	for i, symbol := range b.symbols {
		budget.take(1)
		if symbol.documented {
			newNames[moveSymbolName(symbol)] = i
		}
	}
	for _, old := range a.symbols {
		budget.take(1)
		j, ok := newNames[moveSymbolName(old)]
		if !old.documented || !ok || !anyOrder(a.language, old.kind, old.name) {
			continue
		}
		old, okA := withDoc(budget, a, old)
		new, okB := withDoc(budget, b, b.symbols[j])
		if !okA || !okB || !wholeLines(a, old.start, old.end) || !wholeLines(b, new.start, new.end) ||
			!equalMoveLines(budget, a.sourceLines[old.line0:old.line1], b.sourceLines[new.line0:new.line1]) {
			continue
		}
		from, a0, a1 := containingChange(budget, changes, 0, old, a.sourceLines)
		to, b0, b1 := containingChange(budget, changes, 1, new, b.sourceLines)
		if from < 0 || to < 0 || from == to || changeHasError(changes[from], 0, a) || changeHasError(changes[to], 1, b) {
			continue
		}
		at, bt := tokensIn(a.tokens, [2]int{old.start, old.end}), tokensIn(b.tokens, [2]int{new.start, new.end})
		budget.take(len(at) + len(bt))
		if sameTreePaths(at, bt) {
			add(Move{A0: a0, A1: a1, B0: b0, B1: b1, Name: old.qualified, anyOrder: true})
		}
	}
}

// withDoc is symbol from the first of the comments that touch it, line on
// line; ok is false when one of them may be more than a remark.
func withDoc(budget *workBudget, side parsedSide, symbol rawSymbol) (doc rawSymbol, ok bool) {
	i := sort.Search(len(side.tokens), func(i int) bool { return side.tokens[i].start >= symbol.start })
	for i--; i >= 0 && side.tokens[i].comment && side.tokens[i].line1+1 >= symbol.line0; i-- {
		budget.take(1)
		t := side.tokens[i]
		// gofmt puts a space after a remark's slashes and none after a
		// directive's (//go:noinline, //export, //sys).
		rest, line := strings.CutPrefix(t.text, "//")
		empty := line && strings.TrimSpace(rest) == ""
		if side.cgo || !empty && (line && rest[0] != ' ' && rest[0] != '\t' || !ordinaryComment(side, t)) {
			return symbol, false
		}
		symbol.start, symbol.line0 = t.start, t.line0
	}
	return symbol, true
}

func packageName(tokens []leafToken) string {
	for _, token := range tokens {
		if token.kind == "package_identifier" {
			return token.text
		}
		if token.kind != "package" && !token.comment {
			break
		}
	}
	return ""
}

// An edited move keeps the same unique declaration and its full signature.
func editedDeclarationMove(budget *workBudget, a, b parsedSide, old, new rawSymbol, at, bt []leafToken) bool {
	if !sameDeclarationHeader(budget, a, b, old, new) {
		return false
	}
	shared := orderedShare(budget, tokenKeys(at), tokenKeys(bt))
	return shared*100 >= max(len(at), len(bt))*70
}

func sameDeclarationHeader(budget *workBudget, a, b parsedSide, old, new rawSymbol) bool {
	if old.bodyStart <= old.start || new.bodyStart <= new.start {
		return false
	}
	left, right := a.source[old.start:old.bodyStart], b.source[new.start:new.bodyStart]
	budget.take(len(left) + len(right))
	return bytes.Equal(left, right)
}

func wholeLines(side parsedSide, start, end int) bool {
	first, last := lineAt(side.starts, start), lineAt(side.starts, end-1)
	return horizontalSpace(side.source[side.starts[first]:start]) &&
		horizontalSpace(side.source[end:side.starts[last]+len(side.sourceLines[last])])
}

func horizontalSpace(b []byte) bool {
	for _, c := range b {
		if c != ' ' && c != '\t' {
			return false
		}
	}
	return true
}

func equalMoveLines(budget *workBudget, a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i, line := range a {
		budget.take(1 + len(line) + len(b[i]))
		if line != b[i] {
			return false
		}
	}
	return true
}

type statementRun struct {
	change int
	scope  moveName
	tokens []leafToken
}

func addStatementMoves(budget *workBudget, changes []Change, a, b parsedSide, oldNames, newNames map[moveName]int, add func(Move)) {
	type runKey struct {
		scope moveName
		text  string
	}
	destinations := make(map[runKey]statementRun)
	for i, change := range changes {
		run, text, ok := scopedStatementRun(budget, i, change.B0, change.B1, b, newNames)
		if !ok || changeHasError(change, 1, b) {
			continue
		}
		key := runKey{run.scope, text}
		if _, exists := destinations[key]; exists {
			delete(destinations, key)
			destinations[key] = statementRun{change: -1}
		} else {
			destinations[key] = run
		}
	}
	for i, change := range changes {
		run, text, ok := scopedStatementRun(budget, i, change.A0, change.A1, a, oldNames)
		if !ok || changeHasError(change, 0, a) {
			continue
		}
		new, ok := destinations[runKey{run.scope, text}]
		if !ok || new.change < 0 || new.change == i || !sameTreePaths(run.tokens, new.tokens) {
			continue
		}
		if !sameDeclarationHeader(budget, a, b, a.symbols[oldNames[run.scope]], b.symbols[newNames[run.scope]]) {
			continue
		}
		keys := tokenKeys(run.tokens)
		if occurrences(budget, a.tokens, keys) != 1 || occurrences(budget, b.tokens, keys) != 1 {
			continue
		}
		dest := changes[new.change]
		add(Move{A0: change.A0, A1: change.A1, B0: dest.B0, B1: dest.B1})
	}
}

// A run can move within the same outer function body if it contains whole statements.
func scopedStatementRun(budget *workBudget, change, from, to int, side parsedSide, names map[moveName]int) (statementRun, string, bool) {
	if substantialLines(budget, side.sourceLines[from:to]) < 3 {
		return statementRun{}, "", false
	}
	r := lineRange(side.starts, side.lineCount, from, to, side.source)
	tokens := tokensIn(side.tokens, r)
	if len(tokens) == 0 {
		return statementRun{}, "", false
	}
	first, last := tokens[0].start, tokens[len(tokens)-1].end
	for i, symbol := range side.symbols {
		budget.take(1)
		if len(symbol.statements) == 0 || symbol.bodyStart >= first || symbol.end <= last {
			continue
		}
		scope := moveSymbolName(symbol)
		if names[scope] != i {
			continue
		}
		bounds := symbol.statements
		at := sort.Search(len(bounds), func(i int) bool { return bounds[i][0] >= first })
		end := sort.Search(len(bounds), func(i int) bool { return bounds[i][1] >= last })
		if at < len(bounds) && end < len(bounds) && at <= end && bounds[at][0] == first && bounds[end][1] == last {
			budget.take(r[1] - r[0])
			return statementRun{change: change, scope: scope, tokens: tokens}, string(side.source[r[0]:r[1]]), true
		}
	}
	return statementRun{}, "", false
}

// The line diff can match a closing bracket at the old or new location.
func containingChange(budget *workBudget, changes []Change, side int, symbol rawSymbol, lines []string) (change, from, to int) {
	for i, change := range changes {
		budget.take(1)
		from, to := changeLines(change, side)
		from, to = max(from, symbol.line0), min(to, symbol.line1)
		if from < to && substantialLines(budget, lines[from:to]) > 0 &&
			substantialLines(budget, lines[symbol.line0:from]) == 0 && substantialLines(budget, lines[to:symbol.line1]) == 0 {
			return i, from, to
		}
	}
	return -1, 0, 0
}

func occurrences(budget *workBudget, tokens []leafToken, keys []string) int {
	if len(keys) == 0 || len(keys) > len(tokens) {
		return 0
	}
	prefix := make([]int, len(keys))
	for i, matched := 1, 0; i < len(keys); i++ {
		budget.take(1)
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
		budget.take(1)
		for matched > 0 && token.key != keys[matched] {
			matched = prefix[matched-1]
		}
		if token.key == keys[matched] {
			matched++
			if matched == len(keys) {
				count++
				if count == 2 {
					return count
				}
				matched = prefix[matched-1]
			}
		}
	}
	return count
}

func substantialLines(budget *workBudget, lines []string) int {
	n := 0
	for _, line := range lines {
		budget.take(1 + len(line))
		s := strings.TrimSpace(line)
		if s != "" && !onlyBraces(s) {
			n++
		}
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
	for i := from; i < to; i++ {
		if used[i] {
			return false
		}
	}
	return true
}

func markLines(used []bool, from, to int) {
	for i := from; i < to; i++ {
		used[i] = true
	}
}

func linkMoves(budget *workBudget, result *Result) {
	for i, move := range result.Moves {
		for changeIndex := range result.Changes {
			budget.take(1)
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
