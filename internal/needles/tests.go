package needles

import (
	"go/ast"
	"go/token"
	"regexp"
	"strconv"
	"strings"
)

// tests compares the two sides of a test file.
func (a *analysis) tests() []Finding {
	if !a.isTest {
		return nil
	}
	var found []Finding
	if a.lang == "go" {
		found = append(found, a.goTests()...)
	} else {
		found = append(found, a.removedFunctions()...)
		found = append(found, a.removedCases()...)
		found = append(found, a.fewerAssertions()...)
	}
	return append(found, a.skipMarkers()...)
}

// ---------- Go ----------

func isTestName(name string) bool {
	for _, prefix := range []string{"Test", "Benchmark", "Fuzz", "Example"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

var skipMethods = map[string]bool{"Skip": true, "SkipNow": true, "Skipf": true}

func skipCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && skipMethods[sel.Sel.Name]
}

// runCall reports a t.Run(name, fn) call and its name.
func runCall(call *ast.CallExpr) (string, *ast.FuncLit, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel == nil || sel.Sel.Name != "Run" || len(call.Args) < 2 {
		return "", nil, false
	}
	lit, ok := call.Args[0].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", nil, false
	}
	name, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", nil, false
	}
	fn, _ := call.Args[1].(*ast.FuncLit)
	return name, fn, true
}

// directSkips lists the skip calls a test body runs as it is, and whether the
// body skips anywhere at all (a skip under an if is the environment's).
func directSkips(fn *ast.FuncDecl) (direct []*ast.CallExpr, anywhere bool) {
	if fn == nil || fn.Body == nil {
		return nil, false
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if ok && skipCall(call) {
			anywhere = true
		}
		return true
	})
	var body func(stmts []ast.Stmt)
	body = func(stmts []ast.Stmt) {
		for _, stmt := range stmts {
			expr, ok := stmt.(*ast.ExprStmt)
			if !ok {
				continue
			}
			call, ok := expr.X.(*ast.CallExpr)
			if !ok {
				continue
			}
			if skipCall(call) {
				direct = append(direct, call)
			}
			if _, sub, ok := runCall(call); ok && sub.Body != nil {
				body(sub.Body.List)
			}
		}
	}
	body(fn.Body.List)
	return direct, anywhere
}

// assertions lists the assertion calls of a test, in order.
type assertion struct {
	call   *ast.CallExpr
	text   string
	method string
	assertionCall
}

type assertionCall struct {
	receiver string
	args     string
	last     string
}

var assertionMethods = map[string]bool{
	"Error": true, "Errorf": true, "Fatal": true, "Fatalf": true, "Fail": true, "FailNow": true,
	"Equal": true, "Equals": true, "EqualError": true, "EqualValues": true, "NotEqual": true, "NotEqualValues": true,
	"NoError": true, "ErrorIs": true, "ErrorAs": true, "Nil": true, "NotNil": true, "True": true, "False": true,
	"Len": true, "Contains": true, "NotContains": true, "Empty": true, "NotEmpty": true, "IsEmpty": true,
	"Greater": true, "GreaterOrEqual": true, "Less": true, "LessOrEqual": true, "InDelta": true, "Exactly": true,
	"Same": true, "NotSame": true, "Panics": true, "NotPanics": true, "PanicsWithValue": true,
	"Zero": true, "NotZero": true, "Regexp": true, "ElementsMatch": true, "DeepEqual": true,
}

var assertPackages = map[string]bool{"require": true, "assert": true, "suite": true, "testify": true, "is": true, "ok": true, "check": true}

// weaker marks an assertion method that accepts everything an Equal of the
// same arguments would have rejected.
var weaker = map[string]bool{"NotNil": true, "NotEmpty": true, "Contains": true, "Len": true, "EqualValues": true, "NotZero": true, "Regexp": true, "Greater": true, "Less": true}

