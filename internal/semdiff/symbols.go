package semdiff

import (
	"sort"
	"strings"

	"github.com/odvcencio/gotreesitter"
)

type rawSymbol struct {
	kind      string
	name      string
	qualified string
	nodeType  string
	start     int
	end       int
	line0     int
	line1     int
	nameStart int
	nameEnd   int
	nameKey   string
	keys      []string
	bodyKeys  []string
	parent    int
	children  []int
}

func extractSymbol(node *gotreesitter.Node, lang *gotreesitter.Language, src []byte, starts []int) (rawSymbol, bool) {
	nodeType := node.Type(lang)
	kind, topLevel := symbolKind(lang.Name, nodeType)
	if kind == "" {
		return rawSymbol{}, false
	}
	name := node.ChildByFieldName("name", lang)
	if name == nil {
		name = firstIdentifier(node, lang)
	}
	if name == nil {
		return rawSymbol{}, false
	}
	start, end := int(node.StartByte()), int(node.EndByte())
	nameStart, nameEnd := int(name.StartByte()), int(name.EndByte())
	if start < 0 || end > len(src) || start >= end || nameStart < 0 || nameEnd > len(src) || nameStart >= nameEnd {
		return rawSymbol{}, false
	}
	if topLevel && !isTopLevel(node, lang) {
		return rawSymbol{}, false
	}
	rawName := string(src[nameStart:nameEnd])
	qualified := rawName
	if lang.Name == "go" && nodeType == "method_declaration" {
		receiver := node.ChildByFieldName("receiver", lang)
		if receiver == nil && node.ChildCount() > 0 {
			receiver = node.Child(0)
		}
		if receiver != nil {
			if recvType := receiverType(receiver, lang, src); recvType != "" {
				qualified = recvType + "." + rawName
			}
		}
	}
	if lang.Name == "rust" && nodeType == "function_item" {
		for parent := node.Parent(); parent != nil; parent = parent.Parent() {
			if parent.Type(lang) != "impl_item" {
				continue
			}
			kind = "method"
			if typ := parent.ChildByFieldName("type", lang); typ != nil {
				qualified = string(src[typ.StartByte():typ.EndByte()]) + "." + rawName
			} else {
				for i := 0; i < parent.ChildCount(); i++ {
					child := parent.Child(i)
					if child != nil && child.IsNamed() && child.Type(lang) != "declaration_list" {
						qualified = string(src[child.StartByte():child.EndByte()]) + "." + rawName
						break
					}
				}
			}
			break
		}
	}
	return rawSymbol{
		kind: kind, name: rawName, qualified: qualified, nodeType: nodeType,
		start: start, end: end, line0: lineAt(starts, start), line1: lineAt(starts, end-1) + 1,
		nameStart: nameStart, nameEnd: nameEnd, nameKey: string(src[nameStart:nameEnd]),
		parent: -1,
	}, true
}

func firstIdentifier(node *gotreesitter.Node, lang *gotreesitter.Language) *gotreesitter.Node {
	if node == nil {
		return nil
	}
	for i := 0; i < node.ChildCount(); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		if identifierKind(child.Type(lang)) {
			return child
		}
		if child.IsNamed() {
			if found := firstIdentifier(child, lang); found != nil {
				return found
			}
		}
	}
	return nil
}

func receiverType(node *gotreesitter.Node, lang *gotreesitter.Language, src []byte) string {
	if typ := node.ChildByFieldName("type", lang); typ != nil {
		return string(src[typ.StartByte():typ.EndByte()])
	}
	if typ := descendantField(node, "type", lang); typ != nil {
		return string(src[typ.StartByte():typ.EndByte()])
	}
	text := strings.TrimSpace(string(src[node.StartByte():node.EndByte()]))
	text = strings.Trim(text, "()")
	parts := strings.Fields(text)
	if len(parts) > 0 {
		return parts[len(parts)-1]
	}
	var find func(*gotreesitter.Node) string
	find = func(current *gotreesitter.Node) string {
		if current == nil {
			return ""
		}
		if current.Type(lang) == "parameter_declaration" {
			for i := 0; i < current.ChildCount(); i++ {
				part := current.Child(i)
				if part != nil && part.IsNamed() && !identifierKind(part.Type(lang)) {
					return string(src[part.StartByte():part.EndByte()])
				}
			}
		}
		for i := 0; i < current.ChildCount(); i++ {
			if typ := find(current.Child(i)); typ != "" {
				return typ
			}
		}
		return ""
	}
	return find(node)
}

