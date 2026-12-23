package semdiff

import (
	"bytes"
	"sort"
	"strings"

	"github.com/odvcencio/gotreesitter"
)

type rawSymbol struct {
	kind       string
	name       string
	qualified  string
	nodeType   string
	start      int
	end        int
	line0      int
	line1      int
	bodyStart  int
	fileLevel  bool // nothing above it holds it, and no comment touches it
	documented bool // fileLevel, but for a comment right above it
	statements [][2]int
	children   []int
}

func extractSymbol(budget *workBudget, node *gotreesitter.Node, lang *gotreesitter.Language, src []byte, starts []int) (rawSymbol, bool) {
	nodeType := node.Type(lang)
	kind, topLevel := symbolKind(lang.Name, nodeType)
	if kind == "" {
		return rawSymbol{}, false
	}
	name := node.ChildByFieldName("name", lang)
	if name == nil {
		name = firstIdentifier(budget, node, lang)
	}
	if name == nil {
		return rawSymbol{}, false
	}
	start, end := int(node.StartByte()), int(node.EndByte())
	nameStart, nameEnd := int(name.StartByte()), int(name.EndByte())
	if start < 0 || end > len(src) || start >= end || nameStart < 0 || nameEnd > len(src) || nameStart >= nameEnd {
		return rawSymbol{}, false
	}
	if topLevel && !isTopLevel(budget, node, lang) {
		return rawSymbol{}, false
	}
	budget.take(nameEnd - nameStart)
	rawName := string(src[nameStart:nameEnd])
	qualified := rawName
	if lang.Name == "go" && nodeType == "method_declaration" {
		receiver := node.ChildByFieldName("receiver", lang)
		if receiver == nil && node.ChildCount() > 0 {
			receiver = node.Child(0)
		}
		if receiver != nil {
			if recvType := receiverType(budget, receiver, lang, src); recvType != "" {
				qualified = recvType + "." + rawName
			}
		}
	}
	if lang.Name == "rust" && nodeType == "function_item" {
		for parent := node.Parent(); parent != nil; parent = parent.Parent() {
			budget.take(1)
			if parent.Type(lang) != "impl_item" {
				continue
			}
			kind = "method"
			if typ := parent.ChildByFieldName("type", lang); typ != nil {
				budget.take(int(typ.EndByte() - typ.StartByte()))
				qualified = string(src[typ.StartByte():typ.EndByte()]) + "." + rawName
			} else {
				for i := 0; i < parent.ChildCount(); i++ {
					budget.take(1)
					child := parent.Child(i)
					if child != nil && child.IsNamed() && child.Type(lang) != "declaration_list" {
						budget.take(int(child.EndByte() - child.StartByte()))
						qualified = string(src[child.StartByte():child.EndByte()]) + "." + rawName
						break
					}
				}
			}
			break
		}
	}
	parent := node.Parent()
	symbol := rawSymbol{
		kind: kind, name: rawName, qualified: qualified, nodeType: nodeType,
		start: start, end: end, line0: lineAt(starts, start), line1: lineAt(starts, end-1) + 1,
		fileLevel: parent != nil && parent.Parent() == nil,
	}
	if !symbol.fileLevel {
		return symbol, true
	}
	if prev := node.PrevSibling(); prev != nil && strings.Contains(prev.Type(lang), "comment") &&
		int(prev.EndPoint().Row)+1 >= symbol.line0 {
		symbol.fileLevel, symbol.documented = false, true
		return symbol, true
	}
	if body := node.ChildByFieldName("body", lang); body != nil {
		symbol.bodyStart = int(body.StartByte())
		if lang.Name == "go" && body.Type(lang) == "block" {
			symbol.statements = outerStatements(budget, body, lang)
		}
	}
	return symbol, true
}

func outerStatements(budget *workBudget, body *gotreesitter.Node, lang *gotreesitter.Language) [][2]int {
	for i := 0; i < body.ChildCount(); i++ {
		budget.take(1)
		list := body.Child(i)
		if list == nil || list.Type(lang) != "statement_list" {
			continue
		}
		var statements [][2]int
		for j := 0; j < list.ChildCount(); j++ {
			budget.take(1)
			child := list.Child(j)
			if child != nil && child.IsNamed() {
				statements = append(statements, [2]int{int(child.StartByte()), int(child.EndByte())})
			}
		}
		return statements
	}
	return nil
}

func firstIdentifier(budget *workBudget, node *gotreesitter.Node, lang *gotreesitter.Language) *gotreesitter.Node {
	if node == nil {
		return nil
	}
	for i := 0; i < node.ChildCount(); i++ {
		budget.take(1)
		child := node.Child(i)
		if child == nil {
			continue
		}
		if identifierKind(child.Type(lang)) {
			return child
		}
		if child.IsNamed() {
			if found := firstIdentifier(budget, child, lang); found != nil {
				return found
			}
		}
	}
	return nil
}