func assertionOf(call *ast.CallExpr) (assertion, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel == nil {
		return assertion{}, false
	}
	if x, ok := sel.X.(*ast.Ident); ok && assertPackages[x.Name] {
		// testify: every method of these asserts, Equal included.
	} else if !assertionMethods[sel.Sel.Name] {
		return assertion{}, false
	}
	args := make([]string, len(call.Args))
	for i, arg := range call.Args {
		args[i] = exprString(arg)
	}
	last := ""
	if len(args) > 0 {
		last = args[len(args)-1]
	}
	return assertion{call: call, method: sel.Sel.Name, text: sel.Sel.Name + "(" + strings.Join(args, ", ") + ")", assertionCall: assertionCall{receiver: exprString(sel.X), args: strings.Join(args, ", "), last: last}}, true
}

func exprString(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.BasicLit:
		return e.Value
	case *ast.SelectorExpr:
		return exprString(e.X) + "." + e.Sel.Name
	case *ast.UnaryExpr:
		return e.Op.String() + exprString(e.X)
	case *ast.BinaryExpr:
		return exprString(e.X) + " " + e.Op.String() + " " + exprString(e.Y)
	case *ast.CallExpr:
		args := make([]string, len(e.Args))
		for i, arg := range e.Args {
			args[i] = exprString(arg)
		}
		return exprString(e.Fun) + "(" + strings.Join(args, ", ") + ")"
	case *ast.IndexExpr:
		return exprString(e.X) + "[" + exprString(e.Index) + "]"
	case *ast.StarExpr:
		return "*" + exprString(e.X)
	case *ast.ParenExpr:
		return "(" + exprString(e.X) + ")"
	case *ast.FuncLit:
		return "func"
	case nil:
		return ""
	}
	return "…"
}

// bodySameWithoutAssertions says whether the test kept every other line
// and gained none: an assertion removed from a test that otherwise stands
// is the quiet case; a test rewritten says so in the diff.
func (a *analysis) bodySameWithoutAssertions(oldG, newG *goAST, fn, newFn *ast.FuncDecl, oldAs, newAs []assertion) bool {
	assertionLines := map[string]bool{}
	for _, as := range oldAs {
		assertionLines[normSpace(a.old.codeLine(oldG.line(as.call)))] = true
	}
	for _, as := range newAs {
		assertionLines[normSpace(a.new.codeLine(newG.line(as.call)))] = true
	}
	rest := a.bodyLines(&a.old, fn.Body)
	for line := range rest {
		if assertionLines[line] {
			delete(rest, line)
		}
	}
	if len(rest) == 0 {
		return false
	}
	newLines := a.bodyLines(&a.new, newFn.Body)
	for line := range newLines {
		if assertionLines[line] {
			delete(newLines, line)
		}
	}
	return sameSet(rest, newLines)
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func (a *analysis) assertionCount(g *goAST) int {
	n := 0
	for _, fn := range g.funcs {
		if fn.Body != nil {
			n += len(a.assertions(fn))
		}
	}
	return n
}

func (a *analysis) assertions(fn *ast.FuncDecl) []assertion {
	var out []assertion
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if as, ok := assertionOf(call); ok {
			out = append(out, as)
		}
		return true
	})
	return out
}