func descendantField(node *gotreesitter.Node, name string, lang *gotreesitter.Language) *gotreesitter.Node {
	for i := 0; i < node.ChildCount(); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		if node.FieldNameForChild(i, lang) == name {
			return child
		}
		if found := descendantField(child, name, lang); found != nil {
			return found
		}
	}
	return nil
}

func symbolKind(language, nodeType string) (string, bool) {
	switch language {
	case "go":
		switch nodeType {
		case "function_declaration":
			return "func", false
		case "method_declaration":
			return "method", false
		case "type_spec":
			return "type", true
		case "const_spec":
			return "const", true
		case "var_spec":
			return "var", true
		case "type_declaration", "const_declaration", "var_declaration":
			return "", false
		}
	case "javascript", "typescript", "tsx", "jsx":
		switch nodeType {
		case "function_declaration", "function_signature":
			return "func", false
		case "method_definition", "method_signature":
			return "method", false
		case "class_declaration", "abstract_class_declaration":
			return "class", false
		case "interface_declaration":
			return "interface", false
		case "type_alias_declaration":
			return "type", false
		case "enum_declaration":
			return "enum", false
		case "variable_declarator":
			return "var", true
		}
	case "python":
		switch nodeType {
		case "function_definition":
			return "func", false
		case "class_definition":
			return "class", false
		case "assignment":
			return "var", true
		}
	case "rust":
		switch nodeType {
		case "function_item", "function_signature_item":
			return "func", false
		case "struct_item", "union_item":
			return "type", false
		case "enum_item":
			return "enum", false
		case "trait_item":
			return "interface", false
		case "type_item":
			return "type", false
		case "const_item":
			return "const", true
		case "static_item":
			return "var", true
		case "mod_item":
			return "module", false
		}
	case "java":
		switch nodeType {
		case "method_declaration":
			return "method", false
		case "constructor_declaration":
			return "method", false
		case "class_declaration", "record_declaration":
			return "class", false
		case "interface_declaration":
			return "interface", false
		case "enum_declaration":
			return "enum", false
		case "annotation_type_declaration":
			return "interface", false
		}
	case "c", "cpp":
		switch nodeType {
		case "function_definition":
			return "func", false
		case "struct_specifier", "class_specifier":
			return "type", false
		case "enum_specifier":
			return "enum", false
		case "type_definition":
			return "type", true
		case "init_declarator":
			return "var", true
		}
	case "c_sharp":
		switch nodeType {
		case "method_declaration", "constructor_declaration":
			return "method", false
		case "local_function_statement":
			return "func", false
		case "class_declaration", "record_declaration":
			return "class", false
		case "struct_declaration":
			return "type", false
		case "interface_declaration":
			return "interface", false
		case "enum_declaration":
			return "enum", false
		}
	case "ruby":
		switch nodeType {
		case "method", "singleton_method":
			return "method", false
		case "class":
			return "class", false
		case "module":
			return "module", false
		case "assignment":
			return "var", true
		}
	case "php":
		switch nodeType {
		case "function_definition":
			return "func", false
		case "method_declaration":
			return "method", false
		case "class_declaration":
			return "class", false
		case "interface_declaration":
			return "interface", false
		case "trait_declaration":
			return "type", false
		case "enum_declaration":
			return "enum", false
		case "const_element":
			return "const", true
		}
	case "swift":
		switch nodeType {
		case "function_declaration":
			return "func", false
		case "class_declaration":
			return "class", false
		case "struct_declaration":
			return "type", false
		case "protocol_declaration":
			return "interface", false
		case "enum_declaration":
			return "enum", false
		case "typealias_declaration":
			return "type", false
		case "property_declaration":
			return "var", true
		}
	case "kotlin":
		switch nodeType {
		case "function_declaration":
			return "func", false
		case "class_declaration":
			return "class", false
		case "object_declaration":
			return "class", false
		case "type_alias":
			return "type", false
		case "property_declaration":
			return "var", true
		}
	}
	// Some grammar revisions use different node names but retain a declaration
	// node and the standard name field.
	if strings.Contains(nodeType, "field") || strings.Contains(nodeType, "parameter") || strings.Contains(nodeType, "declarator") {
		return "", false
	}
	if strings.Contains(nodeType, "declaration") || strings.HasSuffix(nodeType, "_item") {
		switch {
		case strings.Contains(nodeType, "function"), strings.Contains(nodeType, "method"):
			return "func", false
		case strings.Contains(nodeType, "class"):
			return "class", false
		case strings.Contains(nodeType, "interface"), strings.Contains(nodeType, "protocol"):
			return "interface", false
		case strings.Contains(nodeType, "enum"):
			return "enum", false
		case strings.Contains(nodeType, "type"), strings.Contains(nodeType, "struct"):
			return "type", false
		case strings.Contains(nodeType, "const"):
			return "const", true
		case strings.Contains(nodeType, "variable"):
			return "var", true
		}
	}
	return "", false
}

