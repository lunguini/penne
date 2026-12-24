package needles

import (
	"go/ast"
	"go/token"
	"regexp"
	"strings"
)

// dropped finds an error the change stopped receiving, returning or raising.
func (a *analysis) dropped() []Finding {
	var found []Finding
	if a.lang == "go" && a.old.goast != nil && a.new.goast != nil {
		found = append(found, a.goDropped()...)
	}
	return append(found, a.newHandlers()...)
}

// ---------- Go ----------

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
				found = append(found, a.finding(ErrorsDropped, NewSide, cur.line, cur.line, "An error is now ignored.", "Before: "+truncate(oldG.text(old.node), 90)+"; now the result "+old.names[i]+" is discarded: "+truncate(newG.text(cur.node), 90)+"."))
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
					found = append(found, a.finding(ErrorsDropped, NewSide, cur.line, cur.line, "An error is no longer received.", "Before: "+truncate(oldG.text(old.node), 90)+"; now the call stands alone: "+truncate(newG.text(cur.node), 90)+"."))
					break
				}
			}
		}
	}
	return append(found, a.goSwallowedReturn(oldG, newG)...)
}

// errCheck is an if statement that checks an error variable, and whether
// the function still hands that error on from there.
type errCheck struct {
	name     string
	key      string
	line     int
	returned bool   // from there, the error is handed on
	body     string // its first statement, for the evidence
	node     ast.Node
}

func errChecks(g *goAST, changed []bool) (out []errCheck) {
	for _, fn := range g.funcs {
		if fn.Body == nil {
			continue
		}
		var walk func(block *ast.BlockStmt)
		walk = func(block *ast.BlockStmt) {
			for i, stmt := range block.List {
				switch s := stmt.(type) {
				case *ast.IfStmt:
					if check, ok := errorCheck(s, fn, g, changed); ok {
						var next ast.Stmt
						if i+1 < len(block.List) {
							next = block.List[i+1]
						}
						check.returned = returnsError(s.Body, check.name) || returnsErrorStmt(next, check.name)
						out = append(out, check)
					}
					walk(s.Body)
					if s.Else != nil {
						if elseBlock, ok := s.Else.(*ast.BlockStmt); ok {
							walk(elseBlock)
						}
					}
				case *ast.ForStmt:
					if s.Body != nil {
						walk(s.Body)
					}
				case *ast.RangeStmt:
					if s.Body != nil {
						walk(s.Body)
					}
				case *ast.SwitchStmt:
					if s.Body != nil {
						walk(s.Body)
					}
				case *ast.SelectStmt:
					if s.Body != nil {
						walk(s.Body)
					}
				}
			}
		}
		walk(fn.Body)
	}
	return out
}

// errorCheck recognizes `if err != nil {` on a changed line.
func errorCheck(ifStmt *ast.IfStmt, fn *ast.FuncDecl, g *goAST, changed []bool) (errCheck, bool) {
	if !g.changed(changed, ifStmt) {
		return errCheck{}, false
	}
	bin, ok := ifStmt.Cond.(*ast.BinaryExpr)
	if !ok || bin.Op != token.NEQ {
		return errCheck{}, false
	}
	name := ""
	if x, ok := bin.X.(*ast.Ident); ok && isErrorName(x.Name) {
		name = x.Name
	} else if y, ok := bin.Y.(*ast.Ident); ok && isErrorName(y.Name) {
		name = y.Name
	}
	if name == "" {
		return errCheck{}, false
	}
	check := errCheck{name: name, key: funcKey(fn), line: g.line(ifStmt), node: ifStmt}
	if len(ifStmt.Body.List) > 0 {
		check.body = g.text(ifStmt.Body.List[0])
		check.line = g.line(ifStmt.Body.List[0])
	}
	return check, true
}

// returnsError says whether a block hands the error on: returns it or
// something, wraps it, or assigns it to go on with. Only a body that returns
// nil or nothing of it says no.
func returnsError(body *ast.BlockStmt, name string) bool {
	if body == nil {
		return false
	}
	for _, stmt := range body.List {
		switch s := stmt.(type) {
		case *ast.ReturnStmt:
			for _, r := range s.Results {
				if handsOn(r) {
					return true
				}
			}
		case *ast.AssignStmt:
			for _, lhs := range s.Lhs {
				if id, ok := lhs.(*ast.Ident); ok && id.Name == name {
					return true
				}
			}
		}
	}
	return false
}