func (a *analysis) goTests() []Finding {
	oldG, newG := a.old.goast, a.new.goast
	var found []Finding
	// A deleted test file is one finding, not one per test.
	if len(a.new.lines) == 0 {
		if oldG == nil {
			return nil
		}
		n := 0
		for _, fn := range oldG.funcs {
			if isTestName(fn.Name.Name) {
				n++
			}
		}
		if n > 0 {
			return []Finding{a.finding(TestsWeakened, OldSide, 1, 1, "A test file was deleted.", strconv.Itoa(n)+" tests went with it; the code they covered is untested now unless they moved.")}
		}
		return nil
	}
	// Skips: a test that ran before and now skips as it is.
	if newG != nil && oldG != nil {
		for _, fn := range newG.funcs {
			if !isTestName(fn.Name.Name) {
				continue
			}
			direct, _ := directSkips(fn)
			for _, call := range direct {
				line := newG.line(call)
				if !a.d.new[line-1] {
					continue
				}
				if oldFn := oldG.funcByKey(funcKey(fn)); oldFn != nil {
					if _, anywhere := directSkips(oldFn); !anywhere {
						found = append(found, a.finding(TestsWeakened, NewSide, line, line, fn.Name.Name+" now skips unconditionally.", "The test had no skip before; now a statement of its body is "+newG.text(call)+"."))
					}
				}
			}
		}
	}
	if oldG == nil {
		return found
	}
	// Assertions moved into a helper, or between tests, are not lost: only a
	// file with fewer assertions than before has any to miss.
	fewer := a.assertionCount(newG) < a.assertionCount(oldG)
	// Deleted tests and subtests.
	var newBodies map[string]bool
	if newG != nil {
		newBodies = map[string]bool{}
		for _, fn := range newG.funcs {
			if fn.Body != nil {
				newBodies[newG.norm(fn.Body)] = true
			}
		}
	}
	for _, fn := range oldG.funcs {
		if fn.Body == nil || !isTestName(fn.Name.Name) || !oldG.changed(a.d.old, fn) {
			continue
		}
		newFn := newG.funcByKey(funcKey(fn))
		if newFn == nil {
			if newBodies[oldG.norm(fn.Body)] || a.rewrittenAs(fn, newG) != "" {
				continue // renamed or rewritten in place: the test still runs
			}
			start, _ := oldG.lineRange(fn)
			found = append(found, a.finding(TestsWeakened, OldSide, start, start, fn.Name.Name+" was deleted.", "No test of that name remains and no new test has its body or most of its lines; the code it covered lost its test."))
			continue
		}
		deleted := a.removedSubtests(oldG, fn, newFn)
		found = append(found, deleted...)
		found = append(found, a.removedAssertions(oldG, newG, fn, newFn, deleted, fewer)...)
	}
	return found
}

// rewrittenAs names a new test that keeps most of an old test's lines: a
// rename with edits, not a deletion.
func (a *analysis) rewrittenAs(fn *ast.FuncDecl, newG *goAST) string {
	if fn.Body == nil {
		return ""
	}
	oldLines := a.bodyLines(&a.old, fn.Body)
	if len(oldLines) == 0 {
		return ""
	}
	best, bestName := 0, ""
	for _, candidate := range newG.funcs {
		if candidate.Body == nil || !isTestName(candidate.Name.Name) {
			continue
		}
		shared := 0
		for line := range a.bodyLines(&a.new, candidate.Body) {
			if oldLines[line] {
				shared++
			}
		}
		if shared > best {
			best, bestName = shared, candidate.Name.Name
		}
	}
	if best >= 5 && best*100 >= len(oldLines)*35 {
		return bestName
	}
	return ""
}

// bodyLines is the set of a body's lines as written, the strings included:
// a changed expectation is a changed line.
func (a *analysis) bodyLines(s *side, body ast.Node) map[string]bool {
	start, end := s.goast.lineRange(body)
	lines := map[string]bool{}
	for line := start; line <= end && line <= s.lineCount(); line++ {
		if text := normSpace(s.lineText(line)); len(text) > 3 {
			lines[text] = true
		}
	}
	return lines
}

func (a *analysis) removedSubtests(oldG *goAST, fn, newFn *ast.FuncDecl) []Finding {
	var found []Finding
	kept := map[string]bool{}
	ast.Inspect(newFn.Body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if name, _, ok := runCall(call); ok {
				kept[name] = true
			}
		}
		return true
	})
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		name, _, ok := runCall(call)
		if !ok || kept[name] {
			return true
		}
		line := oldG.line(call)
		if a.d.old[line-1] {
			end, _ := oldG.lineRange(call)
			found = append(found, a.finding(TestsWeakened, OldSide, line, end, "Subtest "+strconv.Quote(name)+" was deleted.", "The test "+fn.Name.Name+" still runs; this case of it is gone and no case has its name."))
		}
		return true
	})
	return found
}