func identifierKind(nodeType string) bool {
	switch nodeType {
	case "identifier", "field_identifier", "type_identifier", "property_identifier",
		"simple_identifier", "namespace_identifier", "user_type", "constant", "name",
		"variable_name", "type_name", "property_name", "label_name":
		return true
	}
	return strings.HasSuffix(nodeType, "_identifier")
}

func isTopLevel(node *gotreesitter.Node, lang *gotreesitter.Language) bool {
	for parent := node.Parent(); parent != nil; parent = parent.Parent() {
		switch parent.Type(lang) {
		case "source_file", "program", "translation_unit", "module", "compilation_unit",
			"source", "script", "document", "go_source_file":
			return true
		case "function_definition", "function_declaration", "method_declaration", "method",
			"singleton_method", "class_definition", "class_declaration", "class",
			"struct_item", "struct_declaration", "impl_item", "block", "block_statement",
			"compound_statement", "lambda_expression", "arrow_function":
			return false
		}
	}
	return false
}

func finishSymbols(side *parsedSide) bool {
	symbols := side.symbols
	sort.SliceStable(symbols, func(i, j int) bool {
		if symbols[i].start != symbols[j].start {
			return symbols[i].start < symbols[j].start
		}
		return symbols[i].end > symbols[j].end
	})
	stack := make([]int, 0, 16)
	tokenWork := 0
	for i := range symbols {
		for len(stack) > 0 {
			parent := symbols[stack[len(stack)-1]]
			if parent.end >= symbols[i].end && parent.start <= symbols[i].start {
				break
			}
			stack = stack[:len(stack)-1]
		}
		best := -1
		if len(stack) > 0 {
			best = stack[len(stack)-1]
			symbols[best].children = append(symbols[best].children, i)
		}
		symbols[i].parent = best
		if best >= 0 && symbols[i].kind == "func" {
			switch symbols[best].kind {
			case "class", "type", "interface":
				symbols[i].kind = "method"
			}
		}
		if symbols[i].qualified == "" {
			symbols[i].qualified = symbols[i].name
		}
		if best >= 0 && symbols[i].qualified == symbols[i].name {
			symbols[i].qualified = symbols[best].qualified + "." + symbols[i].name
		}
		from := sort.Search(len(side.tokens), func(j int) bool { return side.tokens[j].start >= symbols[i].start })
		end := sort.Search(len(side.tokens), func(j int) bool { return side.tokens[j].start >= symbols[i].end })
		tokenWork += end - from
		if tokenWork > maxSymbolTokenWork {
			return false
		}
		for j := from; j < len(side.tokens) && side.tokens[j].start < symbols[i].end; j++ {
			token := side.tokens[j]
			if token.end <= symbols[i].end {
				symbols[i].keys = append(symbols[i].keys, token.key)
			}
		}
		symbols[i].bodyKeys = append([]string(nil), symbols[i].keys...)
		if symbols[i].nameKey != "" {
			for j, key := range symbols[i].bodyKeys {
				if key == symbols[i].nameKey || strings.HasSuffix(key, "\x00"+symbols[i].nameKey) {
					symbols[i].bodyKeys = append(symbols[i].bodyKeys[:j], symbols[i].bodyKeys[j+1:]...)
					break
				}
			}
		}
		stack = append(stack, i)
	}
	side.symbols = symbols
	return true
}

