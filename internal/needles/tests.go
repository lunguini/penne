package needles

import (
	"go/ast"
	"go/build/constraint"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// tests compares the two sides of a test file: a test that now skips or can
// never run. A test deleted, or an assertion gone from one, is the reviewer's
// to judge from the diff: on real history nearly every one went with the
// feature it tested or was rewritten, so neither is a finding.
func (a *analysis) tests() []Finding {
	if !a.isTest {
		return nil
	}
	var found []Finding
	if a.lang == "go" {
		found = append(found, a.goTests()...)
	}
	found = append(found, a.neverRuns()...)
	return append(found, a.skipMarkers()...)
}

// neverRE is a condition that is never true, by its own text.
var neverRE = regexp.MustCompile(`^if\s*\(?\s*(?:false|False|0)\s*\)?\s*[:{]`)

// deadTags are build tags named to be set by nobody.
var deadTags = []string{"ignore", "never", "disabled", "disable", "skip", "broken", "exclude", "none"}

// neverRuns flags code of a test put behind a condition that is never true,
// and a Go test file behind a build tag nobody sets.
func (a *analysis) neverRuns() []Finding {
	var found []Finding
	before := map[string]bool{}
	for i := range a.old.lines {
		if !a.old.blank(i + 1) {
			before[strings.TrimSpace(a.old.lines[i])] = true
		}
	}
	for _, i := range changedIndexes(a.d.new) {
		line, text := i+1, strings.TrimSpace(a.new.lines[i])
		if neverRE.MatchString(strings.TrimSpace(a.new.codeLine(line))) && !before[text] {
			next := line + 1
			for next <= len(a.new.lines) && a.new.blank(next) {
				next++
			}
			if next <= len(a.new.lines) && lineKind(a.new.lines[next-1]) != "" && before[strings.TrimSpace(a.new.lines[next-1])] {
				found = append(found, a.finding(TestsWeakened, line, line, "Test code was put behind a condition that is never true.", "It ran before; now it is under "+truncate(text, 60)+"."))
			}
		}
		if a.lang == "go" && a.new.commentLine(line) && deadTag(text) && a.old.goast != nil && !slices.ContainsFunc(a.old.lines, deadTag) && slices.ContainsFunc(a.old.goast.funcs, func(fn *ast.FuncDecl) bool { return isTestName(fn.Name.Name) }) {
			found = append(found, a.finding(TestsWeakened, line, line, "The tests of this file no longer run: a build tag leaves it out.", "New: "+truncate(text, 80)))
		}
	}
	return found
}

// deadTag says whether the line is a build constraint that needs a dead tag.
func deadTag(line string) bool {
	if !constraint.IsGoBuild(line) {
		return false
	}
	expr, err := constraint.Parse(line)
	if err != nil {
		return false
	}
	var needs func(constraint.Expr) bool
	needs = func(e constraint.Expr) bool {
		switch e := e.(type) {
		case *constraint.TagExpr:
			return slices.Contains(deadTags, e.Tag)
		case *constraint.AndExpr:
			return needs(e.X) || needs(e.Y)
		}
		return false
	}
	return needs(expr)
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

// assertion says whether the call checks something: an assert package's, or
// one by the name of a check.
func assertion(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name == "New" {
		return false
	}
	return assertPackages[exprString(sel.X)] || assertionMethods[sel.Sel.Name]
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

func (a *analysis) goTests() []Finding {
	oldG, newG := a.old.goast, a.new.goast
	if oldG == nil || newG == nil || len(a.new.lines) == 0 {
		return nil
	}
	var found []Finding
	// Skips: a test that ran before and now skips as it is.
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
					found = append(found, a.finding(TestsWeakened, line, line, fn.Name.Name+" now skips unconditionally.", "The test had no skip before; now a statement of its body is "+newG.text(call)+"."))
				}
			}
		}
	}
	return found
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
		if !a.markerExisted(line+1, loc) || a.markerHad(line+1) {
			continue
		}
		found = append(found, a.finding(TestsWeakened, line+1, line+1, "A skip or focus marker was added to a test that ran before.", "It was not there before: "+truncate(strings.TrimSpace(a.new.lineText(line+1)), 100)))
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
				return a.old.hasFuncNamed(f.name)
			}
		}
	case "rust":
		return a.nextDefinitionExists(&a.new, line, rustFnRE)
	case "java", "kotlin":
		return a.nextDefinitionExists(&a.new, line, javaMethodRE)
	}
	return false
}

// markerHad reports whether the test the line marks already carried a skip or
// focus marker before: a reason added to one is no new skip.
func (a *analysis) markerHad(line int) bool {
	old := a.oldTestOf(&a.new, line)
	for l := max(old.start-2, 1); l <= old.end && l <= a.old.lineCount(); l++ {
		if re := markerFor(a.lang); re != nil && re.MatchString(a.old.codeLine(l)) {
			return true
		}
	}
	return false
}

// oldTestOf gives the old version of the test or case holding line: by name,
// else by the nearest function.
func (a *analysis) oldTestOf(s *side, line int) funcSpan {
	for _, c := range s.cases {
		if line >= c.start && line <= c.end {
			for _, old := range a.old.cases {
				if old.name == c.name {
					return old
				}
			}
		}
	}
	for _, f := range s.funcs {
		if line >= f.start && line <= f.end {
			for _, old := range a.old.funcs {
				if old.name == f.name {
					return old
				}
			}
		}
	}
	for _, old := range a.old.funcs {
		if line >= old.start-2 && line <= old.end {
			return old
		}
	}
	return funcSpan{}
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
		return a.old.hasFuncNamed(m[1])
	}
	return false
}

// truncate shortens a quote for the evidence, which never shows a credential.
func truncate(s string, n int) string {
	if credentialIn(s) != "" {
		return "(a line with a credential, not shown)"
	}
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}
