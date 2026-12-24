package needles

import (
	"go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"
)

// commentedLines maps each comment line of the new side that holds a line of
// code the old side ran to that old line: `// work()` for a deleted `work()`,
// or a line that stands as it was inside a new block comment. Only a line of
// several tokens counts: a brace alone tells nothing.
func (a *analysis) commentedLines() map[int]int {
	switch a.lang {
	case "yaml", "toml", "ini", "json", "json5", "markdown", "markdown_inline", "properties":
		return nil // settings and prose: what a line there says is easily a sentence too
	}
	was := map[int]int{}
	var deleted map[string][]int
	for i := range a.d.new {
		line, old := i+1, a.d.same[i]
		if !a.d.new[i] && old == 0 || !a.new.commentLine(line) {
			continue
		}
		text := strings.TrimSpace(a.new.lines[i])
		if old > 0 {
			if !a.old.blank(old) && severalTokens(text) {
				was[line] = old
			}
			continue
		}
		if deleted == nil {
			deleted = map[string][]int{}
			for _, j := range changedIndexes(a.d.old) {
				if code := strings.TrimSpace(a.old.lines[j]); severalTokens(code) && !a.old.blank(j+1) {
					deleted[code] = append(deleted[code], j+1)
				}
			}
		}
		for _, body := range []string{text, uncomment(text)} {
			if lines := deleted[body]; len(lines) > 0 {
				was[line], deleted[body] = lines[0], lines[1:]
				break
			}
		}
	}
	return was
}

// uncomment takes one comment mark off a line, and a closing one.
func uncomment(text string) string {
	for _, mark := range []string{"//", "/*", "<!--", "#", "--", ";", "*"} {
		if rest, ok := strings.CutPrefix(text, mark); ok {
			text = rest
			break
		}
	}
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(text), "*/"), "-->"))
}

// commentLine says whether the line holds a comment and nothing else.
func (s *side) commentLine(line int) bool {
	text := s.lineText(line)
	lead := len(text) - len(strings.TrimLeft(text, " \t"))
	start, _ := s.lineOffset(line)
	return strings.TrimSpace(text) != "" && s.commentHolds(start+lead, start+lead+1) && s.blank(line)
}

// severalTokens says whether the text has at least three tokens with a name
// among them: `x := f(y)` or `work()` yes, `}`, `return` or `nil` no.
func severalTokens(s string) bool {
	names := strings.FieldsFunc(s, func(r rune) bool { return !wordRune(r) })
	marks := 0
	for _, r := range s {
		if strings.ContainsRune("(){}[]=.,:;<>+-*/%!&|^~\"'", r) {
			marks++
		}
	}
	return len(names) >= 1 && len(names)+marks >= 3
}

// wordRune: a letter, a digit or an underscore.
func wordRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_'
}

// commentBlock is a run of comment lines with code the old side ran in it.
type commentBlock struct {
	first, last int
	code        []int // the comment lines that are that code
}

// commentBlocks joins the comment lines around every commented-out line into
// one block, and blocks with only blank lines and comments between them. An
// older comment at its edge is not part of it.
func (a *analysis) commentBlocks() []commentBlock {
	var blocks []commentBlock
	for line := 1; line <= a.new.lineCount(); line++ {
		if !a.new.commentLine(line) {
			continue
		}
		var b commentBlock
		for ; line <= a.new.lineCount() && a.new.commentLine(line); line++ {
			_, code := a.commented[line]
			if code {
				b.code = append(b.code, line)
			}
			if code || a.d.new[line-1] {
				b.last = line
				if b.first == 0 {
					b.first = line
				}
			}
		}
		if len(b.code) == 0 {
			continue
		}
		if n := len(blocks) - 1; n >= 0 && a.new.linesBlank(blocks[n].last+1, b.first-1) {
			blocks[n].last, blocks[n].code = b.last, append(blocks[n].code, b.code...)
			continue
		}
		blocks = append(blocks, b)
	}
	return blocks
}

// commentedOut makes one finding of each block: a weakened test when a whole
// test, subtest, case or assertion went with it, else a leftover.
func (a *analysis) commentedOut() []Finding {
	if len(a.commented) == 0 {
		return nil
	}
	gone := a.goneTests()
	var found []Finding
	for _, b := range a.commentBlocks() {
		first := truncate(strings.TrimSpace(a.new.lines[b.code[0]-1]), 100)
		evidence := "The comment is code that ran before, as it was: " + first
		if len(b.code) > 1 {
			evidence = strconv.Itoa(len(b.code)) + " of the comment lines are code that ran before, as it was; the first: " + first
		}
		old := map[int]bool{}
		for _, line := range b.code {
			old[a.commented[line]] = true
		}
		kind, message := Leftover, "Code was commented out."
		if what := a.testsLost(gone, old); what != "" {
			kind, message = TestsWeakened, what+" commented out."
		}
		found = append(found, a.finding(kind, b.first, b.last, message, evidence))
	}
	return found
}