func (a *analysis) removedAssertions(oldG, newG *goAST, fn, newFn *ast.FuncDecl, deleted []Finding, fileHasFewer bool) []Finding {
	oldAs, newAs := a.assertions(fn), a.assertions(newFn)
	if len(oldAs) == 0 {
		return nil
	}
	if len(deleted) > 0 {
		// An assertion inside a deleted subtest went with it; that is told.
		kept := oldAs[:0:0]
		for _, as := range oldAs {
			line := oldG.line(as.call)
			gone := false
			for _, f := range deleted {
				if f.StartLine <= line && line <= f.EndLine {
					gone = true
				}
			}
			if !gone {
				kept = append(kept, as)
			}
		}
		oldAs = kept
	}
	have := map[string]int{}
	for _, as := range newAs {
		have[as.method+"|"+as.receiver+"|"+as.args]++
	}
	var removed []assertion
	for _, as := range oldAs {
		key := as.method + "|" + as.receiver + "|" + as.args
		if have[key] > 0 {
			have[key]--
			continue
		}
		removed = append(removed, as)
	}
	if len(removed) == 0 {
		return nil
	}
	// A weakening: the same receiver and the value under test now go to a
	// lesser method, or require became assert and the test goes on after a failure.
	for _, as := range removed {
		for _, n := range newAs {
			if n.last != as.last {
				continue
			}
			sameReceiver := n.receiver == as.receiver
			if sameReceiver && (as.method == "Equal" || as.method == "Equals") && weaker[n.method] || sameReceiver && as.method == "Equal" && n.method == "EqualValues" || as.receiver == "require" && n.receiver == "assert" && n.method == as.method {
				line := newG.line(n.call)
				return []Finding{a.finding(TestsWeakened, NewSide, line, line, "An assertion in "+fn.Name.Name+" got weaker: "+as.method+" became "+n.method+".", "Before: "+as.text+"; now: "+n.text)}
			}
		}
	}
	if !fileHasFewer || len(newAs) >= len(oldAs) || !a.bodySameWithoutAssertions(oldG, newG, fn, newFn, oldAs, newAs) {
		return nil // the file asserts as much as before, or the test was rewritten
	}
	first := removed[0]
	line := oldG.line(first.call)
	noun, count := "An assertion", ""
	if len(removed) > 1 {
		noun, count = strconv.Itoa(len(removed))+" assertions", " (the first: "+truncate(first.text, 80)+")"
	}
	return []Finding{a.finding(TestsWeakened, OldSide, line, line, noun+" removed from "+fn.Name.Name+".", "The test still runs with fewer assertions than before: "+truncate(first.text, 80)+" is gone."+count)}
}

// ---------- Every language: skip and focus markers ----------

var (
	scriptMarkerRE = regexp.MustCompile(`(?m)\b(?:it|test|describe)\.(?:only|skip|todo)\s*\(|\b(?:xit|xdescribe|xtest|fit|fdescribe|xcontext)\s*\(`)
	pythonMarkerRE = regexp.MustCompile(`(?m)@\s*(?:pytest\.mark\.(?:skip|skipif|xfail)|unittest\.skip(?:If|Unless)?)\b|\bpytest\.skip\s*\(|\bself\.skipTest\s*\(`)
	rustMarkerRE   = regexp.MustCompile(`#\[\s*ignore\s*\]`)
	javaMarkerRE   = regexp.MustCompile(`@\s*(?:Disabled|Ignore)\b`)
	scriptCaseRE   = regexp.MustCompile(`\b(?:it|test|describe|xit|fit|context)\s*(?:\.\w+)?\s*\(\s*(?:"([^"]*)"|'([^']*)'|\x60([^\x60]*)\x60)`)
	pythonDefRE    = regexp.MustCompile(`^\s*(?:async\s+)?def\s+(\w+)\s*\(`)
	rustFnRE       = regexp.MustCompile(`\bfn\s+(\w+)\s*[<(]`)
	javaMethodRE   = regexp.MustCompile(`^\s*(?:public\s+|private\s+|protected\s+|static\s+|final\s+)*(?:void|\w+(?:<[^>]*>)?)\s+(\w+)\s*\(`)
)

func markerFor(lang string) *regexp.Regexp {
	switch lang {
	case "go":
		return nil // the AST does it
	case "javascript", "typescript", "tsx":
		return scriptMarkerRE
	case "python":
		return pythonMarkerRE
	case "rust":
		return rustMarkerRE
	case "java", "kotlin":
		return javaMarkerRE
	}
	return nil
}

