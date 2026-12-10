package app

import "github.com/lunguini/penne/internal/symbols"

// scopeIndex is a file's definitions as a tree: each one's enclosing
// definition, found once per parse (structureCache.setParsed) from the
// symbols' line ranges. Breadcrumbs and sticky scroll read it.
type scopeIndex struct {
	syms   []symbols.Symbol
	parent []int // the enclosing definition's index in syms, or -1
}

// buildScopes finds each definition's parent: the nearest earlier one whose
// lines hold it. A definition on one line holds nothing (a one-line struct's
// fields are not its children, nor is a one-line type's neighbour).
func buildScopes(syms []symbols.Symbol) scopeIndex {
	x := scopeIndex{syms: syms, parent: make([]int, len(syms))}
	var stack []int
	for i, sym := range syms {
		for len(stack) > 0 {
			top := syms[stack[len(stack)-1]]
			if top.EndLine >= sym.Line && top.EndLine > top.Line {
				break
			}
			stack = stack[:len(stack)-1]
		}
		x.parent[i] = -1
		if len(stack) > 0 {
			x.parent[i] = stack[len(stack)-1]
		}
		stack = append(stack, i)
	}
	return x
}

// scopeKind reports the definitions that hold code: a function or method,
// or a type. Sticky scroll pins only these; breadcrumbs name any.
func scopeKind(kind string) bool {
	switch kind {
	case symbols.KindFunction, symbols.KindMethod, symbols.KindConstructor:
		return true
	}
	return symbols.TypeKind(kind)
}

// at is the definitions around line (0-based), outermost first, as indexes:
// those whose lines hold it. With before, only those that began above it
// (what scrolled out of view over line, not the one it is on).
func (x scopeIndex) at(line int, before bool) []int {
	inner := -1
	for i, sym := range x.syms {
		if sym.Line > line {
			break
		}
		if sym.EndLine >= line && (!before || sym.Line < line) && (inner < 0 || x.within(i, inner)) {
			inner = i
		}
	}
	var chain []int
	for i := inner; i >= 0; i = x.parent[i] {
		chain = append(chain, i)
	}
	for l, r := 0, len(chain)-1; l < r; l, r = l+1, r-1 {
		chain[l], chain[r] = chain[r], chain[l]
	}
	return chain
}

// within reports definition a at or below b in the tree.
func (x scopeIndex) within(a, b int) bool {
	for ; a >= 0; a = x.parent[a] {
		if a == b {
			return true
		}
	}
	return false
}

// siblings are the definitions with the same parent as i, in source order
// (i among them), the ones a breadcrumb at its level can jump to. A method
// whose receiver type is not around it (Go) has its receiver's other
// methods; a top-level definition has the top level's.
func (x scopeIndex) siblings(i int) []int {
	var out []int
	for j := range x.syms {
		if x.parent[j] == x.parent[i] && x.receiver(j) == x.receiver(i) {
			out = append(out, j)
		}
	}
	return out
}

// receiver is the type a method is declared against when that type is not
// the definition around it (Go's `func (s *Store) Get()`): the name its
// symbol's Container gives, "" for any other.
func (x scopeIndex) receiver(i int) string {
	if x.parent[i] >= 0 {
		return ""
	}
	return x.syms[i].Container
}