// testSpan is a test of the old side, or a part of one, that the new side no
// longer has: what to call it, and its lines.
type testSpan struct {
	what       string
	start, end int
}

// testsLost names the tests whose code is mostly among the old lines given,
// or the test that lost an assertion, or "".
func (a *analysis) testsLost(gone []testSpan, old map[int]bool) string {
	var lost []testSpan
	for _, t := range gone {
		if slices.ContainsFunc(lost, func(l testSpan) bool { return l.start <= t.start && t.end <= l.end }) {
			continue // it went with the test around it
		}
		all, commented := 0, 0
		for line := t.start; line <= min(t.end, len(a.old.lines)); line++ {
			if !a.old.blank(line) && severalTokens(a.old.lines[line-1]) {
				all++
				if old[line] {
					commented++
				}
			}
		}
		if commented*2 > all {
			lost = append(lost, t)
		}
	}
	switch {
	case len(lost) == 1:
		return lost[0].what + " was"
	case len(lost) > 1:
		return lost[0].what + " and " + strconv.Itoa(len(lost)-1) + " more were"
	}
	if a.isTest && a.old.goast != nil {
		for _, fn := range a.old.goast.funcs {
			lost := false
			ast.Inspect(fn, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				lost = lost || ok && old[a.old.goast.line(call)] && assertion(call)
				return !lost
			})
			if lost && isTestName(fn.Name.Name) {
				return "An assertion in " + fn.Name.Name + " was"
			}
		}
	}
	return ""
}

// goneTests lists the old side's tests, subtests and table cases that the new
// side has none of the same name of, an outer one before those in it.
func (a *analysis) goneTests() []testSpan {
	kept := map[string]bool{}
	for _, t := range a.new.tests(a.isTest) {
		kept[t.what] = true
	}
	return slices.DeleteFunc(a.old.tests(a.isTest), func(t testSpan) bool { return kept[t.what] })
}

func (s *side) tests(isTest bool) []testSpan {
	var out []testSpan
	if isTest && s.goast != nil {
		for _, fn := range s.goast.funcs {
			if fn.Body != nil && isTestName(fn.Name.Name) {
				start, end := s.goast.lineRange(fn)
				out = append(out, testSpan{fn.Name.Name, start, end})
				out = append(out, s.goast.testParts(fn)...)
			}
		}
	}
	for _, f := range s.funcs {
		// Rust keeps its tests beside the code they test.
		if f.test {
			out = append(out, testSpan{f.name, f.start, f.end})
		}
	}
	if isTest {
		for _, c := range s.cases {
			out = append(out, testSpan{strconv.Quote(truncate(c.name, 60)), c.start, c.end})
		}
	}
	slices.SortStableFunc(out, func(a, b testSpan) int { return a.start - b.start })
	return out
}

// testParts lists the named subtests of a Go test, and the cases of a table
// it ranges over.
func (g *goAST) testParts(fn *ast.FuncDecl) []testSpan {
	var out []testSpan
	add := func(n ast.Node, what, name string) {
		start, end := g.lineRange(n)
		what += " of " + fn.Name.Name
		if name != "" {
			what += ", " + truncate(name, 60) + ","
		}
		out = append(out, testSpan{what, start, end})
	}
	ranged := map[string]bool{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if loop, ok := n.(*ast.RangeStmt); ok {
			ranged[exprString(loop.X)] = true
		}
		return true
	})
	table := func(expr ast.Expr) {
		lit, ok := expr.(*ast.CompositeLit)
		if !ok {
			return
		}
		for _, elt := range lit.Elts {
			switch e := elt.(type) {
			case *ast.KeyValueExpr:
				add(e, "A case", exprString(e.Key))
			case *ast.CompositeLit:
				add(e, "A case", caseName(e))
			}
		}
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if name, _, ok := runCall(n); ok {
				add(n, "A subtest", strconv.Quote(name))
			}
		case *ast.AssignStmt:
			if len(n.Lhs) == 1 && len(n.Rhs) == 1 && ranged[exprString(n.Lhs[0])] {
				table(n.Rhs[0])
			}
		case *ast.ValueSpec:
			if len(n.Names) == 1 && len(n.Values) == 1 && ranged[n.Names[0].Name] {
				table(n.Values[0])
			}
		case *ast.RangeStmt:
			table(n.X)
		}
		return true
	})
	return out
}

// caseName gives the first string of a table's case, which is its name by
// custom, or "".
func caseName(c *ast.CompositeLit) string {
	for _, elt := range c.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			elt = kv.Value
		}
		if lit, ok := elt.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			return lit.Value
		}
	}
	return ""
}