// skipMarkers flags a skip or focus marker added to a test or case that
// existed before without it; a new test born with a skip is not a weakening.
func (a *analysis) skipMarkers() []Finding {
	re := markerFor(a.lang)
	if re == nil {
		return nil
	}
	var found []Finding
	for _, line := range changedIndexes(a.d.new) {
		text := a.new.codeLine(line + 1)
		loc := re.FindStringIndex(text)
		if loc == nil {
			continue
		}
		existed := a.markerExisted(line+1, loc)
		if !existed {
			continue
		}
		found = append(found, a.finding(TestsWeakened, NewSide, line+1, line+1, "A skip or focus marker was added to a test that ran before.", "It was not there before: "+truncate(strings.TrimSpace(a.new.lineText(line+1)), 100)))
	}
	return found
}

// markerExisted reports whether the test under the marker on line ran before
// without the marker: the same line without it was in the old side, or the
// test, case, function or method it marks was there.
func (a *analysis) markerExisted(line int, loc []int) bool {
	text := a.new.lineText(line) // the raw line: a case's name is a string
	if plain, ok := unmark(text[loc[0]:loc[1]]); ok {
		plain = strings.TrimSpace(text[:loc[0]] + plain + text[loc[1]:])
		for _, old := range a.old.lines {
			if strings.TrimSpace(old) == plain {
				return true
			}
		}
	}
	switch a.lang {
	case "javascript", "typescript", "tsx":
		m := scriptCaseRE.FindStringSubmatch(text)
		if m == nil {
			return false
		}
		for _, c := range a.old.cases {
			if c.name == m[2] {
				return true
			}
		}
	case "python":
		if strings.HasPrefix(strings.TrimSpace(text), "@") {
			return a.nextDefinitionExists(&a.new, line, pythonDefRE)
		}
		for _, f := range a.new.funcs {
			if line >= f.start && line <= f.end {
				_, ok := a.old.funcNamed(f.name)
				return ok
			}
		}
	case "rust":
		return a.nextDefinitionExists(&a.new, line, rustFnRE)
	case "java", "kotlin":
		return a.nextDefinitionExists(&a.new, line, javaMethodRE)
	}
	return false
}

// unmark gives what a focus or skip marker writes in place of the plain call.
func unmark(marker string) (string, bool) {
	switch {
	case strings.HasPrefix(marker, "it.only("), strings.HasPrefix(marker, "it.skip("), strings.HasPrefix(marker, "it.todo("):
		return "it(", true
	case strings.HasPrefix(marker, "test.only("), strings.HasPrefix(marker, "test.skip("), strings.HasPrefix(marker, "test.todo("):
		return "test(", true
	case strings.HasPrefix(marker, "describe.only("), strings.HasPrefix(marker, "describe.skip("), strings.HasPrefix(marker, "describe.todo("):
		return "describe(", true
	case marker == "xit(" || marker == "fit(":
		return "it(", true
	case marker == "xdescribe(" || marker == "fdescribe(":
		return "describe(", true
	case marker == "xtest(":
		return "test(", true
	case marker == "xcontext(":
		return "context(", true
	}
	return "", false
}

func (a *analysis) nextDefinitionExists(s *side, line int, re *regexp.Regexp) bool {
	for i := line; i <= min(line+3, s.lineCount()); i++ {
		m := re.FindStringSubmatch(s.codeLine(i))
		if m == nil {
			continue
		}
		_, ok := a.old.funcNamed(m[1])
		return ok
	}
	return false
}

// ---------- Other languages: deleted tests and fewer assertions ----------

