package needles

import (
	"go/ast"
	"go/token"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// hidden finds a small edit that changes behaviour a reader would not
// expect from its size. Tests are left out: their behaviour is the test's.
func (a *analysis) hidden() []Finding {
	if a.isTest {
		return nil
	}
	var found []Finding
	if a.lang == "go" && a.old.goast != nil && a.new.goast != nil {
		found = append(found, a.goRemovedDefer()...)
		found = append(found, a.goRemovedLock()...)
		found = append(found, a.goRemovedCleanup()...)
		found = append(found, a.goChangedDurations()...)
		found = append(found, a.goRemovedGuard()...)
		found = append(found, a.goInvertedCondition()...)
	}
	found = append(found, a.flippedLines()...)
	found = append(found, a.removedAwait()...)
	found = append(found, a.removedLockLine()...)
	return found
}

// ---------- Go ----------

var lifecycleMethods = map[string]bool{"Close": true, "Unlock": true, "RUnlock": true, "Cancel": true, "Stop": true, "Release": true, "Rollback": true, "Cleanup": true, "Disconnect": true}

// cleanupCall names a call that releases something: its receiver and itself.
func cleanupCall(call *ast.CallExpr, g *goAST) (text, receiver string, ok bool) {
	switch fun := call.Fun.(type) {
	case *ast.SelectorExpr:
		if lifecycleMethods[fun.Sel.Name] {
			return g.norm(call), g.norm(fun.X), true
		}
	case *ast.Ident:
		if fun.Name == "cancel" || fun.Name == "stop" {
			return g.norm(call), fun.Name, true
		}
	}
	return "", "", false
}

func (a *analysis) goRemovedDefer() []Finding {
	var found []Finding
	oldG, newG := a.old.goast, a.new.goast
	for _, fn := range oldG.funcs {
		if fn.Body == nil {
			continue
		}
		newFn := newG.funcByKey(funcKey(fn))
		if newFn == nil || newFn.Body == nil {
			continue
		}
		for _, stmt := range fn.Body.List {
			deferStmt, ok := stmt.(*ast.DeferStmt)
			if !ok || !oldG.changed(a.d.old, deferStmt) {
				continue
			}
			text, receiver, ok := cleanupCall(deferStmt.Call, oldG)
			if !ok || !receiverUsed(newFn.Body, receiver) {
				continue
			}
			still, direct := false, false
			ast.Inspect(newFn.Body, func(n ast.Node) bool {
				switch s := n.(type) {
				case *ast.DeferStmt:
					if strings.Contains(newG.norm(s), text) {
						still = true
					}
				case *ast.ExprStmt:
					if call, ok := s.X.(*ast.CallExpr); ok && newG.norm(call) == text {
						direct = true
					}
				}
				return true
			})
			if still {
				continue
			}
			line := oldG.line(deferStmt)
			message, evidence := "A deferred cleanup was removed: "+text+".", "The function still uses "+receiver+", and nothing defers "+text+" any more."
			if direct {
				message, evidence = "A cleanup is no longer deferred: "+text+".", "The call is still there, but it runs where it stands instead of when the function returns."
			}
			found = append(found, a.finding(BehaviorHidden, OldSide, line, line, message, evidence))
		}
	}
	return found
}

// receiverUsed reports whether the body still uses the receiver, as a value:
// its name outside a declaration.
func receiverUsed(body *ast.BlockStmt, name string) bool {
	used := false
	var visit func(n ast.Node)
	visit = func(n ast.Node) {
		if used || n == nil {
			return
		}
		switch s := n.(type) {
		case *ast.AssignStmt:
			for _, r := range s.Rhs {
				visit(r)
			}
			return
		case *ast.FuncLit:
			visit(s.Body)
			return
		case *ast.Ident:
			if s.Name == name {
				used = true
			}
			return
		}
		for _, child := range childNodes(n) {
			visit(child)
		}
	}
	visit(body)
	return used
}

func childNodes(n ast.Node) []ast.Node {
	var out []ast.Node
	ast.Inspect(n, func(c ast.Node) bool {
		if c == n {
			return true
		}
		out = append(out, c)
		return false
	})
	return out
}

func (a *analysis) goRemovedLock() []Finding {
	var found []Finding
	oldG, newG := a.old.goast, a.new.goast
	for _, fn := range oldG.funcs {
		if fn.Body == nil {
			continue
		}
		newFn := newG.funcByKey(funcKey(fn))
		if newFn == nil || newFn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Lock" && sel.Sel.Name != "RLock" || !oldG.changed(a.d.old, call) {
				return true
			}
			receiver := oldG.norm(sel.X)
			if lockCallIn(newG, newFn.Body, receiver) || !receiverUsed(newFn.Body, receiver) {
				return true
			}
			line := oldG.line(call)
			evidence := "No lock of " + receiver + " remains in " + funcKey(fn) + "; the code it guarded now runs unlocked."
			if unlockCallIn(newG, newFn.Body, receiver) {
				evidence = "The Unlock of " + receiver + " is still there, but nothing locks it first."
			}
			found = append(found, a.finding(BehaviorHidden, OldSide, line, line, "A lock was removed: "+oldG.text(call)+".", evidence))
			return true
		})
	}
	return found
}