func compareSymbols(changes []Change, a, b parsedSide, moves []Move) []Symbol {
	matchesA := make([]int, len(a.symbols))
	matchesB := make([]int, len(b.symbols))
	for i := range matchesA {
		matchesA[i] = -1
	}
	for i := range matchesB {
		matchesB[i] = -1
	}
	// Keep same-name overloads in source order, preferring identical bodies.
	byName := make(map[string][]int, len(b.symbols))
	byExact := make(map[string][]int, len(b.symbols))
	newByChange := make([][]int, len(changes))
	for j, symbol := range b.symbols {
		nameKey := symbol.kind + "\x00" + symbol.qualified
		byName[nameKey] = append(byName[nameKey], j)
		byExact[nameKey+"\x00"+tokenSequenceKey(symbol.keys)] = append(byExact[nameKey+"\x00"+tokenSequenceKey(symbol.keys)], j)
		for _, changeIndex := range touchedChangeIndexes(symbol, 1, changes) {
			newByChange[changeIndex] = append(newByChange[changeIndex], j)
		}
	}
	for i := range a.symbols {
		best, bestExact, bestDistance := -1, false, int(^uint(0)>>1)
		nameKey := a.symbols[i].kind + "\x00" + a.symbols[i].qualified
		candidates := byName[nameKey]
		if len(candidates) > 128 {
			candidates = byExact[nameKey+"\x00"+tokenSequenceKey(a.symbols[i].keys)]
		}
		for _, j := range candidates {
			if matchesB[j] >= 0 {
				continue
			}
			exact := sameStrings(a.symbols[i].keys, b.symbols[j].keys)
			distance := abs(a.symbols[i].line0 - b.symbols[j].line0)
			if best < 0 || exact && !bestExact || exact == bestExact && distance < bestDistance {
				best, bestExact, bestDistance = j, exact, distance
			}
		}
		if best >= 0 {
			matchesA[i], matchesB[best] = best, i
		}
	}
	// Pair renamed declarations by body similarity and position.
	for i := range a.symbols {
		if matchesA[i] >= 0 || !symbolTouched(a.symbols[i], 0, changes) {
			continue
		}
		best, bestScore, bestDistance := -1, 0, int(^uint(0)>>1)
		var candidates []int
		for _, changeIndex := range touchedChangeIndexes(a.symbols[i], 0, changes) {
			candidates = append(candidates, newByChange[changeIndex]...)
		}
		sort.Ints(candidates)
		if len(candidates) > 128 {
			continue
		}
		lastCandidate := -1
		for _, j := range candidates {
			if j == lastCandidate {
				continue
			}
			lastCandidate = j
			if matchesB[j] >= 0 || a.symbols[i].kind != b.symbols[j].kind || !symbolTouched(b.symbols[j], 1, changes) {
				continue
			}
			score := orderedShare(a.symbols[i].bodyKeys, b.symbols[j].bodyKeys)
			distance := abs(a.symbols[i].line0 - b.symbols[j].line0)
			if score > bestScore || score == bestScore && distance < bestDistance {
				best, bestScore, bestDistance = j, score, distance
			}
		}
		if best >= 0 {
			denom := max(len(a.symbols[i].bodyKeys), len(b.symbols[best].bodyKeys))
			if bestScore > 0 && bestScore*100 >= denom*70 {
				matchesA[i], matchesB[best] = best, i
			}
		}
	}
	var out []Symbol
	for i, old := range a.symbols {
		j := matchesA[i]
		if j < 0 {
			if !symbolTouched(old, 0, changes) || symbolTouchesError(old, 0, changes, a, b) {
				continue
			}
			pos := correspondingPosition(old.line0, changes, 0)
			out = append(out, Symbol{Kind: old.kind, Name: old.qualified, What: Removed, A0: old.line0, A1: old.line1, B0: pos, B1: pos})
			continue
		}
		new := b.symbols[j]
		if (!symbolTouched(old, 0, changes) && !symbolTouched(new, 1, changes)) || symbolTouchesError(old, 0, changes, a, b) || symbolTouchesError(new, 1, changes, a, b) {
			continue
		}
		oldOwn := ownKeys(a, i)
		newOwn := ownKeys(b, j)
		oldText := ownText(a, i)
		newText := ownText(b, j)
		moved := symbolMoved(old, new, moves)
		if sameStrings(oldOwn, newOwn) && old.name == new.name && oldText == newText && !moved {
			continue
		}
		what := Modified
		oldName := ""
		if moved {
			what = Moved
		} else if old.qualified != new.qualified {
			what, oldName = Renamed, old.qualified
		} else if sameStrings(old.keys, new.keys) && sameTreePaths(tokensIn(a.tokens, [2]int{old.start, old.end}), tokensIn(b.tokens, [2]int{new.start, new.end})) {
			what = Reformatted
		} else if sameStrings(oldOwn, newOwn) && oldText != newText && sameTreePaths(tokensIn(a.tokens, [2]int{old.start, old.end}), tokensIn(b.tokens, [2]int{new.start, new.end})) {
			what = Reformatted
		}
		out = append(out, Symbol{Kind: new.kind, Name: new.qualified, Old: oldName, What: what, A0: old.line0, A1: old.line1, B0: new.line0, B1: new.line1})
	}
	for j, added := range b.symbols {
		if matchesB[j] >= 0 || !symbolTouched(added, 1, changes) || symbolTouchesError(added, 1, changes, a, b) {
			continue
		}
		pos := correspondingPosition(added.line0, changes, 1)
		out = append(out, Symbol{Kind: added.kind, Name: added.qualified, What: Added, A0: pos, A1: pos, B0: added.line0, B1: added.line1})
	}
	sortSymbols(out)
	return out
}

