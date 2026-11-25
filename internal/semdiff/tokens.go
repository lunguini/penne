package semdiff

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lunguini/penne/internal/diff"
	"github.com/odvcencio/gotreesitter"
)

type leafToken struct {
	kind       string
	text       string
	key        string
	start      int
	end        int
	line0      int
	line1      int
	path       []string
	identifier bool
	comment    bool
}

func walkTree(node *gotreesitter.Node, lang *gotreesitter.Language, source []byte, starts []int, tokens *[]leafToken, errors *[][2]int, symbols *[]rawSymbol) {
	walkNode(node, lang, source, starts, nil, "", tokens, errors, symbols)
	if lang.Name == "html" {
		addHTMLWhitespace(node, lang, source, starts, tokens)
		sort.SliceStable(*tokens, func(i, j int) bool {
			if (*tokens)[i].start != (*tokens)[j].start {
				return (*tokens)[i].start < (*tokens)[j].start
			}
			return (*tokens)[i].end < (*tokens)[j].end
		})
	}
}

func walkNode(node *gotreesitter.Node, lang *gotreesitter.Language, source []byte, starts []int, path []string, field string, tokens *[]leafToken, errors *[][2]int, symbols *[]rawSymbol) {
	if node == nil {
		return
	}
	kind := node.Type(lang)
	if node.IsError() || node.IsMissing() {
		start, end := int(node.StartByte()), int(node.EndByte())
		if end == start {
			end++
		}
		*errors = append(*errors, [2]int{start, end})
	}
	if sym, ok := extractSymbol(node, lang, source, starts); ok {
		*symbols = append(*symbols, sym)
	}
	children := node.ChildCount()
	if children > 0 && literalNode(kind) {
		start, end := int(node.StartByte()), int(node.EndByte())
		if start >= 0 && end <= len(source) && start < end {
			text := string(source[start:end])
			leafPath := append(append([]string(nil), path...), field+":"+kind)
			*tokens = append(*tokens, leafToken{
				kind: kind, text: text, key: tokenKey(kind, text), start: start, end: end,
				line0: lineAt(starts, start), line1: lineAt(starts, end-1),
				path: leafPath, identifier: identifierKind(kind), comment: strings.Contains(strings.ToLower(kind), "comment"),
			})
		}
		return
	}
	if children == 0 {
		start, end := int(node.StartByte()), int(node.EndByte())
		if start < 0 || end > len(source) || start >= end {
			return
		}
		text := string(source[start:end])
		if allSpace(text) && !significantWhitespace(lang.Name, kind) {
			return
		}
		leafPath := append(append([]string(nil), path...), field+":"+kind)
		*tokens = append(*tokens, leafToken{
			kind: kind, text: text, key: tokenKey(kind, text), start: start, end: end,
			line0: lineAt(starts, start), line1: lineAt(starts, end-1),
			path: leafPath, identifier: identifierKind(kind), comment: strings.Contains(strings.ToLower(kind), "comment"),
		})
		return
	}
	for i := 0; i < children; i++ {
		child := node.Child(i)
		name := node.FieldNameForChild(i, lang)
		nextPath := append(append([]string(nil), path...), field+":"+kind)
		walkNode(child, lang, source, starts, nextPath, name, tokens, errors, symbols)
	}
}

func literalNode(kind string) bool {
	kind = strings.ToLower(kind)
	return strings.Contains(kind, "string") || strings.Contains(kind, "template") || strings.Contains(kind, "comment")
}

func significantWhitespace(language, kind string) bool {
	switch language {
	case "html":
		return kind == "text"
	case "jsx", "tsx":
		return kind == "jsx_text" || strings.Contains(kind, "text")
	}
	return false
}

