package needles

import (
	"go/ast"
	"go/token"
	"regexp"
	"strings"
)

// dropped finds an error the change stopped receiving, returning or raising.
func (a *analysis) dropped() []Finding {
	if a.isTest || a.isExample {
		return nil // the handling is the test's or the demo's
	}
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
			if a.new.explained(0, 0, line) {
				continue
			}
			found = append(found, a.finding(ErrorsDropped, NewSide, line, line, "The error is checked but no longer returned.", "Before, the check of "+truncate(c.call, 60)+" did "+truncate(ret, 60)+"; now its body "+now+"."))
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

// ---------- Other languages: handlers that only pass or log ----------

var (
	pythonExceptRE = regexp.MustCompile(`^\s*except\b[^:]*:\s*$`)
	pythonSoftRE   = regexp.MustCompile(`^(?:pass|\.\.\.|print\s*\(|logging\.\w+\s*\(|log\.\w+\s*\(|logger\.\w+\s*\(|warnings?\.\w+\s*\(|warnings\.warn\s*\()`)
	suppressRE     = regexp.MustCompile(`\bwith\s+contextlib\.suppress\s*\(`)
	emptyCatchRE   = regexp.MustCompile(`\bcatch\s*(?:\(\s*[^()]*\s*\))?\s*\{\s*\}`)
	scriptLogCatch = regexp.MustCompile(`\bcatch\s*(?:\(\s*\w*\s*\))?\s*\{\s*console\.\w+\s*\([^;]*\)\s*;?\s*\}`)
	promiseCatchRE = regexp.MustCompile(`\.\s*catch\s*\(\s*(?:\(\s*\w*\s*\)|\w+)?\s*=>\s*\{\s*(?:console\.\w+\s*\([^;]*\)\s*;?\s*)?\}\s*\)`)
	// catch (IOException ignored), catch (_), .catch(_ => {}), except E as ignored:
	ignoredNameRE = regexp.MustCompile(`(?i)\b(?:ignored?|expected|_)\s*(?:\)|:|=>)`)
	javaLogCatch  = regexp.MustCompile(`\bcatch\s*\([^)]*\)\s*\{\s*\w+\.printStackTrace\s*\(\s*\)\s*;?\s*\}`)
)

// newHandlers flags a catch or except the change added whose body only
// passes or logs, and a contextlib.suppress it added. A handler that says
// why in a comment, or by calling the error ignored, is explained.
func (a *analysis) newHandlers() []Finding {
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
		if ignoredNameRE.MatchString(text) {
			continue // its name says it is meant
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
		if !pythonExceptRE.MatchString(strings.TrimSpace(header)) || ignoredNameRE.MatchString(header) {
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
