package semdiff

import (
	"bytes"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/penne/internal/diff"
)

type leafToken struct {
	kind       string
	text       string
	key        string
	start      int
	end        int
	line0      int
	line1      int
	path       int
	identifier bool
	comment    bool
}

// Interned across both trees so path equality is exact and constant time.
type treePath struct {
	parent int
	symbol gotreesitter.Symbol
	field  string
}

func walkNode(budget *workBudget, node *gotreesitter.Node, lang *gotreesitter.Language, side *parsedSide, paths map[treePath]int, path treePath) {
	if node == nil {
		return
	}
	budget.take(1)
	budget.nodes--
	if budget.nodes < 0 {
		panic(stopComparison{})
	}
	path.symbol = node.Symbol()
	id, ok := paths[path]
	if !ok {
		id = len(paths) + 1
		paths[path] = id
	}
	kind := node.Type(lang)
	start, end := int(node.StartByte()), int(node.EndByte())
	if node.IsError() || node.IsMissing() {
		side.errors = append(side.errors, [2]int{start, max(start+1, end)})
	}
	if sym, ok := extractSymbol(budget, node, lang, side.source, side.starts); ok {
		side.symbols = append(side.symbols, sym)
	}
	children := node.ChildCount()
	if children == 0 || literalNode(kind) {
		if start >= end || end > len(side.source) {
			return
		}
		if len(side.tokens) >= maxTokens {
			panic(stopComparison{})
		}
		text := string(side.source[start:end])
		side.tokens = append(side.tokens, leafToken{
			kind: kind, text: text, key: tokenKey(kind, text), start: start, end: end,
			line0: lineAt(side.starts, start), line1: lineAt(side.starts, end-1),
			path: id, identifier: identifierKind(kind), comment: strings.Contains(kind, "comment"),
		})
		return
	}
	for i := range children {
		walkNode(budget, node.Child(i), lang, side, paths, treePath{parent: id, field: node.FieldNameForChild(i, lang)})
	}
}

func literalNode(kind string) bool {
	switch kind {
	case "regex", "regular_expression", "jsx_element", "jsx_self_closing_element", "jsx_fragment",
		"char_literal", "character_literal", "rune_literal", "quoted_attribute_value",
		"subshell", "command_substitution", "delimited_symbol", "quoted_key", "shell_command_expression":
		return true
	}
	return strings.Contains(kind, "string") || strings.Contains(kind, "template") ||
		strings.Contains(kind, "comment") || strings.Contains(kind, "heredoc")
}

func tokenKey(kind, text string) string {
	return kind + "\x00" + text
}

func lineAt(starts []int, offset int) int {
	if len(starts) == 0 {
		return 0
	}
	i := sort.Search(len(starts), func(i int) bool { return starts[i] > offset })
	return max(i-1, 0)
}