func lockCallIn(g *goAST, body *ast.BlockStmt, receiver string) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Lock" || sel.Sel.Name == "RLock") && g.norm(sel.X) == receiver {
				found = true
			}
		}
		return !found
	})
	return found
}

func unlockCallIn(g *goAST, body *ast.BlockStmt, receiver string) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Unlock" || sel.Sel.Name == "RUnlock") && g.norm(sel.X) == receiver {
				found = true
			}
		}
		return !found
	})
	return found
}

// goRemovedCleanup flags a plain cleanup statement (cancel(), c.Close()) the
// change removed while the receiver stays in use.
func (a *analysis) goRemovedCleanup() []Finding {
	var found []Finding
	oldG, newG := a.old.goast, a.new.goast
	for _, fn := range oldG.funcs {
		if fn.Body == nil {
			continue
		}
		newFn := newG.funcByKey(funcKey(fn))
		if newFn == nil || newFn.Body == nil {
			continue
		}
		for _, stmt := range fn.Body.List {
			expr, ok := stmt.(*ast.ExprStmt)
			if !ok || !oldG.changed(a.d.old, expr) {
				continue
			}
			call, isCall := expr.X.(*ast.CallExpr)
			if !isCall {
				continue
			}
			text, receiver, ok := cleanupCall(call, oldG)
			if !ok || !receiverUsed(newFn.Body, receiver) {
				continue
			}
			if callIn(newG, newFn.Body, text) {
				continue
			}
			found = append(found, a.finding(BehaviorHidden, OldSide, oldG.line(expr), oldG.line(expr), "A cleanup call was removed: "+text+".", "The function still uses "+receiver+", and nothing releases it now."))
		}
	}
	return found
}

func callIn(g *goAST, body *ast.BlockStmt, text string) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && g.norm(call) == text {
			found = true
		}
		return !found
	})
	return found
}

// ---------- durations ----------

var timeUnits = map[string]time.Duration{"Nanosecond": time.Nanosecond, "Microsecond": time.Microsecond, "Millisecond": time.Millisecond, "Second": time.Second, "Minute": time.Minute, "Hour": time.Hour}

var durationCallees = map[string]bool{"WithTimeout": true, "WithDeadline": true, "WithTTL": true, "After": true, "Sleep": true, "NewTimer": true, "NewTicker": true, "AfterFunc": true, "SetDeadline": true, "SetReadDeadline": true, "SetWriteDeadline": true, "Expire": true, "Reset": true, "Deadline": true, "Tick": true}

var timeoutNameRE = regexp.MustCompile(`(?i)timeout|deadline|\bttl\b|interval|delay|duration|period|expir`)

// goDuration reads a value that says it is a duration: a number times a
// time unit, time.Duration of one, or time.ParseDuration("5s"). A bare
// number is nanoseconds on paper and an ordinary integer most of the time,
// so it counts only where a name says it times something (durationValue).
func goDuration(expr ast.Expr) (time.Duration, bool) {
	switch e := expr.(type) {
	case *ast.BinaryExpr:
		if e.Op != token.MUL {
			return 0, false
		}
		n, ok := bareNumber(e.X)
		if !ok {
			if d, ok := goDuration(e.X); ok {
				n = int64(d)
			} else {
				return 0, false
			}
		}
		sel, ok := e.Y.(*ast.SelectorExpr)
		if !ok {
			return 0, false
		}
		unit, ok := timeUnits[sel.Sel.Name]
		return time.Duration(n * int64(unit)), ok
	case *ast.CallExpr:
		sel, ok := e.Fun.(*ast.SelectorExpr)
		if !ok || len(e.Args) != 1 {
			return 0, false
		}
		switch sel.Sel.Name {
		case "Duration":
			return goDuration(e.Args[0])
		case "ParseDuration":
			if lit, ok := e.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if s, err := strconv.Unquote(lit.Value); err == nil {
					if d, err := time.ParseDuration(s); err == nil {
						return d, true
					}
				}
			}
		}
	case *ast.ParenExpr:
		return goDuration(e.X)
	}
	return 0, false
}