// returnsErrorStmt says whether a statement that follows the check returns
// the error, as `return err` does after a cleanup.
func returnsErrorStmt(stmt ast.Stmt, name string) bool {
	ret, ok := stmt.(*ast.ReturnStmt)
	if !ok {
		return false
	}
	for _, r := range ret.Results {
		if mentions(r, name) {
			return true
		}
	}
	return false
}

// handsOn: anything but nil, a literal or a bare name of something else.
func handsOn(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name != "nil"
	case *ast.BasicLit:
		return false
	case nil:
		return false
	}
	return true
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

// goSwallowedReturn flags an error check whose body returned the error before
// and now returns nil or nothing.
func (a *analysis) goSwallowedReturn(oldG, newG *goAST) []Finding {
	var found []Finding
	for _, old := range errChecks(oldG, a.d.old) {
		if !old.returned {
			continue
		}
		for _, cur := range errChecks(newG, a.d.new) {
			if cur.key != old.key || cur.name != old.name || cur.returned {
				continue
			}
			found = append(found, a.finding(ErrorsDropped, NewSide, cur.line, cur.line, "The error is checked but no longer returned.", "Before: if "+old.name+" != nil { return "+old.name+" }; now the body does "+truncate(cur.body, 60)+" instead."))
			break
		}
	}
	return found
}

// ---------- Other languages: handlers that only pass or log ----------

var (
	pythonExceptRE = regexp.MustCompile(`^\s*except\b[^:]*:\s*$`)
	pythonSoftRE   = regexp.MustCompile(`^(?:pass|\.\.\.|print\s*\(|logging\.\w+\s*\(|log\.\w+\s*\(|logger\.\w+\s*\(|warnings?\.\w+\s*\(|warnings\.warn\s*\()`)
	suppressRE     = regexp.MustCompile(`\bwith\s+contextlib\.suppress\s*\(`)
	emptyCatchRE   = regexp.MustCompile(`\bcatch\s*(?:\(\s*[^()]*\s*\))?\s*\{\s*\}`)
	scriptLogCatch = regexp.MustCompile(`\bcatch\s*(?:\(\s*\w*\s*\))?\s*\{\s*console\.\w+\s*\([^;]*\)\s*;?\s*\}`)
	promiseCatchRE = regexp.MustCompile(`\.\s*catch\s*\(\s*(?:\(\s*\w*\s*\)|\w+)?\s*=>\s*\{\s*(?:console\.\w+\s*\([^;]*\)\s*;?\s*)?\}\s*\)`)
	javaLogCatch   = regexp.MustCompile(`\bcatch\s*\([^)]*\)\s*\{\s*\w+\.printStackTrace\s*\(\s*\)\s*;?\s*\}`)
)

// newHandlers flags a catch or except the change added whose body only
// passes or logs, and a contextlib.suppress it added. A handler that says
// why in a comment is explained, and in a test, example or playground the
// handling is the test's or the demo's: neither is reported.
func (a *analysis) newHandlers() []Finding {
	if a.isTest || a.isExample {
		return nil
	}
	var res []*regexp.Regexp
	switch a.lang {
	case "python":
		return append(a.pythonHandlers(), a.newMatches(suppressRE, "Exceptions are suppressed here.", "The new contextlib.suppress discards what the block raises.")...)
	case "javascript", "typescript", "tsx":
		res = []*regexp.Regexp{emptyCatchRE, scriptLogCatch, promiseCatchRE}
	case "java", "kotlin", "c_sharp":
		res = []*regexp.Regexp{emptyCatchRE, javaLogCatch}
	default:
		return nil
	}
	var found []Finding
	for _, re := range res {
		found = append(found, a.newMatches(re, "An error is caught and discarded.", "The new handler's body only passes or logs; nothing re-raises or returns the error.")...)
	}
	return found
}