func allSpace(text string) bool {
	for _, r := range text {
		if !unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func tokensIn(tokens []leafToken, span [2]int) []leafToken {
	i := sort.Search(len(tokens), func(i int) bool { return tokens[i].end > span[0] })
	j := i
	for j < len(tokens) && tokens[j].start < span[1] {
		j++
	}
	return tokens[i:j]
}

// unmoved is tokens without those that start on a moved line.
func unmoved(tokens []leafToken, moved map[int]bool) []leafToken {
	if len(moved) == 0 {
		return tokens
	}
	out := make([]leafToken, 0, len(tokens))
	for _, token := range tokens {
		if !moved[token.line0] {
			out = append(out, token)
		}
	}
	return out
}

type tokenEdit struct {
	deleted  []leafToken
	inserted []leafToken
}

func editsBetween(budget *workBudget, a, b []leafToken) ([]tokenEdit, []diff.Op) {
	budget.take(len(a) + len(b) + (tokenBytes(a)+tokenBytes(b))/32)
	ops := diff.LinesContext(budget.ctx, tokenKeys(a), tokenKeys(b))
	budget.take(len(ops))
	var edits []tokenEdit
	for i := 0; i < len(ops); {
		if ops[i].Kind == diff.Equal {
			i++
			continue
		}
		edit := tokenEdit{}
		if ops[i].Kind == diff.Delete {
			edit.deleted = a[ops[i].A0:ops[i].A1]
			i++
		}
		if i < len(ops) && ops[i].Kind == diff.Insert {
			edit.inserted = b[ops[i].B0:ops[i].B1]
			i++
		}
		edits = append(edits, edit)
	}
	return edits, ops
}

func fillChange(budget *workBudget, result *Result, change *Change, oldTokens, newTokens []leafToken, oldSide, newSide parsedSide, moved [2]map[int]bool) {
	if len(change.From)+len(change.To) == 0 {
		as := lineRange(oldSide.starts, oldSide.lineCount, change.A0, change.A1, oldSide.source)
		bs := lineRange(newSide.starts, newSide.lineCount, change.B0, change.B1, newSide.source)
		change.Formatting = formattingOnly(budget, oldSide, newSide, oldTokens, newTokens, as, bs)
		change.Comments = !change.Formatting && commentsOnly(budget, oldSide, newSide, oldTokens, newTokens, as, bs)
	}
	if change.Formatting {
		for line := change.A0; line < change.A1; line++ {
			result.Marks[0][line] = nil
		}
		for line := change.B0; line < change.B1; line++ {
			result.Marks[1][line] = nil
		}
	}
	if (len(oldTokens) == 0) != (len(newTokens) == 0) {
		return
	}
	edits, ops := editsBetween(budget, oldTokens, newTokens)
	if !change.Formatting && !change.Comments && len(change.From)+len(change.To) == 0 && commentEditsOnly(edits) {
		for i := range min(change.A1-change.A0, change.B1-change.B0) {
			result.Pairs[change.A0+i] = change.B0 + i
		}
		plainMarks(budget, change, oldSide.sourceLines, newSide.sourceLines, result)
		return
	}
	equalTokens, equalCode := 0, 0
	for _, op := range ops {
		if op.Kind == diff.Equal {
			for _, token := range oldTokens[op.A0:op.A1] {
				equalTokens += solidToken(token.text)
				if !token.comment {
					equalCode += solidToken(token.text)
				}
			}
		}
	}
	for _, edit := range edits {
		for i := 0; i < min(len(edit.deleted), len(edit.inserted)); i++ {
			oldToken, newToken := edit.deleted[i], edit.inserted[i]
			if oldToken.kind != newToken.kind {
				continue
			}
			oldRanges, newRanges, ok := wordMarks(budget, oldToken.text, newToken.text)
			if ok {
				equalTokens += min(unchangedSolid(oldToken.text, oldRanges), unchangedSolid(newToken.text, newRanges))
			}
		}
	}
	oldSolid, newSolid := tokenSolid(oldTokens), tokenSolid(newTokens)
	// Pair lines only when much of their text is shared.
	alike := equalTokens*5 >= max(oldSolid, newSolid)*2 ||
		equalTokens*10 >= min(oldSolid, newSolid)*7 ||
		equalCode > 0 && equalCode*10 >= min(codeSolid(oldTokens), codeSolid(newTokens))*7
	if len(oldTokens) > 0 && len(newTokens) > 0 && !alike && !change.Comments {
		return
	}
	addLinePairs(budget, result.Pairs, change, oldSide, newSide, moved)
	markEdits(budget, edits, oldSide, newSide, result.Marks)
}

func commentEditsOnly(edits []tokenEdit) bool {
	for _, edit := range edits {
		for _, t := range edit.deleted {
			if !t.comment {
				return false
			}
		}
		for _, t := range edit.inserted {
			if !t.comment {
				return false
			}
		}
	}
	return true
}

func formattingOnly(budget *workBudget, a, b parsedSide, at, bt []leafToken, as, bs [2]int) bool {
	switch a.language {
	case "go", "javascript", "typescript", "tsx", "java", "c_sharp", "json":
	default:
		return false
	}
	if a.hasErrors || b.hasErrors || a.escaped || b.escaped ||
		len(at) == 0 || bytes.Equal(a.source[as[0]:as[1]], b.source[bs[0]:bs[1]]) {
		return false
	}
	return triviaOnly(budget, a, b, at, bt, as, bs, false, nil)
}

func commentsOnly(budget *workBudget, a, b parsedSide, at, bt []leafToken, as, bs [2]int) bool {
	switch a.language {
	case "go", "javascript", "typescript", "tsx", "python":
		return !a.hasErrors && !b.hasErrors && triviaOnly(budget, a, b, at, bt, as, bs, true, nil)
	}
	return false
}

// Account for every byte between tokens, including the edges of the change.
// With renames (old name → new), the tokens may differ by those and nothing
// else may differ, layout included.
func triviaOnly(budget *workBudget, a, b parsedSide, at, bt []leafToken, as, bs [2]int, comments bool, renames map[string]string) bool {
	if len(at) != len(bt) {
		return false
	}
	ap, bp := as[0], bs[0]
	commentChanged, breaks := false, freeBreaks(a.language)
	for i, x := range at {
		budget.take(1)
		y := bt[i]
		if x.path != y.path || x.start > as[1] || y.start > bs[1] ||
			!sameGap(a.source[ap:max(ap, x.start)], b.source[bp:max(bp, y.start)], comments || renames != nil, breaks) {
			return false
		}
		if renames != nil {
			if x.key != y.key && (!x.identifier || !y.identifier || renames[x.text] != y.text) {
				return false
			}
		} else if x.key != y.key {
			if !comments || !ordinaryComment(a, x) || !ordinaryComment(b, y) ||
				strings.ContainsAny(x.text, "\r\u2028\u2029") || strings.ContainsAny(y.text, "\r\u2028\u2029") ||
				strings.Count(x.text, "\n") != strings.Count(y.text, "\n") {
				return false
			}
			commentChanged = true
		} else if !comments && x.comment && (!ordinaryComment(a, x) || !ordinaryComment(b, y)) {
			return false
		}
		ap, bp = min(x.end, as[1]), min(y.end, bs[1])
	}
	return (!comments || commentChanged) && sameGap(a.source[ap:as[1]], b.source[bp:bs[1]], comments || renames != nil, breaks)
}

// freeBreaks are the languages where a line break between two tokens is
// like a space, the same tokens in the same tree given.
func freeBreaks(lang string) bool {
	switch lang {
	case "go", "java", "c_sharp", "json":
		return true
	}
	return false
}

func sameGap(a, b []byte, exact, breaks bool) bool {
	if bytes.Equal(a, b) {
		return true
	}
	if exact {
		return false
	}
	if breaks {
		return len(bytes.Trim(a, " \t\r\n")) == 0 && len(bytes.Trim(b, " \t\r\n")) == 0
	}
	// Line breaks stay where a semicolon may be left out.
	for {
		a = bytes.TrimLeft(a, " \t")
		b = bytes.TrimLeft(b, " \t")
		if len(a) == 0 || len(b) == 0 {
			return len(a) == len(b)
		}
		if a[0] != '\n' || b[0] != '\n' {
			return false
		}
		a, b = a[1:], b[1:]
	}
}

func ordinaryComment(side parsedSide, token leafToken) bool {
	if !token.comment || side.cgo {
		return false
	}
	text := strings.ToLower(token.text)
	if strings.HasPrefix(text, "/**") || strings.Contains(text, "\\") {
		return false
	}
	switch {
	case strings.HasPrefix(text, "//"), strings.HasPrefix(text, "/*"):
		text = text[2:]
	case strings.HasPrefix(text, "#"):
		text = text[1:]
	default:
		return false
	}
	text = strings.TrimLeft(text, " \t")
	if text == "" || strings.ContainsAny(text[:1], "@#!+</") || strings.HasPrefix(text, "-*-") {
		return false
	}
	first, _, _ := strings.Cut(text, " ")
	for _, tool := range []string{"nolint", "noqa", "noinspection", "nosec", "eslint", "tslint", "prettier", "istanbul", "biome"} {
		if strings.HasPrefix(first, tool) { // it tells a tool something
			return false
		}
	}
	return !strings.Contains(first, ":") && !strings.Contains(text, "coding:") && !strings.Contains(text, "coding=") &&
		!strings.HasPrefix(text, "line ") && !strings.HasPrefix(text, "export ") && !strings.HasPrefix(text, "extern ")
}

func tokenSolid(tokens []leafToken) int {
	n := 0
	for _, token := range tokens {
		n += solidToken(token.text)
	}
	return n
}

func codeSolid(tokens []leafToken) int {
	n := 0
	for _, token := range tokens {
		if !token.comment {
			n += solidToken(token.text)
		}
	}
	return n
}

func tokenBytes(tokens []leafToken) int {
	n := 0
	for _, token := range tokens {
		n += len(token.text)
	}
	return n
}

func solidToken(text string) int {
	n := 0
	for _, r := range text {
		if !unicode.IsSpace(r) {
			n += utf8.RuneLen(r)
		}
	}
	return n
}

func unchangedSolid(text string, changed [][2]int) int {
	n := solidToken(text)
	for _, r := range changed {
		if r[0] >= 0 && r[1] <= len(text) && r[0] <= r[1] {
			n -= solidToken(text[r[0]:r[1]])
		}
	}
	return max(n, 0)
}

func tokenKeys(tokens []leafToken) []string {
	keys := make([]string, len(tokens))
	for i := range tokens {
		keys[i] = tokens[i].key
	}
	return keys
}

func sameTreePaths(a, b []leafToken) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].path != b[i].path {
			return false
		}
	}
	return true
}