func symbolMoved(old, new rawSymbol, moves []Move) bool {
	for _, move := range moves {
		if move.A0 <= old.line0 && move.A1 >= old.line1 && move.B0 <= new.line0 && move.B1 >= new.line1 {
			return true
		}
	}
	return false
}

func symbolTouchesError(symbol rawSymbol, side int, changes []Change, a, b parsedSide) bool {
	for _, index := range touchedChangeIndexes(symbol, side, changes) {
		change := changes[index]
		if changeHasError(change, 0, a) || changeHasError(change, 1, b) {
			return true
		}
	}
	return false
}

func symbolTouched(symbol rawSymbol, side int, changes []Change) bool {
	return len(touchedChangeIndexes(symbol, side, changes)) > 0
}

func touchedChangeIndexes(symbol rawSymbol, side int, changes []Change) []int {
	if len(changes) == 0 {
		return nil
	}
	interval := func(index int) (int, int) {
		change := changes[index]
		from, to := change.A0, change.A1
		if side == 1 {
			from, to = change.B0, change.B1
		}
		return from, to
	}
	first := sort.Search(len(changes), func(index int) bool {
		from, to := interval(index)
		if from == to {
			return from >= symbol.line0
		}
		return to > symbol.line0
	})
	var touched []int
	for i := first; i < len(changes); i++ {
		from, to := interval(i)
		if from == to {
			if from >= symbol.line1 {
				break
			}
			if symbol.line0 <= from {
				touched = append(touched, i)
			}
		} else {
			if from >= symbol.line1 {
				break
			}
			if symbol.line0 < to && from < symbol.line1 {
				touched = append(touched, i)
			}
		}
	}
	return touched
}