func addHTMLWhitespace(node *gotreesitter.Node, lang *gotreesitter.Language, source []byte, starts []int, tokens *[]leafToken) {
	if node == nil {
		return
	}
	kind := node.Type(lang)
	if kind == "element" || kind == "document" || kind == "fragment" {
		previousEnd := int(node.StartByte())
		for i := 0; i < node.ChildCount(); i++ {
			child := node.Child(i)
			if child == nil {
				continue
			}
			start, end := int(child.StartByte()), int(child.EndByte())
			if previousEnd < start && start <= len(source) && allSpace(string(source[previousEnd:start])) {
				text := string(source[previousEnd:start])
				*tokens = append(*tokens, leafToken{
					kind: "text", text: text, key: tokenKey("text", text), start: previousEnd, end: start,
					line0: lineAt(starts, previousEnd), line1: lineAt(starts, start-1),
					path: []string{kind, "text"},
				})
			}
			previousEnd = max(previousEnd, end)
			addHTMLWhitespace(child, lang, source, starts, tokens)
		}
		nodeEnd := int(node.EndByte())
		if previousEnd < nodeEnd && nodeEnd <= len(source) && allSpace(string(source[previousEnd:nodeEnd])) {
			text := string(source[previousEnd:nodeEnd])
			*tokens = append(*tokens, leafToken{
				kind: "text", text: text, key: tokenKey("text", text), start: previousEnd, end: nodeEnd,
				line0: lineAt(starts, previousEnd), line1: lineAt(starts, nodeEnd-1),
				path: []string{kind, "text"},
			})
		}
		return
	}
	for i := 0; i < node.ChildCount(); i++ {
		addHTMLWhitespace(node.Child(i), lang, source, starts, tokens)
	}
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

func editsBetween(a, b []leafToken) []tokenEdit {
	ak, bk := make([]string, len(a)), make([]string, len(b))
	for i := range a {
		ak[i] = a[i].key
	}
	for i := range b {
		bk[i] = b[i].key
	}
	ops := diff.Lines(ak, bk)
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
	return edits
}

func fillChange(result *Result, change *Change, a, b []string, oldTokens, newTokens []leafToken, oldSide, newSide parsedSide, moved [2]map[int]bool) {
	oldText := changeText(a, change.A0, change.A1)
	newText := changeText(b, change.B0, change.B1)
	edits := editsBetween(oldTokens, newTokens)
	equalTokens, equalCode, oldSolid, newSolid := 0, 0, tokenSolid(oldTokens), tokenSolid(newTokens)
	oldComments, newComments := make([]string, 0), make([]string, 0)
	oldCode, newCode := make([]string, 0), make([]string, 0)
	for _, token := range oldTokens {
		if token.comment {
			oldComments = append(oldComments, token.key)
		} else {
			oldCode = append(oldCode, token.key)
		}
	}
	for _, token := range newTokens {
		if token.comment {
			newComments = append(newComments, token.key)
		} else {
			newCode = append(newCode, token.key)
		}
	}
	// Use exact sequence sharing rather than positional sharing for the
	// confidence threshold.
	for _, op := range diff.Lines(tokenKeys(oldTokens), tokenKeys(newTokens)) {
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
			oldRanges, newRanges, ok := diff.Words(oldToken.text, newToken.text)
			if ok {
				equalTokens += min(unchangedSolid(oldToken.text, oldRanges), unchangedSolid(newToken.text, newRanges))
			}
		}
	}
	if (len(oldTokens) == 0) != (len(newTokens) == 0) {
		return
	}
	// Alike enough to show side by side: much of both is the same, or most
	// of the smaller side is (a block that grew).
	// Code says it, where there is code: comments are often rewritten.
	alike := equalTokens*5 >= max(oldSolid, newSolid)*2 ||
		equalTokens*10 >= min(oldSolid, newSolid)*7 ||
		len(oldCode) > 0 && len(newCode) > 0 && equalCode*10 >= min(codeSolid(oldTokens), codeSolid(newTokens))*7
	if len(oldTokens) > 0 && len(newTokens) > 0 && !alike {
		return
	}
	if change.A0 < change.A1 && change.B0 < change.B1 {
		for line := change.A0; line < change.A1; line++ {
			if !moved[0][line] {
				result.Marks[0][line] = nil
			}
		}
		for line := change.B0; line < change.B1; line++ {
			if !moved[1][line] {
				result.Marks[1][line] = nil
			}
		}
	}
	change.Formatting = oldText != newText && len(oldTokens) > 0 && sameTokenKeys(oldTokens, newTokens) && sameTreePaths(oldTokens, newTokens)
	change.Comments = !sameStrings(oldComments, newComments) && sameStrings(oldCode, newCode)
	addLinePairs(result.Pairs, change, oldSide, newSide, moved)
	markEdits(edits, oldSide, newSide, result.Marks)
}