// newMatches flags matches of re on changed new lines whose text the old
// side did not have.
func (a *analysis) newMatches(re *regexp.Regexp, message, evidence string) []Finding {
	before := map[string]int{}
	for _, m := range re.FindAllString(string(a.old.code), -1) {
		before[normSpace(m)]++
	}
	var found []Finding
	for _, m := range re.FindAllStringIndex(string(a.new.code), -1) {
		line := a.new.lineOf(m[0])
		text := normSpace(string(a.new.code[m[0]:m[1]]))
		if before[text] > 0 {
			before[text]--
			continue
		}
		if line < 1 || line > len(a.d.new) || !a.d.new[line-1] {
			continue
		}
		if a.new.explained(m[0], m[1], line) || a.rethrowsAfter(m[1]) {
			continue // the handler says why, or the error is raised after a cleanup
		}
		found = append(found, a.finding(ErrorsDropped, NewSide, line, line, message, evidence))
	}
	return found
}

// rethrowsAfter says whether a throw or raise follows the handler at once: the
// catch only clears the way for the error to go on.
func (a *analysis) rethrowsAfter(offset int) bool {
	line := a.new.lineOf(offset)
	for l := line; l <= min(line+2, a.new.lineCount()); l++ {
		text := strings.TrimSpace(a.new.codeLine(l))
		if strings.HasPrefix(text, "throw ") || strings.HasPrefix(text, "raise ") {
			return true
		}
	}
	return false
}

// explained says whether a comment with a sentence in it lies in [from,to]
// or on its first line.
func (s *side) explained(from, to, line int) bool {
	for _, c := range s.comments {
		if (c[0] >= from && c[1] <= to) || (c[0] >= from && s.lineOf(c[0]) == line) {
			if sentence(string(s.src[c[0]:c[1]])) {
				return true
			}
		}
		// Or on the lines right above it, with no code between: a reason
		// given before the statement whose catch it explains.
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

func (a *analysis) pythonHandlers() []Finding {
	before := map[string]int{}
	for line := 1; line <= a.old.lineCount(); line++ {
		if text := strings.TrimSpace(a.old.codeLine(line)); pythonExceptRE.MatchString(text) {
			before[text]++
		}
	}
	var found []Finding
	for _, i := range changedIndexes(a.d.new) {
		line := i + 1
		header := a.new.codeLine(line)
		if !pythonExceptRE.MatchString(strings.TrimSpace(header)) {
			continue
		}
		if before[strings.TrimSpace(header)] > 0 {
			before[strings.TrimSpace(header)]--
			continue
		}
		body := a.pythonHandlerBody(line, indentOf(header))
		if len(body) == 0 || !allSoft(body, pythonSoftRE) {
			continue
		}
		if a.pythonExplained(line, body) {
			continue
		}
		found = append(found, a.finding(ErrorsDropped, NewSide, line, line, "An exception is caught and discarded.", "The new handler's body only passes or logs; nothing re-raises or returns the error."))
	}
	return found
}

func indentOf(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }

// pythonExplained says whether a comment with a sentence in it stands in
// the handler, from its header to its last statement.
func (a *analysis) pythonExplained(header int, body []string) bool {
	last := header
	for line := header + 1; line <= a.new.lineCount(); line++ {
		if strings.TrimSpace(a.new.codeLine(line)) != "" {
			last = line
		}
		if strings.TrimSpace(a.new.codeLine(line)) == body[len(body)-1] {
			break
		}
	}
	offset, _ := a.new.lineOffset(header)
	end, _ := a.new.lineOffset(last)
	for _, c := range a.new.comments {
		if c[0] >= offset && c[0] < end {
			text := strings.TrimSpace(commentMarks.ReplaceAllString(string(a.new.src[c[0]:c[1]]), ""))
			if len(strings.Fields(text)) >= 3 {
				return true
			}
		}
	}
	return false
}

// pythonHandlerBody lists the statements of a handler by indentation, from
// the masked lines so a string of code is not read as one.
func (a *analysis) pythonHandlerBody(headerLine, indent int) []string {
	var body []string
	for line := headerLine + 1; line <= a.new.lineCount(); line++ {
		text := a.new.codeLine(line)
		if strings.TrimSpace(text) == "" {
			continue
		}
		if indentOf(text) <= indent {
			break
		}
		body = append(body, strings.TrimSpace(text))
	}
	return body
}

func allSoft(body []string, soft *regexp.Regexp) bool {
	for _, text := range body {
		if !soft.MatchString(text) {
			return false
		}
	}
	return true
}