func wordMarks(budget *workBudget, a, b string) (ra, rb [][2]int, ok bool) {
	budget.take(1 + (len(a)+len(b))/32)
	if len(a)+len(b) > 8<<10 {
		return nil, nil, false
	}
	return diff.WordsContext(budget.ctx, a, b)
}

func markEdits(budget *workBudget, edits []tokenEdit, oldSide, newSide parsedSide, marks [2]map[int][][2]int) {
	for _, edit := range edits {
		n := min(len(edit.deleted), len(edit.inserted))
		for i := range n {
			oldToken, newToken := edit.deleted[i], edit.inserted[i]
			if oldToken.kind == newToken.kind {
				markTokenDifference(budget, oldToken, newToken, oldSide, newSide, marks)
				continue
			}
			addTokenRange(budget, marks[0], oldSide, oldToken.start, oldToken.end)
			addTokenRange(budget, marks[1], newSide, newToken.start, newToken.end)
		}
		for _, token := range edit.deleted[n:] {
			addTokenRange(budget, marks[0], oldSide, token.start, token.end)
		}
		for _, token := range edit.inserted[n:] {
			addTokenRange(budget, marks[1], newSide, token.start, token.end)
		}
	}
}

func markTokenDifference(budget *workBudget, oldToken, newToken leafToken, oldSide, newSide parsedSide, marks [2]map[int][][2]int) {
	oldRanges, newRanges, ok := wordMarks(budget, oldToken.text, newToken.text)
	if ok {
		for _, r := range oldRanges {
			addTokenRange(budget, marks[0], oldSide, oldToken.start+r[0], oldToken.start+r[1])
		}
		for _, r := range newRanges {
			addTokenRange(budget, marks[1], newSide, newToken.start+r[0], newToken.start+r[1])
		}
		return
	}
	if !strings.Contains(oldToken.text, "\n") && !strings.Contains(newToken.text, "\n") {
		addTokenRange(budget, marks[0], oldSide, oldToken.start, oldToken.end)
		addTokenRange(budget, marks[1], newSide, newToken.start, newToken.end)
		return
	}
	oldLines, newLines := strings.Split(oldToken.text, "\n"), strings.Split(newToken.text, "\n")
	budget.take(len(oldLines) + len(newLines))
	oldStarts, newStarts := lineStarts(oldLines), lineStarts(newLines)
	ops := diff.LinesContext(budget.ctx, oldLines, newLines)
	for i := 0; i < len(ops); {
		budget.take(1)
		if ops[i].Kind == diff.Equal {
			i++
			continue
		}
		a0, b0 := ops[i].A0, ops[i].B0
		var deleted, inserted []string
		if ops[i].Kind == diff.Delete {
			deleted = oldLines[ops[i].A0:ops[i].A1]
			i++
		}
		if i < len(ops) && ops[i].Kind == diff.Insert {
			inserted = newLines[ops[i].B0:ops[i].B1]
			i++
		}
		paired := min(len(deleted), len(inserted))
		for j := range paired {
			ra, rb, lineOK := wordMarks(budget, deleted[j], inserted[j])
			oldStart := oldToken.start + oldStarts[a0+j]
			newStart := newToken.start + newStarts[b0+j]
			if lineOK {
				for _, r := range ra {
					addTokenRange(budget, marks[0], oldSide, oldStart+r[0], oldStart+r[1])
				}
				for _, r := range rb {
					addTokenRange(budget, marks[1], newSide, newStart+r[0], newStart+r[1])
				}
			} else {
				addTokenRange(budget, marks[0], oldSide, oldStart, oldStart+len(deleted[j]))
				addTokenRange(budget, marks[1], newSide, newStart, newStart+len(inserted[j]))
			}
		}
		for j, line := range deleted[paired:] {
			start := oldToken.start + oldStarts[a0+paired+j]
			addTokenRange(budget, marks[0], oldSide, start, start+len(line))
		}
		for j, line := range inserted[paired:] {
			start := newToken.start + newStarts[b0+paired+j]
			addTokenRange(budget, marks[1], newSide, start, start+len(line))
		}
	}
}