func changeText(lines []string, from, to int) string {
	if from < 0 || to < from || from >= len(lines) || to > len(lines) {
		return ""
	}
	return strings.Join(lines[from:to], "\n")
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

func sameTokenKeys(a, b []leafToken) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].key != b[i].key {
			return false
		}
	}
	return true
}

func sameTreePaths(a, b []leafToken) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !sameStrings(a[i].path, b[i].path) {
			return false
		}
	}
	return true
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func markEdits(edits []tokenEdit, oldSide, newSide parsedSide, marks [2]map[int][][2]int) {
	for _, edit := range edits {
		n := min(len(edit.deleted), len(edit.inserted))
		for i := 0; i < n; i++ {
			oldToken, newToken := edit.deleted[i], edit.inserted[i]
			if oldToken.kind == newToken.kind {
				markTokenDifference(oldToken, newToken, oldSide, newSide, marks)
				continue
			}
			addTokenRange(marks[0], oldSide, oldToken.start, oldToken.end)
			addTokenRange(marks[1], newSide, newToken.start, newToken.end)
		}
		for _, token := range edit.deleted[n:] {
			addTokenRange(marks[0], oldSide, token.start, token.end)
		}
		for _, token := range edit.inserted[n:] {
			addTokenRange(marks[1], newSide, token.start, token.end)
		}
	}
}

func markTokenDifference(oldToken, newToken leafToken, oldSide, newSide parsedSide, marks [2]map[int][][2]int) {
	oldRanges, newRanges, ok := diff.Words(oldToken.text, newToken.text)
	if ok {
		for _, r := range oldRanges {
			addTokenRange(marks[0], oldSide, oldToken.start+r[0], oldToken.start+r[1])
		}
		for _, r := range newRanges {
			addTokenRange(marks[1], newSide, newToken.start+r[0], newToken.start+r[1])
		}
		return
	}
	if !strings.Contains(oldToken.text, "\n") && !strings.Contains(newToken.text, "\n") {
		addTokenRange(marks[0], oldSide, oldToken.start, oldToken.end)
		addTokenRange(marks[1], newSide, newToken.start, newToken.end)
		return
	}
	oldLines, newLines := strings.Split(oldToken.text, "\n"), strings.Split(newToken.text, "\n")
	ops := diff.Lines(oldLines, newLines)
	for i := 0; i < len(ops); {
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
		lineOffset := func(lines []string, line int) int {
			offset := 0
			for index := 0; index < line; index++ {
				offset += len(lines[index]) + 1
			}
			return offset
		}
		paired := min(len(deleted), len(inserted))
		for j := 0; j < paired; j++ {
			ra, rb, lineOK := diff.Words(deleted[j], inserted[j])
			oldStart := oldToken.start + lineOffset(oldLines, a0+j)
			newStart := newToken.start + lineOffset(newLines, b0+j)
			if lineOK {
				for _, r := range ra {
					addTokenRange(marks[0], oldSide, oldStart+r[0], oldStart+r[1])
				}
				for _, r := range rb {
					addTokenRange(marks[1], newSide, newStart+r[0], newStart+r[1])
				}
			} else {
				addTokenRange(marks[0], oldSide, oldStart, oldStart+len(deleted[j]))
				addTokenRange(marks[1], newSide, newStart, newStart+len(inserted[j]))
			}
		}
		for j, line := range deleted[paired:] {
			start := oldToken.start + lineOffset(oldLines, a0+paired+j)
			addTokenRange(marks[0], oldSide, start, start+len(line))
		}
		for j, line := range inserted[paired:] {
			start := newToken.start + lineOffset(newLines, b0+paired+j)
			addTokenRange(marks[1], newSide, start, start+len(line))
		}
	}
}