func (a *analysis) removedFunctions() []Finding {
	if len(a.old.funcs) == 0 {
		return nil
	}
	if len(a.new.lines) == 0 {
		n := 0
		for _, f := range a.old.funcs {
			if f.test {
				n++
			}
		}
		if n > 0 {
			return []Finding{a.finding(TestsWeakened, OldSide, 1, 1, "A test file was deleted.", strconv.Itoa(n)+" tests went with it; the code they covered is untested now unless they moved.")}
		}
		return nil
	}
	var found []Finding
	newBodies := map[string]bool{}
	for _, f := range a.new.funcs {
		newBodies[a.bodyNorm(&a.new, f)] = true
	}
	for _, f := range a.old.funcs {
		if !f.test || !linesChanged(a.d.old, f.start, f.end) {
			continue
		}
		if _, ok := a.new.funcNamed(f.name); ok {
			continue
		}
		if newBodies[a.bodyNorm(&a.old, f)] {
			continue
		}
		found = append(found, a.finding(TestsWeakened, OldSide, f.start, f.start, f.name+" was deleted.", "No test of that name remains and no new test has its body."))
	}
	return found
}

func (a *analysis) bodyNorm(s *side, f funcSpan) string {
	var b strings.Builder
	for line := f.start; line <= f.end && line <= s.lineCount(); line++ {
		b.WriteString(s.codeLine(line))
	}
	return normSpace(b.String())
}

func (a *analysis) removedCases() []Finding {
	if len(a.old.cases) == 0 {
		return nil
	}
	kept := map[string]bool{}
	for _, c := range a.new.cases {
		kept[c.name] = true
	}
	var found []Finding
	for _, c := range a.old.cases {
		if !c.test || kept[c.name] || !linesChanged(a.d.old, c.start, c.end) {
			continue
		}
		found = append(found, a.finding(TestsWeakened, OldSide, c.start, c.start, "Test case "+strconv.Quote(c.name)+" was deleted.", "No case of that name remains in the file."))
	}
	return found
}

var assertionREs = map[string]*regexp.Regexp{
	"python":     regexp.MustCompile(`^\s*assert\b|\bself\.assert\w*\s*\(|\bpytest\.raises\s*\(|\bwith\s+self\.assertRaises`),
	"javascript": regexp.MustCompile(`\bexpect\s*\(|\bassert\.\w+\s*\(|\bassert\s*\(`),
	"typescript": regexp.MustCompile(`\bexpect\s*\(|\bassert\.\w+\s*\(|\bassert\s*\(`),
	"tsx":        regexp.MustCompile(`\bexpect\s*\(|\bassert\.\w+\s*\(|\bassert\s*\(`),
	"rust":       regexp.MustCompile(`\bassert(?:_eq|_ne)?!\s*\(|\bdebug_assert\w*\s*\(`),
	"java":       regexp.MustCompile(`\bassert\w*\s*\(|^\s*assert\b`),
}

func (a *analysis) fewerAssertions() []Finding {
	re := assertionREs[a.lang]
	if re == nil {
		return nil
	}
	var found []Finding
	for _, oldF := range a.old.funcs {
		if !oldF.test {
			continue
		}
		newF, ok := a.new.funcNamed(oldF.name)
		if !ok || !linesChanged(a.d.old, oldF.start, oldF.end) {
			continue
		}
		oldAs := a.assertionLines(&a.old, oldF, re)
		newAs := a.assertionLines(&a.new, newF, re)
		if len(newAs) >= len(oldAs) {
			continue
		}
		have := map[string]int{}
		for _, item := range newAs {
			have[item.text]++
		}
		for _, item := range oldAs {
			if have[item.text] > 0 {
				have[item.text]--
				continue
			}
			noun := "An assertion"
			if len(oldAs)-len(newAs) > 1 {
				noun = strconv.Itoa(len(oldAs)-len(newAs)) + " assertions"
			}
			found = append(found, a.finding(TestsWeakened, OldSide, item.line, item.line, noun+" removed from "+oldF.name+".", "The test still runs with fewer assertions than before: "+truncate(strings.TrimSpace(a.old.lineText(item.line)), 80)+" is gone."))
			break
		}
	}
	return found
}

type assertionLine struct {
	line int
	text string
}

func (a *analysis) assertionLines(s *side, f funcSpan, re *regexp.Regexp) []assertionLine {
	var out []assertionLine
	for line := f.start; line <= f.end && line <= s.lineCount(); line++ {
		text := s.codeLine(line)
		if re.MatchString(text) {
			out = append(out, assertionLine{line, normSpace(text)})
		}
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}
