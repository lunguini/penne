package needles

import (
	"context"
	"go/ast"
	"go/token"
	"strings"
)

// halfFinished proves, inside the given Go files, that a change does not
// hold together: a package-level name one file lost and another still uses.
func halfFinished(ctx context.Context, files []*analysis) []Finding {
	if ctx.Err() != nil || len(files) == 0 {
		return nil
	}
	// Declarations each directory has after the change.
	declared := map[string]map[string]bool{}
	for _, a := range files {
		if a.new.goast == nil {
			continue
		}
		dir := dirOf(a.file.Path)
		if declared[dir] == nil {
			declared[dir] = map[string]bool{}
		}
		for _, name := range topLevelNames(a.new.goast.file) {
			declared[dir][name] = true
		}
	}
	var found []Finding
	for _, a := range files {
		if a.old.goast == nil {
			continue
		}
		dir := dirOf(a.file.Path)
		for _, name := range topLevelNames(a.old.goast.file) {
			if a.new.goast != nil && nameIn(topLevelNames(a.new.goast.file), name) || declared[dir][name] {
				continue // still declared in this file, or moved to another given one
			}
			for _, decl := range a.old.goast.file.Decls {
				if !declares(decl, name) || !a.old.goast.changed(a.d.old, decl) {
					continue
				}
				for _, b := range files {
					if b.lang != "go" || dirOf(b.file.Path) != dir || b.isTest != a.isTest {
						continue
					}
					for _, use := range usesOf(&b.new, name) {
						found = append(found, b.finding(HalfFinished, NewSide, use, use, name+" was removed from "+baseOf(a.file.Path)+" but is still used here.", "The declaration is gone from the given files and nothing else in the package "+dir+" declares it."))
					}
				}
			}
		}
	}
	return found
}

func dirOf(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[:i]
	}
	return ""
}

func baseOf(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func topLevelNames(file *ast.File) []string {
	var names []string
	for _, decl := range file.Decls {
		names = append(names, namesOf(decl)...)
	}
	return names
}

func namesOf(decl ast.Decl) []string {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		if d.Recv == nil && d.Name != nil {
			return []string{d.Name.Name}
		}
	case *ast.GenDecl:
		var names []string
		for _, spec := range d.Specs {
			switch s := spec.(type) {
			case *ast.TypeSpec:
				names = append(names, s.Name.Name)
			case *ast.ValueSpec:
				for _, id := range s.Names {
					names = append(names, id.Name)
				}
			}
		}
		return names
	}
	return nil
}

func declares(decl ast.Decl, name string) bool { return nameIn(namesOf(decl), name) }

func nameIn(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

// usesOf lists the lines of the side where name is read as a package-level
// value: not where it is declared, not a field or another package's, and
// not in a function that declares a local of the same name.
func usesOf(s *side, name string) []int {
	if s.goast == nil {
		return nil
	}
	g := s.goast
	var lines []int
	declaresLocally := func(fn *ast.FuncDecl) bool {
		found := false
		if fn.Type != nil {
			ast.Inspect(fn.Type.Params, func(n ast.Node) bool {
				if field, ok := n.(*ast.Field); ok {
					for _, id := range field.Names {
						if id.Name == name {
							found = true
						}
					}
				}
				return !found
			})
		}
		if fn.Body != nil && !found {
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch d := n.(type) {
				case *ast.AssignStmt:
					if d.Tok != token.ASSIGN {
						for _, lhs := range d.Lhs {
							if id, ok := lhs.(*ast.Ident); ok && id.Name == name {
								found = true
							}
						}
					}
				case *ast.DeclStmt:
					if gd, ok := d.Decl.(*ast.GenDecl); ok {
						for _, spec := range gd.Specs {
							if vs, ok := spec.(*ast.ValueSpec); ok {
								for _, id := range vs.Names {
									if id.Name == name {
										found = true
									}
								}
							}
						}
					}
				}
				return !found
			})
		}
		return found
	}
	var visit func(n ast.Node)
	visit = func(n ast.Node) {
		switch d := n.(type) {
		case nil:
			return
		case *ast.FuncDecl:
			if declaresLocally(d) {
				return
			}
			if d.Recv != nil {
				visit(d.Recv)
			}
			if d.Type != nil {
				visit(d.Type)
			}
			visit(d.Body)
			return
		case *ast.FuncType:
			if d.Params != nil {
				visit(d.Params)
			}
			if d.Results != nil {
				visit(d.Results)
			}
			return
		case *ast.Field:
			visit(d.Type)
			return
		case *ast.AssignStmt:
			for _, lhs := range d.Lhs {
				if d.Tok != token.ASSIGN {
					if _, ok := lhs.(*ast.Ident); ok {
						continue // declared here
					}
				}
				visit(lhs)
			}
			for _, rhs := range d.Rhs {
				visit(rhs)
			}
			return
		case *ast.SelectorExpr:
			visit(d.X) // the selector is a field or method of another value
			return
		case *ast.KeyValueExpr:
			if _, ok := d.Key.(*ast.Ident); !ok {
				visit(d.Key)
			}
			visit(d.Value)
			return
		case *ast.LabeledStmt:
			visit(d.Stmt)
			return
		case *ast.Ident:
			if d.Name == name {
				lines = append(lines, g.line(d))
			}
			return
		}
		for _, child := range childNodes(n) {
			visit(child)
		}
	}
	visit(g.file)
	return lines
}