// bareNumber reads an integer or float literal.
func bareNumber(expr ast.Expr) (int64, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.INT && lit.Kind != token.FLOAT {
		return 0, false
	}
	f, err := strconv.ParseFloat(lit.Value, 64)
	return int64(f), err == nil
}

// durationValue reads a duration on the right of a name: what says it is one,
// or a bare number when the name itself says it times something.
func durationValue(expr ast.Expr, named bool) (time.Duration, bool) {
	if d, ok := goDuration(expr); ok {
		return d, true
	}
	if !named {
		return 0, false
	}
	n, ok := bareNumber(expr)
	return time.Duration(n), ok
}

type durationUse struct {
	key   string
	value time.Duration
	line  int
	node  ast.Node
}

func (a *analysis) goDurationUses(g *goAST, changed []bool) (uses []durationUse) {
	// Package-level constants: a timeout read by name.
	for _, decl := range g.file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gd.Specs {
			if vs, ok := spec.(*ast.ValueSpec); ok && len(vs.Values) == 1 {
				if !g.changed(changed, vs) {
					continue
				}
				for _, id := range vs.Names {
					if d, ok := durationValue(vs.Values[0], timeoutNameRE.MatchString(id.Name)); ok {
						uses = append(uses, durationUse{key: "name|" + id.Name, value: d, line: g.line(vs), node: vs})
					}
				}
			}
		}
	}
	for _, fn := range g.funcs {
		if fn.Body == nil {
			continue
		}
		key := funcKey(fn)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch s := n.(type) {
			case *ast.CallExpr:
				name := callNameOf(s.Fun)
				if !g.changed(changed, s) {
					return true
				}
				if !durationCallees[name] {
					return true
				}
				for i, arg := range s.Args {
					if d, ok := durationValue(arg, false); ok {
						uses = append(uses, durationUse{key: key + "|" + name + "|" + strconv.Itoa(i), value: d, line: g.line(s), node: s})
					}
				}
			case *ast.AssignStmt:
				if len(s.Rhs) != 1 || !g.changed(changed, s) {
					return true
				}
				for _, lhs := range s.Lhs {
					id, ok := lhs.(*ast.Ident)
					if !ok {
						continue
					}
					if d, ok := durationValue(s.Rhs[0], timeoutNameRE.MatchString(id.Name)); ok {
						uses = append(uses, durationUse{key: "name|" + id.Name, value: d, line: g.line(s), node: s})
					}
				}
			case *ast.ValueSpec:
				if len(s.Values) != 1 || !g.changed(changed, s) {
					return true
				}
				for _, id := range s.Names {
					if d, ok := durationValue(s.Values[0], timeoutNameRE.MatchString(id.Name)); ok {
						uses = append(uses, durationUse{key: "name|" + id.Name, value: d, line: g.line(s), node: s})
					}
				}
			}
			return true
		})
	}
	return uses
}

func callNameOf(expr ast.Expr) string {
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		return sel.Sel.Name
	}
	if id, ok := expr.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

func (a *analysis) goChangedDurations() []Finding {
	var found []Finding
	oldUses := a.goDurationUses(a.old.goast, a.d.old)
	seen := map[string]bool{}
	for _, cur := range a.goDurationUses(a.new.goast, a.d.new) {
		for _, old := range oldUses {
			if old.key != cur.key || old.value == cur.value || old.value == 0 || seen[cur.key] {
				continue
			}
			seen[cur.key] = true
			found = append(found, a.finding(BehaviorHidden, NewSide, cur.line, cur.line, "A timeout changed: "+old.value.String()+" → "+cur.value.String()+".", "Before: "+truncate(a.old.goast.text(old.node), 70)+"; now: "+truncate(a.new.goast.text(cur.node), 70)+"."))
		}
	}
	return found
}

// ---------- guards and conditions ----------

// guardNameRE names a function whose call is a check on who or what may go
// on: authorization, permission, a role, approval, integrity.
var guardNameRE = regexp.MustCompile(`(?i)auth|permission|perm[A-Z_]|approve|verif|enforce|role|csrf|signedIn|loggedIn|owner|trusted|banned`)

func guardCallIn(cond ast.Expr) bool {
	ok := false
	ast.Inspect(cond, func(n ast.Node) bool {
		call, isCall := n.(*ast.CallExpr)
		if !isCall {
			return true
		}
		if guardNameRE.MatchString(callNameOf(call.Fun)) {
			ok = true
			return false
		}
		return true
	})
	return ok
}

