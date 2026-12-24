package needles

import (
	"go/ast"
	"go/token"
	"strings"
)

// dropped finds an error the change stopped receiving or returning, of a call
// that is still there. Only Go is read: its errors are values, so both sides
// tell. A handler newly written elsewhere is no finding, however little it does.
func (a *analysis) dropped() []Finding {
	if a.isTest || a.isExample || a.old.goast == nil || a.new.goast == nil {
		return nil // in a test or a demo, the handling is its own
	}
	return a.goDropped()
}

// isErrorName says whether an identifier is named like the error a call
// returns: err, readErr, parseError. An ok is not one.
func isErrorName(name string) bool {
	if name == "err" || strings.HasSuffix(name, "Err") || strings.HasSuffix(name, "Error") {
		return true
	}
	return len(name) > 3 && strings.HasPrefix(name, "err") && name[3] >= 'A' && name[3] <= 'Z'
}

// goAssign is an assignment or a bare call statement around one call.
type goAssign struct {
	call  string // the call, whitespace normalized
	key   string // the function it is in
	names []string
	line  int
	node  ast.Node
}

func (a *analysis) goAssigns(g *goAST, changed []bool) (assigns, bare []goAssign) {
	if g == nil {
		return nil, nil
	}
	for _, fn := range g.funcs {
		if fn.Body == nil {
			continue
		}
		key := funcKey(fn)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch stmt := n.(type) {
			case *ast.AssignStmt:
				call, ok := stmt.Rhs[0].(*ast.CallExpr)
				if len(stmt.Rhs) != 1 || !ok || !g.changed(changed, stmt) {
					return true
				}
				names := make([]string, len(stmt.Lhs))
				for i, lhs := range stmt.Lhs {
					names[i] = exprString(lhs)
				}
				assigns = append(assigns, goAssign{call: g.norm(call), key: key, names: names, line: g.line(stmt), node: stmt})
			case *ast.ExprStmt:
				call, ok := stmt.X.(*ast.CallExpr)
				if !ok || !g.changed(changed, stmt) {
					return true
				}
				bare = append(bare, goAssign{call: g.norm(call), key: key, line: g.line(stmt), node: stmt})
			}
			return true
		})
	}
	return assigns, bare
}

func (a *analysis) goDropped() []Finding {
	oldG, newG := a.old.goast, a.new.goast
	oldAssigns, _ := a.goAssigns(oldG, a.d.old)
	newAssigns, newBare := a.goAssigns(newG, a.d.new)
	var found []Finding
	for _, cur := range newAssigns {
		for i, name := range cur.names {
			if name != "_" {
				continue
			}
			for _, old := range oldAssigns {
				if old.call != cur.call || old.key != cur.key || len(old.names) != len(cur.names) || i >= len(old.names) || !isErrorName(old.names[i]) {
					continue
				}
				same := true
				for j := range old.names {
					if j != i && old.names[j] != cur.names[j] {
						same = false
					}
				}
				if !same {
					continue
				}
				found = append(found, a.finding(ErrorsDropped, cur.line, cur.line, "An error is now ignored.", "Before: "+truncate(oldG.text(old.node), 90)+"; now the result "+old.names[i]+" is discarded: "+truncate(newG.text(cur.node), 90)+"."))
				break
			}
		}
	}
	for _, old := range oldAssigns {
		for _, name := range old.names {
			if !isErrorName(name) {
				continue
			}
			for _, cur := range newBare {
				if cur.call == old.call && cur.key == old.key {
					found = append(found, a.finding(ErrorsDropped, cur.line, cur.line, "An error is no longer received.", "Before: "+truncate(oldG.text(old.node), 90)+"; now the call stands alone: "+truncate(newG.text(cur.node), 90)+"."))
					break
				}
			}
		}
	}
	return append(found, a.goSwallowedReturn(oldG, newG)...)
}

// errCheck is an if statement that checks an error a call gave.
type errCheck struct {
	name, call string // the variable, and the call it came from
	stmt       *ast.IfStmt
}

// errChecks lists the `if err != nil` of a function, those in closures left
// out: a return there is the closure's.
func errChecks(g *goAST, fn *ast.FuncDecl) (out []errCheck) {
	calls := map[string]string{} // the call that last set a name, in source order
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.AssignStmt:
			noteCall(g, calls, s)
		case *ast.IfStmt:
			if init, ok := s.Init.(*ast.AssignStmt); ok {
				noteCall(g, calls, init)
			}
			if bin, ok := s.Cond.(*ast.BinaryExpr); ok && bin.Op == token.NEQ {
				if x, ok := bin.X.(*ast.Ident); ok && isErrorName(x.Name) && calls[x.Name] != "" {
					out = append(out, errCheck{name: x.Name, call: calls[x.Name], stmt: s})
				}
			}
		}
		return true
	})
	return out
}

