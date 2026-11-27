package semdiff

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
)

type renameCandidate struct {
	to      string
	offsets [2][]int
	lines   []int
}

// Only Go has a binding check. Limit the extra parse to small files.
func findRenames(budget *workBudget, lang string, changes []Change, oldSide, newSide parsedSide, moved [2]map[int]bool) []Rename {
	const maxRenameBytes = 64 << 10
	if lang != "go" || len(changes) == 0 || len(oldSide.source) > maxRenameBytes || len(newSide.source) > maxRenameBytes {
		return nil
	}
	candidates := make(map[string]*renameCandidate)
	for _, change := range changes {
		budget.take(1)
		if changeHasError(change, 0, oldSide) || changeHasError(change, 1, newSide) {
			continue
		}
		ar := lineRange(oldSide.starts, oldSide.lineCount, change.A0, change.A1, oldSide.source)
		br := lineRange(newSide.starts, newSide.lineCount, change.B0, change.B1, newSide.source)
		a := unmoved(tokensIn(oldSide.tokens, ar), moved[0])
		b := unmoved(tokensIn(newSide.tokens, br), moved[1])
		edits, _ := editsBetween(budget, a, b)
		for _, edit := range edits {
			if len(edit.deleted) != len(edit.inserted) {
				continue
			}
			for i, old := range edit.deleted {
				budget.take(1)
				new := edit.inserted[i]
				if !old.identifier || !new.identifier || old.path != new.path || old.text == new.text {
					continue
				}
				candidate, ok := candidates[old.text]
				if !ok {
					candidate = &renameCandidate{to: new.text}
					candidates[old.text] = candidate
				}
				if candidate == nil || candidate.to != new.text {
					candidates[old.text] = nil
					continue
				}
				candidate.offsets[0] = append(candidate.offsets[0], old.start)
				candidate.offsets[1] = append(candidate.offsets[1], new.start)
				if n := len(candidate.lines); n == 0 || candidate.lines[n-1] != new.line0 {
					candidate.lines = append(candidate.lines, new.line0)
				}
			}
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	a, okA := goBindings(budget, oldSide.source)
	b, okB := goBindings(budget, newSide.source)
	if !okA || !okB || a.pkg != b.pkg {
		return nil
	}
	var out []Rename
	for from, candidate := range candidates {
		budget.take(1)
		if candidate == nil || len(b.names[from].offsets) > 0 || len(a.names[candidate.to].offsets) > 0 {
			continue
		}
		left, right := a.names[from], b.names[candidate.to]
		if !left.matches(candidate.offsets[0]) || !right.matches(candidate.offsets[1]) {
			continue
		}
		if !sameRenamedDeclaration(budget, a, b, left, right, from, candidate.to) {
			continue
		}
		out = append(out, Rename{From: from, To: candidate.to, Count: len(candidate.offsets[0]), Lines: candidate.lines})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Lines[0] != out[j].Lines[0] {
			return out[i].Lines[0] < out[j].Lines[0]
		}
		return out[i].From < out[j].From
	})
	return out
}

type parameterOwner struct {
	function string
	index    int
}

type goRenameFile struct {
	pkg    string
	source []byte
	file   *token.File
	names  map[string]renameBinding
	params map[*ast.Field]parameterOwner
}

type renameBinding struct {
	object  *ast.Object //nolint:staticcheck // deprecated; resolving names needs go/types (see the cleanup item)
	offsets []int
}

func goBindings(budget *workBudget, source []byte) (goRenameFile, bool) {
	budget.take(len(source))
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", source, parser.AllErrors)
	budget.take(1)
	if err != nil {
		return goRenameFile{}, false
	}
	result := goRenameFile{
		pkg: file.Name.Name, source: source, file: fset.File(file.Pos()),
		names: make(map[string]renameBinding), params: make(map[*ast.Field]parameterOwner),
	}
	ast.Inspect(file, func(node ast.Node) bool {
		budget.take(1)
		switch n := node.(type) {
		case *ast.FuncDecl:
			if n.Recv == nil && n.Type.Params != nil {
				for i, field := range n.Type.Params.List {
					result.params[field] = parameterOwner{n.Name.Name, i}
				}
			}
		case *ast.Ident:
			binding := result.names[n.Name]
			if len(binding.offsets) == 0 {
				binding.object = n.Obj
			} else if binding.object != n.Obj {
				binding.object = nil
			}
			binding.offsets = append(binding.offsets, result.file.Offset(n.Pos()))
			result.names[n.Name] = binding
		}
		return true
	})
	return result, true
}

func (b renameBinding) matches(offsets []int) bool {
	if b.object == nil || len(b.offsets) != len(offsets) {
		return false
	}
	sort.Ints(b.offsets)
	for i, offset := range offsets {
		if b.offsets[i] != offset {
			return false
		}
	}
	return true
}

func sameRenamedDeclaration(budget *workBudget, a, b goRenameFile, old, new renameBinding, from, to string) bool {
	var left, right ast.Node
	switch decl := old.object.Decl.(type) {
	case *ast.FuncDecl:
		match, ok := new.object.Decl.(*ast.FuncDecl)
		if !ok || decl.Recv != nil || match.Recv != nil || ast.IsExported(from) != ast.IsExported(to) {
			return false
		}
		left, right = decl, match
	case *ast.Field:
		match, ok := new.object.Decl.(*ast.Field)
		if !ok || len(decl.Names) != 1 || len(match.Names) != 1 {
			return false
		}
		owner, ok := a.params[decl]
		if !ok || owner != b.params[match] {
			return false
		}
		left, right = decl, match
	default:
		return false
	}
	a0, a1 := a.file.Offset(left.Pos()), a.file.Offset(left.End())
	b0, b1 := b.file.Offset(right.Pos()), b.file.Offset(right.End())
	budget.take(a1 - a0 + b1 - b0)
	for i, start := range old.offsets {
		end := new.offsets[i]
		inA, inB := a0 <= start && start < a1, b0 <= end && end < b1
		if inA != inB {
			return false
		}
		if inA {
			if !bytes.Equal(a.source[a0:start], b.source[b0:end]) {
				return false
			}
			a0, b0 = start+len(from), end+len(to)
		}
	}
	return bytes.Equal(a.source[a0:a1], b.source[b0:b1])
}