func (a *analysis) goRemovedGuard() []Finding {
	var found []Finding
	oldG, newG := a.old.goast, a.new.goast
	for _, fn := range oldG.funcs {
		if fn.Body == nil {
			continue
		}
		newFn := newG.funcByKey(funcKey(fn))
		if newFn == nil || newFn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			ifStmt, ok := n.(*ast.IfStmt)
			if !ok || !oldG.changed(a.d.old, ifStmt.Cond) {
				return true
			}
			if !guardCallIn(ifStmt.Cond) {
				return true
			}
			if anyGuardIn(newFn.Body) {
				return true
			}
			found = append(found, a.finding(BehaviorHidden, OldSide, oldG.line(ifStmt), oldG.line(ifStmt), "A check was removed: "+truncate("if "+oldG.text(ifStmt.Cond), 70)+".", "No condition in "+funcKey(fn)+" calls a check any more (authorization, permission, validation or approval)."))
			return true
		})
	}
	return found
}

func anyGuardIn(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if ifStmt, ok := n.(*ast.IfStmt); ok {
			if guardCallIn(ifStmt.Cond) {
				found = true
			}
		}
		return !found
	})
	return found
}

func (a *analysis) goInvertedCondition() []Finding {
	type cond struct {
		text string
		body string
		line int
	}
	collect := func(g *goAST, changed []bool) map[string][]cond {
		out := map[string][]cond{}
		for _, fn := range g.funcs {
			if fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				ifStmt, ok := n.(*ast.IfStmt)
				if !ok || !g.changed(changed, ifStmt.Cond) {
					return true
				}
				body := ""
				if len(ifStmt.Body.List) > 0 {
					body = g.norm(ifStmt.Body.List[0])
				}
				out[funcKey(fn)] = append(out[funcKey(fn)], cond{g.norm(ifStmt.Cond), body, g.line(ifStmt)})
				return true
			})
		}
		return out
	}
	oldConds := collect(a.old.goast, a.d.old)
	var found []Finding
	for key, conds := range collect(a.new.goast, a.d.new) {
		for _, cur := range conds {
			for _, old := range oldConds[key] {
				if cur.body == "" || cur.body != old.body {
					continue // the whole statement changed: a rewrite, not an inversion
				}
				if cur.text == "!"+old.text || cur.text == "! ("+old.text+")" || old.text == "!"+cur.text || old.text == "! ("+cur.text+")" {
					found = append(found, a.finding(BehaviorHidden, NewSide, cur.line, cur.line, "A condition was inverted.", "Before: "+truncate(old.text, 70)+"; now: "+truncate(cur.text, 70)+" over the same "+truncate(cur.body, 40)+"."))
				}
			}
		}
	}
	return found
}

// ---------- every language: the same line with one operator flipped ----------

// flips: an operator as the new line has it, as the old one had it, and
// what happened, from the old to the new.
var flips = []struct{ now, before, what string }{
	{"<=", "<", "< became <="}, {">=", ">", "> became >="}, {"<", "<=", "<= became <"}, {">", ">=", ">= became >"},
	{"==", "!=", "!= became =="}, {"!=", "==", "== became !="},
	{"&&", "||", "|| became &&"}, {"||", "&&", "&& became ||"},
}

var awaitRE = regexp.MustCompile(`\bawait\s+`)
var lockLineRE = regexp.MustCompile(`\b([\w.]+)\.(Lock|RLock|lock|acquire|read_lock|write_lock)\s*\(`)
var cleanupLineRE = regexp.MustCompile(`\b([\w.]+)\.(close|cancel|dispose|abort|unsubscribe|release|shutdown|stop)\s*\(\s*\)`)