func noteCall(g *goAST, calls map[string]string, s *ast.AssignStmt) {
	for _, lhs := range s.Lhs {
		if id, ok := lhs.(*ast.Ident); ok {
			calls[id.Name] = ""
			if call, ok := s.Rhs[0].(*ast.CallExpr); ok && len(s.Rhs) == 1 {
				calls[id.Name] = g.norm(call)
			}
		}
	}
}

// handsOn says whether the check may hand the error on: any return of more
// than nil or a literal anywhere in its body, a return of the error after it,
// the error set again to go on with, or an end to the program.
func (c errCheck) handsOn(fn *ast.FuncDecl) bool {
	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if n == nil || found || n.End() <= c.stmt.Body.Pos() {
			return false
		}
		inBody := n.Pos() >= c.stmt.Body.Pos() && n.End() <= c.stmt.Body.End()
		switch s := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			for _, r := range s.Results {
				found = found || mentions(r, c.name) || inBody && !plainValue(r)
			}
			// A bare return gives the named results, the error among them.
			found = found || len(s.Results) == 0 && namedResults(fn)
		case *ast.AssignStmt:
			for _, lhs := range s.Lhs {
				found = found || inBody && exprString(lhs) == c.name
			}
		case *ast.CallExpr:
			name := exprString(s.Fun)
			name = name[strings.LastIndex(name, ".")+1:]
			found = found || inBody && (name == "panic" || name == "Exit" || strings.HasPrefix(name, "Fatal"))
		}
		return !found
	})
	return found
}

func namedResults(fn *ast.FuncDecl) bool {
	return fn.Type.Results != nil && len(fn.Type.Results.List) > 0 && len(fn.Type.Results.List[0].Names) > 0
}

// plainValue: nil, true, false or a literal.
func plainValue(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name == "nil" || e.Name == "true" || e.Name == "false"
	case *ast.BasicLit:
		return true
	}
	return false
}

func mentions(n ast.Node, name string) bool {
	found := false
	ast.Inspect(n, func(c ast.Node) bool {
		if id, ok := c.(*ast.Ident); ok && id.Name == name {
			found = true
		}
		return !found
	})
	return found
}

// goSwallowedReturn flags the check of a call's error whose body returned it
// before, where the same function, returning the same, no longer does.
func (a *analysis) goSwallowedReturn(oldG, newG *goAST) []Finding {
	var found []Finding
	for _, fn := range newG.funcs {
		oldFn := oldG.funcByKey(funcKey(fn))
		if fn.Body == nil || oldFn == nil || oldFn.Body == nil || !newG.changed(a.d.new, fn) && !oldG.changed(a.d.old, oldFn) || oldG.results(oldFn) != newG.results(fn) {
			continue
		}
		before := map[string]string{} // a check of the old side that returns its error: that return
		for _, c := range errChecks(oldG, oldFn) {
			for _, stmt := range c.stmt.Body.List {
				if ret, ok := stmt.(*ast.ReturnStmt); ok && mentions(ret, c.name) {
					before[c.name+"|"+c.call] = oldG.norm(ret)
				}
			}
		}
		for _, c := range errChecks(newG, fn) {
			ret := before[c.name+"|"+c.call]
			if ret == "" || c.handsOn(fn) {
				continue
			}
			line, now := newG.line(c.stmt), "is empty"
			if len(c.stmt.Body.List) > 0 {
				line, now = newG.line(c.stmt.Body.List[0]), "begins with "+truncate(newG.norm(c.stmt.Body.List[0]), 60)
			}
			if a.new.explained(line) {
				continue
			}
			found = append(found, a.finding(ErrorsDropped, line, line, "The error is checked but no longer returned.", "Before, the check of "+truncate(c.call, 60)+" did "+truncate(ret, 60)+"; now its body "+now+"."))
		}
	}
	return found
}

func (g *goAST) results(fn *ast.FuncDecl) string {
	if fn.Type.Results == nil {
		return ""
	}
	return g.norm(fn.Type.Results)
}

// explained says whether a comment with a sentence in it begins on the line.
func (s *side) explained(line int) bool {
	for _, c := range s.comments {
		if s.lineOf(c[0]) == line && sentence(string(s.src[c[0]:c[1]])) {
			return true
		}
		// Or on the lines right above it, with no code between: a reason
		// given before the statement it explains.
		if endLine := s.lineOf(c[1]); endLine < line && line-endLine <= 3 && s.linesBlank(endLine+1, line-1) && sentence(string(s.src[c[0]:c[1]])) {
			return true
		}
	}
	return false
}

// linesBlank says whether the code of lines [from,to] is all blank.
func (s *side) linesBlank(from, to int) bool {
	for line := from; line <= to; line++ {
		if strings.TrimSpace(s.codeLine(line)) != "" {
			return false
		}
	}
	return true
}

// sentence says whether the comment holds a sentence: three words or more.
func sentence(comment string) bool {
	text := strings.TrimSpace(commentMarks.ReplaceAllString(comment, ""))
	text = strings.TrimSuffix(strings.TrimSpace(text), "*/")
	return len(strings.Fields(text)) >= 3
}