func addTokenRange(budget *workBudget, marks map[int][][2]int, side parsedSide, start, end int) {
	if start < 0 || end > len(side.source) || start >= end {
		return
	}
	lastLine := lineAt(side.starts, end-1)
	for line := lineAt(side.starts, start); line <= lastLine; line++ {
		budget.take(1)
		if line < 0 || line >= len(side.starts) || line >= len(side.sourceLines) {
			continue
		}
		lo := side.starts[line]
		hi := lo + len(side.sourceLines[line])
		a, b := max(start, lo)-lo, min(end, hi)-lo
		if a >= b {
			continue
		}
		lineText := side.sourceLines[line]
		a = runeFloor(lineText, a)
		b = runeCeil(lineText, b)
		marks[line] = append(marks[line], [2]int{a, b})
	}
}

func runeFloor(text string, offset int) int {
	for offset > 0 && offset < len(text) && !runeBoundary(text, offset) {
		offset--
	}
	return offset
}

func runeCeil(text string, offset int) int {
	for offset > 0 && offset < len(text) && !runeBoundary(text, offset) {
		offset++
	}
	return offset
}

func runeBoundary(text string, offset int) bool {
	if offset <= 0 || offset >= len(text) || utf8.RuneStart(text[offset]) {
		return true
	}
	start := max(0, offset-3)
	for i := start; i < offset; i++ {
		if !utf8.RuneStart(text[i]) {
			continue
		}
		_, size := utf8.DecodeRuneInString(text[i:])
		if size > 1 && i+size > offset && utf8.ValidString(text[i:i+size]) {
			return false
		}
	}
	return true
}