func (a *analysis) flippedLines() []Finding {
	oldLines := map[string]string{}
	for _, i := range changedIndexes(a.d.old) {
		if text := normSpace(a.old.codeLine(i + 1)); text != "" {
			oldLines[text] = a.old.lineText(i + 1)
		}
	}
	var found []Finding
	// A flip under the same next line is an inversion; with the next line
	// changed too, the statement was rewritten and says so in the diff.
	sameNext := func(i int) bool {
		if i+1 >= len(a.d.new) || a.d.new[i+1] || i+1 >= len(a.d.old) || a.d.old[i+1] {
			return false
		}
		return normSpace(a.new.codeLine(i+2)) == normSpace(a.old.codeLine(i+2))
	}
	for _, i := range changedIndexes(a.d.new) {
		text := normSpace(a.new.codeLine(i + 1))
		if text == "" || !sameNext(i) {
			continue
		}
		for _, f := range flips {
			if variant := strings.ReplaceAll(text, f.now, f.before); variant != text {
				if before, ok := oldLines[variant]; ok {
					found = append(found, a.finding(BehaviorHidden, NewSide, i+1, i+1, "A comparison or logic changed: "+f.what+".", "Before: "+truncate(strings.TrimSpace(before), 80)+"; now: "+truncate(strings.TrimSpace(a.new.lineText(i+1)), 80)+"."))
					break
				}
			}
		}
		if len(found) > 0 && found[len(found)-1].StartLine == i+1 {
			continue
		}
		for _, variant := range unDenied(text) {
			if before, ok := oldLines[variant]; ok {
				found = append(found, a.finding(BehaviorHidden, NewSide, i+1, i+1, "A condition was inverted.", "Before: "+truncate(strings.TrimSpace(before), 80)+"; now: "+truncate(strings.TrimSpace(a.new.lineText(i+1)), 80)+"."))
				break
			}
		}
	}
	return found
}

// unDenied lists the line with each negation removed from a condition.
func unDenied(text string) []string {
	var out []string
	for i := 0; i < len(text); i++ {
		if text[i] != '!' || i+1 >= len(text) {
			continue
		}
		if !negatable(text[i+1]) {
			continue
		}
		if i > 0 && strings.ContainsRune("=<>!~", rune(text[i-1])) {
			continue
		}
		out = append(out, text[:i]+text[i+1:])
	}
	return out
}

// negatable: what a `!` may stand before in a condition.
func negatable(c byte) bool {
	return c == '(' || c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func (a *analysis) removedAwait() []Finding {
	if a.lang != "javascript" && a.lang != "typescript" && a.lang != "tsx" && a.lang != "python" {
		return nil
	}
	oldLines := map[string]string{}
	for _, i := range changedIndexes(a.d.old) {
		if text := normSpace(a.old.codeLine(i + 1)); awaitRE.MatchString(text) {
			oldLines[normSpace(awaitRE.ReplaceAllString(text, ""))] = a.old.lineText(i + 1)
		}
	}
	var found []Finding
	for _, i := range changedIndexes(a.d.new) {
		text := normSpace(a.new.codeLine(i + 1))
		if before, ok := oldLines[text]; ok {
			found = append(found, a.finding(BehaviorHidden, NewSide, i+1, i+1, "An await was removed.", "Before: "+truncate(strings.TrimSpace(before), 80)+"; now: "+truncate(strings.TrimSpace(a.new.lineText(i+1)), 80)+" starts without waiting."))
		}
	}
	return found
}

// removedLockLine flags a lock or cleanup call on a removed line that the
// new side no longer has at all.
func (a *analysis) removedLockLine() []Finding {
	if a.lang == "go" {
		return nil
	}
	var found []Finding
	newCode := string(a.new.code)
	for _, i := range changedIndexes(a.d.old) {
		code := a.old.codeLine(i + 1)
		if m := lockLineRE.FindStringSubmatch(code); m != nil {
			if !lockLineMatches(newCode, m[1]) && !lockLineMatches(newCode, "") {
				found = append(found, a.finding(BehaviorHidden, OldSide, i+1, i+1, "A lock was removed.", "The new side has no lock of "+m[1]+" any more: "+truncate(strings.TrimSpace(a.old.lineText(i+1)), 80)))
			}
			continue
		}
		if m := cleanupLineRE.FindStringSubmatch(code); m != nil && !cleanupLineMatches(newCode, m[2]) {
			found = append(found, a.finding(BehaviorHidden, OldSide, i+1, i+1, "A cleanup call was removed.", "The new side no longer has a "+m[2]+" call: "+truncate(strings.TrimSpace(a.old.lineText(i+1)), 80)))
		}
	}
	return found
}

// lockLineMatches: a lock of the receiver, or of anything when the receiver
// is "" (the value was renamed on the way).
func lockLineMatches(code, receiver string) bool {
	for _, m := range lockLineRE.FindAllStringSubmatch(code, -1) {
		if m[1] == receiver || receiver == "" {
			return true
		}
	}
	return false
}

// cleanupLineMatches: a call of that method on anything.
func cleanupLineMatches(code, method string) bool {
	for _, m := range cleanupLineRE.FindAllStringSubmatch(code, -1) {
		if m[2] == method {
			return true
		}
	}
	return false
}