func receiverType(budget *workBudget, node *gotreesitter.Node, lang *gotreesitter.Language, src []byte) string {
	if typ := node.ChildByFieldName("type", lang); typ != nil {
		budget.take(int(typ.EndByte() - typ.StartByte()))
		return string(src[typ.StartByte():typ.EndByte()])
	}
	if typ := descendantField(budget, node, "type", lang); typ != nil {
		budget.take(int(typ.EndByte() - typ.StartByte()))
		return string(src[typ.StartByte():typ.EndByte()])
	}
	budget.take(int(node.EndByte() - node.StartByte()))
	text := strings.TrimSpace(string(src[node.StartByte():node.EndByte()]))
	text = strings.Trim(text, "()")
	parts := strings.Fields(text)
	if len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return ""
}

func descendantField(budget *workBudget, node *gotreesitter.Node, name string, lang *gotreesitter.Language) *gotreesitter.Node {
	for i := 0; i < node.ChildCount(); i++ {
		budget.take(1)
		child := node.Child(i)
		if child == nil {
			continue
		}
		if node.FieldNameForChild(i, lang) == name {
			return child
		}
		if found := descendantField(budget, child, name, lang); found != nil {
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

func isTopLevel(budget *workBudget, node *gotreesitter.Node, lang *gotreesitter.Language) bool {
	for parent := node.Parent(); parent != nil; parent = parent.Parent() {
		budget.take(1)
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

func finishSymbols(budget *workBudget, side *parsedSide) bool {
	const maxQualifiedNameBytes = 4 << 10
	symbols := side.symbols
	sort.SliceStable(symbols, func(i, j int) bool {
		budget.take(1)
		if symbols[i].start != symbols[j].start {
			return symbols[i].start < symbols[j].start
		}
		return symbols[i].end > symbols[j].end
	})
	stack := make([]int, 0, 16)
	for i := range symbols {
		budget.take(1)
		for len(stack) > 0 && symbols[stack[len(stack)-1]].end < symbols[i].end {
			stack = stack[:len(stack)-1]
		}
		if len(stack) > 0 {
			parent := &symbols[stack[len(stack)-1]]
			symbol := &symbols[i]
			parent.children = append(parent.children, i)
			if symbol.kind == "func" {
				switch parent.kind {
				case "class", "type", "interface":
					symbol.kind = "method"
				}
			}
			if symbol.qualified == symbol.name {
				n := len(parent.qualified) + 1 + len(symbol.name)
				if n > maxQualifiedNameBytes {
					return false
				}
				budget.take(n)
				symbol.qualified = parent.qualified + "." + symbol.name
			}
		}
		if len(symbols[i].qualified) > maxQualifiedNameBytes {
			return false
		}
		stack = append(stack, i)
	}
	return true
}

func compareSymbols(budget *workBudget, changes []Change, a, b parsedSide, moves []Move, renames []Rename) []Symbol {
	if len(changes) == 0 {
		return nil
	}
	errors, content := make([]int, len(changes)+1), make([]int, len(changes)+1)
	for i, change := range changes {
		budget.take(1)
		errors[i+1], content[i+1] = errors[i], content[i]
		if changeHasError(change, 0, a) || changeHasError(change, 1, b) {
			errors[i+1]++
		}
		if !change.Formatting {
			content[i+1]++
		}
	}
	byName := make(map[moveName][]int)
	for j, symbol := range b.symbols {
		budget.take(1)
		key := moveSymbolName(symbol)
		byName[key] = append(byName[key], j)
	}
	renamed := make(map[string]string, len(renames))
	for _, rename := range renames {
		budget.take(1)
		renamed[rename.From] = rename.To
	}
	matched := make([]bool, len(b.symbols))
	var out []Symbol
	for i, old := range a.symbols {
		budget.take(1)
		from, to := symbolChanges(old, 0, changes)
		key := moveSymbolName(old)
		j := chooseSymbol(budget, a, b, old, byName[key], matched)
		if j < 0 && old.qualified == old.name && renamed[old.name] != "" {
			key.name = renamed[old.name]
			j = chooseSymbol(budget, a, b, old, byName[key], matched)
		}
		if j < 0 {
			if from < to && errors[from] == errors[to] {
				pos := correspondingPosition(old.line0, changes, 0)
				out = append(out, Symbol{Kind: old.kind, Name: old.qualified, What: Removed, A0: old.line0, A1: old.line1, B0: pos, B1: pos})
			}
			continue
		}
		matched[j] = true
		new := b.symbols[j]
		left, right := symbolChanges(new, 1, changes)
		if (from == to && left == right) || errors[from] != errors[to] || errors[left] != errors[right] {
			continue
		}
		moved := symbolMoved(budget, old, new, moves)
		if !moved && sameOwnText(budget, a, b, i, j) {
			continue
		}
		what, oldName := Modified, ""
		switch {
		case moved:
			what = Moved
		case old.qualified != new.qualified:
			what, oldName = Renamed, old.qualified
		case content[from] == content[to] && content[left] == content[right]:
			what = Reformatted
		}
		out = append(out, Symbol{Kind: new.kind, Name: new.qualified, Old: oldName, What: what, A0: old.line0, A1: old.line1, B0: new.line0, B1: new.line1})
	}
	for j, added := range b.symbols {
		budget.take(1)
		if matched[j] {
			continue
		}
		from, to := symbolChanges(added, 1, changes)
		if from < to && errors[from] == errors[to] {
			pos := correspondingPosition(added.line0, changes, 1)
			out = append(out, Symbol{Kind: added.kind, Name: added.qualified, What: Added, A0: pos, A1: pos, B0: added.line0, B1: added.line1})
		}
	}
	sortSymbols(out)
	return out
}

func chooseSymbol(budget *workBudget, a, b parsedSide, old rawSymbol, candidates []int, matched []bool) int {
	// Long overload lists do not provide enough evidence for a match.
	if len(candidates) > 128 {
		return -1
	}
	best, bestExact, bestDistance := -1, false, int(^uint(0)>>1)
	for _, j := range candidates {
		budget.take(1)
		if matched[j] {
			continue
		}
		new := b.symbols[j]
		left, right := a.source[old.start:old.end], b.source[new.start:new.end]
		exact := false
		if len(left) == len(right) && !bestExact {
			budget.take(len(left))
			exact = bytes.Equal(left, right)
		}
		distance := abs(old.line0 - new.line0)
		if best < 0 || exact && !bestExact || exact == bestExact && distance < bestDistance {
			best, bestExact, bestDistance = j, exact, distance
		}
	}
	return best
}

func symbolMoved(budget *workBudget, old, new rawSymbol, moves []Move) bool {
	for _, move := range moves {
		budget.take(1)
		if !move.Edited && move.Name == old.qualified && move.A0 <= old.line0 && move.A1 >= old.line1 && move.B0 <= new.line0 && move.B1 >= new.line1 {
			return true
		}
	}
	return false
}

func changeLines(change Change, side int) (int, int) {
	if side == 1 {
		return change.B0, change.B1
	}
	return change.A0, change.A1
}

func symbolChanges(symbol rawSymbol, side int, changes []Change) (int, int) {
	first := sort.Search(len(changes), func(i int) bool {
		from, to := changeLines(changes[i], side)
		return to > symbol.line0 || from == to && from == symbol.line0
	})
	end := first + sort.Search(len(changes)-first, func(i int) bool {
		from, _ := changeLines(changes[first+i], side)
		return from >= symbol.line1
	})
	return first, end
}

func correspondingPosition(line int, changes []Change, side int) int {
	i := sort.Search(len(changes), func(i int) bool {
		_, to := changeLines(changes[i], side)
		return to >= line
	})
	if i < len(changes) {
		from, _ := changeLines(changes[i], side)
		if line >= from {
			pos, _ := changeLines(changes[i], 1-side)
			return pos
		}
	}
	return 0
}

func sameOwnText(budget *workBudget, a, b parsedSide, i, j int) bool {
	old, new := a.symbols[i], b.symbols[j]
	if len(old.children) != len(new.children) {
		return false
	}
	x, y := old.start, new.start
	for k, child := range old.children {
		other := new.children[k]
		p, q := a.symbols[child], b.symbols[other]
		if !sameText(budget, a.source[x:p.start], b.source[y:q.start]) {
			return false
		}
		x, y = p.end, q.end
	}
	return sameText(budget, a.source[x:old.end], b.source[y:new.end])
}

func sameText(budget *workBudget, a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	budget.take(len(a))
	return bytes.Equal(a, b)
}

func orderedShare(budget *workBudget, a, b []string) int {
	positions := make(map[string][]int, len(b))
	for i, key := range b {
		budget.take(1 + len(key))
		positions[key] = append(positions[key], i)
	}
	cursor, count := 0, 0
	for _, key := range a {
		budget.take(1 + len(key))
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

func setChangeSymbols(budget *workBudget, result *Result, old, new []rawSymbol, a, b parsedSide) {
	if len(result.Changes) > 512 {
		return
	}
	for i := range result.Changes {
		budget.take(1)
		change := &result.Changes[i]
		if changeHasError(*change, 0, a) || changeHasError(*change, 1, b) {
			continue
		}
		bestName, bestWidth := "", int(^uint(0)>>1)
		for _, symbol := range new {
			budget.take(1)
			if symbol.line0 <= change.B0 && symbol.line1 >= change.B1 && symbol.line1-symbol.line0 < bestWidth {
				bestName, bestWidth = symbol.qualified, symbol.line1-symbol.line0
			}
		}
		if bestName == "" {
			for _, symbol := range old {
				budget.take(1)
				if symbol.line0 <= change.A0 && symbol.line1 >= change.A1 && symbol.line1-symbol.line0 < bestWidth {
					bestName, bestWidth = symbol.qualified, symbol.line1-symbol.line0
				}
			}
		}
		change.Symbol = bestName
	}
}