func addLinePairs(budget *workBudget, pairs map[int]int, change *Change, a, b parsedSide, moved [2]map[int]bool) {
	if change.A0 == change.A1 || change.B0 == change.B1 {
		return
	}
	oldLines := unmovedLines(tokenLines(budget, a, change.A0, change.A1), moved[0])
	newLines := unmovedLines(tokenLines(budget, b, change.B0, change.B1), moved[1])
	if len(oldLines) == 0 || len(newLines) == 0 {
		return
	}
	if len(oldLines)*len(newLines) <= 200_000 {
		pairLinesDP(budget, pairs, oldLines, newLines)
		return
	}
	pairLinesGreedy(budget, pairs, oldLines, newLines)
}

type lineTokenSet struct {
	line   int
	tokens []string
	work   int
}

func tokenLines(budget *workBudget, side parsedSide, from, to int) []lineTokenSet {
	budget.take(to - from)
	out := make([]lineTokenSet, to-from)
	for i := range out {
		out[i].line = from + i
	}
	span := lineRange(side.starts, side.lineCount, from, to, side.source)
	for _, token := range tokensIn(side.tokens, span) {
		for line := max(from, token.line0); line <= min(to-1, token.line1); line++ {
			budget.take(1)
			row := &out[line-from]
			if token.comment || token.line0 != token.line1 {
				lo, hi := side.starts[line], side.starts[line]+len(side.sourceLines[line])
				lo, hi = max(lo, token.start), min(hi, token.end)
				if lo < hi {
					words := strings.Fields(string(side.source[lo:hi]))
					budget.take(len(words) + (hi-lo)/32)
					row.tokens = append(row.tokens, words...)
					row.work += len(words) + (hi-lo)/32
				}
				continue
			}
			row.tokens = append(row.tokens, token.key)
			row.work += 1 + len(token.key)/32
		}
	}
	return out
}