func correspondingPosition(line int, changes []Change, fromSide int) int {
	for _, change := range changes {
		from, to, pos := change.A0, change.A1, change.B0
		if fromSide == 1 {
			from, to, pos = change.B0, change.B1, change.A0
		}
		if line >= from && line <= to {
			return pos
		}
	}
	return 0
}

func ownKeys(side parsedSide, index int) []string {
	symbol := side.symbols[index]
	var children [][2]int
	for _, childIndex := range symbol.children {
		if childIndex != index {
			child := side.symbols[childIndex]
			children = append(children, [2]int{child.start, child.end})
		}
	}
	var out []string
	from := sort.Search(len(side.tokens), func(i int) bool { return side.tokens[i].start >= symbol.start })
	for j := from; j < len(side.tokens) && side.tokens[j].start < symbol.end; j++ {
		token := side.tokens[j]
		if token.end > symbol.end {
			continue
		}
		inside := false
		for _, child := range children {
			if token.start >= child[0] && token.end <= child[1] {
				inside = true
				break
			}
		}
		if !inside {
			out = append(out, token.key)
		}
	}
	return out
}

func ownText(side parsedSide, index int) string {
	symbol := side.symbols[index]
	var children [][2]int
	for _, childIndex := range symbol.children {
		if childIndex != index {
			child := side.symbols[childIndex]
			children = append(children, [2]int{child.start, child.end})
		}
	}
	sort.Slice(children, func(i, j int) bool { return children[i][0] < children[j][0] })
	var parts []string
	at := symbol.start
	for _, child := range children {
		if child[0] > at {
			parts = append(parts, string(side.source[at:child[0]]))
		}
		at = max(at, child[1])
	}
	if at < symbol.end {
		parts = append(parts, string(side.source[at:symbol.end]))
	}
	return strings.Join(parts, "\x00")
}

func orderedShare(a, b []string) int {
	positions := make(map[string][]int, len(b))
	for i, key := range b {
		positions[key] = append(positions[key], i)
	}
	cursor, count := 0, 0
	for _, key := range a {
		at := positions[key]
		i := sort.SearchInts(at, cursor)
		if i < len(at) {
			cursor = at[i] + 1
			count++
		}
	}
	return count
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func setChangeSymbols(result *Result, old, new []rawSymbol, a, b parsedSide) {
	if len(result.Changes) > 512 {
		return
	}
	for i := range result.Changes {
		change := &result.Changes[i]
		if changeHasError(*change, 0, a) || changeHasError(*change, 1, b) {
			continue
		}
		bestName, bestWidth := "", int(^uint(0)>>1)
		for _, symbol := range new {
			if symbol.line0 <= change.B0 && symbol.line1 >= change.B1 && symbol.line1-symbol.line0 < bestWidth {
				bestName, bestWidth = symbol.qualified, symbol.line1-symbol.line0
			}
		}
		if bestName == "" {
			for _, symbol := range old {
				if symbol.line0 <= change.A0 && symbol.line1 >= change.A1 && symbol.line1-symbol.line0 < bestWidth {
					bestName, bestWidth = symbol.qualified, symbol.line1-symbol.line0
				}
			}
		}
		change.Symbol = bestName
	}
}