func addTokenRange(marks map[int][][2]int, side parsedSide, start, end int) {
	if start < 0 || end > len(side.source) || start >= end {
		return
	}
	for line := lineAt(side.starts, start); line <= lineAt(side.starts, end-1); line++ {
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

func addLinePairs(pairs map[int]int, change *Change, a, b parsedSide, moved [2]map[int]bool) {
	oldLines := unmovedLines(tokenLines(a, change.A0, change.A1), moved[0])
	newLines := unmovedLines(tokenLines(b, change.B0, change.B1), moved[1])
	if len(oldLines) == 0 || len(newLines) == 0 {
		return
	}
	if len(oldLines)*len(newLines) <= 200_000 {
		pairLinesDP(pairs, oldLines, newLines)
		return
	}
	pairLinesGreedy(pairs, oldLines, newLines)
}

type lineTokenSet struct {
	line   int
	tokens []string
}

func tokenLines(side parsedSide, from, to int) []lineTokenSet {
	if from >= to {
		return nil
	}
	out := make([]lineTokenSet, to-from)
	for i := range out {
		out[i].line = from + i
	}
	for _, token := range side.tokens {
		for line := max(from, token.line0); line <= min(to-1, token.line1); line++ {
			if token.comment { // an edited comment goes with what it was, by its words
				lo, hi := side.starts[line], side.starts[line]+len(side.sourceLines[line])
				lo, hi = max(lo, token.start), min(hi, token.end)
				if lo < hi {
					out[line-from].tokens = append(out[line-from].tokens, strings.Fields(string(side.source[lo:hi]))...)
				}
				continue
			}
			out[line-from].tokens = append(out[line-from].tokens, token.key)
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

func pairLinesDP(pairs map[int]int, a, b []lineTokenSet) {
	width := len(b) + 1
	score := make([]int32, (len(a)+1)*width)
	shared := make([]uint16, len(a)*len(b))
	for i := range a {
		for j := range b {
			n := lineShared(a[i].tokens, b[j].tokens)
			if n > 65535 {
				n = 65535
			}
			shared[i*len(b)+j] = uint16(n)
		}
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			best := max(score[(i+1)*width+j], score[i*width+j+1])
			if n := shared[i*len(b)+j]; n > 0 {
				match := score[(i+1)*width+j+1] + int32(n)*1024 + 1
				best = max(best, match)
			}
			score[i*width+j] = best
		}
	}
	for i, j := 0, 0; i < len(a) && j < len(b); {
		if n := shared[i*len(b)+j]; n > 0 {
			match := score[(i+1)*width+j+1] + int32(n)*1024 + 1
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

func pairLinesGreedy(pairs map[int]int, a, b []lineTokenSet) {
	positions := make(map[string][]int)
	for j, line := range b {
		for _, key := range line.tokens {
			positions[key] = append(positions[key], j)
		}
	}
	cursor := 0
	for _, old := range a {
		counts := make(map[int]int)
		for _, key := range old.tokens {
			at := positions[key]
			i := sort.SearchInts(at, cursor)
			for ; i < len(at) && i < sort.SearchInts(at, cursor)+32; i++ {
				counts[at[i]]++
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

func mergeMarks(result *Result, lines [2][]string) {
	for side := range result.Marks {
		for line, ranges := range result.Marks[side] {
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

func finalizeMarks(result *Result, a, b []string) {
	mergeMarks(result, [2][]string{a, b})
}