func unmovedLines(lines []lineTokenSet, moved map[int]bool) []lineTokenSet {
	out := lines[:0]
	for _, line := range lines {
		if !moved[line.line] {
			out = append(out, line)
		}
	}
	return out
}

func lineShared(a, b []string) int {
	counts := make(map[string]int, len(a))
	for _, key := range a {
		counts[key]++
	}
	n := 0
	for _, key := range b {
		if counts[key] > 0 {
			n++
			counts[key]--
		}
	}
	return n
}

func pairLinesDP(budget *workBudget, pairs map[int]int, a, b []lineTokenSet) {
	width := len(b) + 1
	score := make([]int64, (len(a)+1)*width)
	shared := make([]uint16, len(a)*len(b))
	for i := range a {
		for j := range b {
			budget.take(2 + a[i].work + b[j].work)
			n := lineShared(a[i].tokens, b[j].tokens)
			if n > 65535 {
				n = 65535
			}
			shared[i*len(b)+j] = uint16(n)
		}
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			budget.take(1)
			best := max(score[(i+1)*width+j], score[i*width+j+1])
			if n := shared[i*len(b)+j]; n > 0 {
				match := score[(i+1)*width+j+1] + int64(n)*1024 + 1
				best = max(best, match)
			}
			score[i*width+j] = best
		}
	}
	for i, j := 0, 0; i < len(a) && j < len(b); {
		if n := shared[i*len(b)+j]; n > 0 {
			match := score[(i+1)*width+j+1] + int64(n)*1024 + 1
			if match == score[i*width+j] {
				pairs[a[i].line] = b[j].line
				i++
				j++
				continue
			}
		}
		if score[(i+1)*width+j] >= score[i*width+j+1] {
			i++
		} else {
			j++
		}
	}
}

func pairLinesGreedy(budget *workBudget, pairs map[int]int, a, b []lineTokenSet) {
	positions := make(map[string][]int)
	for j, line := range b {
		budget.take(1 + line.work)
		for _, key := range line.tokens {
			positions[key] = append(positions[key], j)
		}
	}
	cursor := 0
	for _, old := range a {
		budget.take(1 + old.work + 32*len(old.tokens))
		counts := make(map[int]int)
		for _, key := range old.tokens {
			at := positions[key]
			i := sort.SearchInts(at, cursor)
			for _, j := range at[i:min(i+32, len(at))] {
				counts[j]++
			}
		}
		best, bestScore := -1, 0
		for j, n := range counts {
			if n > bestScore || n == bestScore && j < best {
				best, bestScore = j, n
			}
		}
		if best >= 0 && bestScore > 0 {
			pairs[old.line] = b[best].line
			cursor = best + 1
		}
	}
}

func mergeMarks(budget *workBudget, result *Result, lines [2][]string) {
	for side := range result.Marks {
		for line, ranges := range result.Marks[side] {
			budget.take(1 + len(ranges))
			if len(ranges) == 0 {
				continue
			}
			sort.Slice(ranges, func(i, j int) bool {
				if ranges[i][0] != ranges[j][0] {
					return ranges[i][0] < ranges[j][0]
				}
				return ranges[i][1] < ranges[j][1]
			})
			out := ranges[:1]
			for _, r := range ranges[1:] {
				last := &out[len(out)-1]
				if r[0] <= last[1] || r[0] >= last[1] && allSpace(lines[side][line][last[1]:r[0]]) {
					last[1] = max(last[1], r[1])
					continue
				}
				out = append(out, r)
			}
			result.Marks[side][line] = out
		}
	}
}
