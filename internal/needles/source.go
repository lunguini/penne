package needles

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"sort"
	"strings"
	"time"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/lunguini/penne/internal/treeparse"
)

// side is one version of a file: its bytes, and a copy of them with every
// comment and string literal blanked, so that a pattern met in code is code
// and not text inside a string or a comment.
type side struct {
	lines    []string
	src      []byte
	code     []byte
	starts   []int      // where each line begins; starts[i] is line i+1's offset, and starts[len(lines)] the end
	comments [][2]int   // comment ranges, in order
	goast    *goAST     // Go only; nil when the side does not parse or is empty
	funcs    []funcSpan // other supported languages: the functions the grammar found
	cases    []funcSpan // JavaScript test files: it(...), test(...) and describe(...) calls, by name
}

// funcSpan names a function or a test case and where it is. Its body, where
// known, is what two versions of it are compared by: not its name.
type funcSpan struct {
	name               string
	start, end         int // one-based lines, inclusive
	bodyStart, bodyEnd int // its block or callback; 0 when it has none worth comparing
	test               bool
}

func (s *side) lineCount() int { return len(s.lines) }

func (s *side) lineOffset(line int) (int, int) {
	if line < 1 || line > len(s.starts)-1 {
		return 0, 0
	}
	return s.starts[line-1], s.starts[line]
}

func (s *side) lineText(line int) string {
	start, end := s.lineOffset(line)
	return string(s.src[start:end])
}

func (s *side) codeLine(line int) string {
	start, end := s.lineOffset(line)
	return string(s.code[start:end])
}

// codeLines is the masked source as lines.
func (s *side) codeLines() []string {
	out := make([]string, max(len(s.starts)-1, 0))
	for i := range out {
		out[i] = s.codeLine(i + 1)
	}
	return out
}

// blank reports whether the line's code is empty or a comment: nothing but
// text that does not run.
func (s *side) blank(line int) bool {
	return strings.TrimSpace(s.codeLine(line)) == ""
}

// commentHolds reports whether [from,to) of the source lies in a comment.
func (s *side) commentHolds(from, to int) bool {
	i := sort.Search(len(s.comments), func(i int) bool { return s.comments[i][1] > from })
	return i < len(s.comments) && s.comments[i][0] <= from && to <= s.comments[i][1]
}

// commentAt returns the comment text containing offset, or "".
func (s *side) commentAt(offset int) string {
	i := sort.Search(len(s.comments), func(i int) bool { return s.comments[i][1] > offset })
	if i < len(s.comments) && s.comments[i][0] <= offset {
		return string(s.src[s.comments[i][0]:s.comments[i][1]])
	}
	return ""
}

func (s *side) lineOf(offset int) int {
	return sort.Search(len(s.starts), func(i int) bool { return s.starts[i] > offset })
}

func (s *side) hasFuncNamed(name string) bool {
	for _, f := range s.funcs {
		if f.name == name {
			return true
		}
	}
	return false
}

func joinLines(lines []string) []byte {
	if len(lines) == 0 {
		return nil
	}
	return []byte(strings.Join(lines, "\n"))
}

// lineStarts lists where each line begins and, last, where the source ends,
// so that a line's [start,end) covers its last line too.
func lineStarts(src []byte) []int {
	starts := make([]int, 0, 64)
	starts = append(starts, 0)
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	if len(src) > 0 {
		starts = append(starts, len(src))
	}
	return starts
}

func maskBytes(src []byte, start, end int) {
	for i := max(start, 0); i < min(end, len(src)); i++ {
		if src[i] != '\n' {
			src[i] = ' '
		}
	}
}

// goSide masks a Go side with the Go scanner, which goes on past errors.
func goSide(src []byte) side {
	s := side{src: src, code: bytes.Clone(src), starts: lineStarts(src)}
	if len(src) == 0 {
		return s
	}
	fset := token.NewFileSet()
	file := fset.AddFile("", -1, len(src))
	var sc scanner.Scanner
	sc.Init(file, src, nil, scanner.ScanComments)
	for {
		pos, tok, lit := sc.Scan()
		if tok == token.EOF {
			break
		}
		if tok != token.COMMENT && tok != token.STRING && tok != token.CHAR {
			continue
		}
		start := file.Offset(pos)
		end := start + len(lit)
		for end < len(src) && src[end] == '\r' {
			end++ // raw strings lose their carriage returns in the literal
		}
		if end > len(src) || !bytes.HasPrefix(src[start:], []byte(lit)) {
			continue
		}
		if tok == token.COMMENT {
			s.comments = append(s.comments, [2]int{start, end})
		}
		maskBytes(s.code, start, end)
	}
	return s
}

func parseGo(path string, src []byte) *goAST {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	g := &goAST{fset: fset, file: file, src: src, lines: strings.Split(strings.TrimSuffix(string(src), "\n"), "\n")}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			g.funcs = append(g.funcs, fn)
		}
	}
	return g
}

// goAST is a parsed Go side with the line and text helpers the detectors use.
type goAST struct {
	fset  *token.FileSet
	file  *ast.File
	src   []byte
	lines []string
	funcs []*ast.FuncDecl
}

func (g *goAST) line(n ast.Node) int {
	if g == nil || n == nil || n.Pos() == token.NoPos {
		return 0
	}
	return g.fset.Position(n.Pos()).Line
}

func (g *goAST) lineRange(n ast.Node) (int, int) {
	if g == nil || n == nil || n.Pos() == token.NoPos {
		return 0, 0
	}
	return g.fset.Position(n.Pos()).Line, g.fset.Position(n.End()).Line
}

func (g *goAST) offset(n ast.Node) (int, int) {
	return g.fset.Position(n.Pos()).Offset, g.fset.Position(n.End()).Offset
}

// text is the node as written; norm the same with its whitespace collapsed,
// for comparing a node with its other version.
func (g *goAST) text(n ast.Node) string {
	if g == nil || n == nil || n.Pos() == token.NoPos {
		return ""
	}
	start, end := g.offset(n)
	if start < 0 || end < start || end > len(g.src) {
		return ""
	}
	return string(g.src[start:end])
}

func (g *goAST) norm(n ast.Node) string { return normSpace(g.text(n)) }

func normSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// funcKey names a function across both sides: a method by its receiver type.
func funcKey(fn *ast.FuncDecl) string {
	if fn == nil || fn.Name == nil {
		return ""
	}
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		return normSpace(exprTypeName(fn.Recv.List[0].Type)) + "." + fn.Name.Name
	}
	return fn.Name.Name
}

func exprTypeName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.StarExpr:
		return exprTypeName(e.X)
	case *ast.Ident:
		return e.Name
	case *ast.IndexExpr, *ast.IndexListExpr:
		return "generic"
	case *ast.SelectorExpr:
		return e.Sel.Name
	}
	return ""
}

func (g *goAST) funcByKey(key string) *ast.FuncDecl {
	for _, fn := range g.funcs {
		if funcKey(fn) == key {
			return fn
		}
	}
	return nil
}

func (g *goAST) changed(changed []bool, n ast.Node) bool {
	start, end := g.lineRange(n)
	return linesChanged(changed, g.lines, start, end)
}

// treeSide masks a side with its grammar's tree and lists its functions.
// It is false when the tree has an error: nothing can be trusted then.
func treeSide(ctx context.Context, entry *grammars.LangEntry, src []byte, timeout time.Duration, s *side) bool {
	s.src = src
	s.code = bytes.Clone(src)
	s.starts = lineStarts(src)
	if len(src) == 0 {
		return true
	}
	tree, err := treeparse.Parse(entry, src, treeparse.Limits{Strict: true, Timeout: timeout, Memory: 96 << 20, Nodes: 400_000, Ctx: ctx})
	if err != nil || tree == nil {
		return false
	}
	defer tree.Release()
	root := tree.RootNode()
	if root == nil || root.HasError() || tree.ParseStoppedEarly() {
		return false
	}
	lang := entry.Language()
	type frame struct {
		node, parent *gotreesitter.Node
	}
	stack := []frame{{root, nil}}
	for len(stack) > 0 {
		if ctx.Err() != nil {
			return false
		}
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := f.node
		typ := n.Type(lang)
		start, end := int(n.StartByte()), int(n.EndByte())
		if start < 0 || end < start || end > len(s.code) {
			continue
		}
		switch {
		case strings.Contains(typ, "comment"):
			s.comments = append(s.comments, [2]int{start, end})
			maskBytes(s.code, start, end)
		case strings.Contains(typ, "string") || typ == "character_literal" || typ == "regex":
			maskBytes(s.code, start, end)
		default:
			s.collect(lang, entry.Name, typ, n, start, end)
		}
		for i := n.ChildCount() - 1; i >= 0; i-- {
			if child := n.Child(i); child != nil {
				stack = append(stack, frame{child, n})
			}
		}
	}
	sort.Slice(s.comments, func(i, j int) bool { return s.comments[i][0] < s.comments[j][0] })
	return true
}

// collect notes a function or a JavaScript test case the detectors compare
// between the sides.
func (s *side) collect(lang *gotreesitter.Language, grammar, typ string, n *gotreesitter.Node, start, end int) {
	line := func(offset int) int { return s.lineOf(offset) }
	named := func() string {
		if name := n.ChildByFieldName("name", lang); name != nil {
			return strings.TrimSpace(string(s.src[name.StartByte():name.EndByte()]))
		}
		return ""
	}
	isTest := false
	switch {
	case grammar == "go":
		return
	case grammar == "python" && typ == "function_definition":
		name := named()
		isTest = strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test")
		bs, be := s.bodyOf(n, lang, "block")
		s.funcs = append(s.funcs, funcSpan{name: name, start: line(start), end: line(end), bodyStart: bs, bodyEnd: be, test: isTest})
	case isScript(grammar) && (typ == "function_declaration" || typ == "method_definition" || typ == "function_expression"):
		bs, be := s.bodyOf(n, lang, "statement_block")
		s.funcs = append(s.funcs, funcSpan{name: named(), start: line(start), end: line(end), bodyStart: bs, bodyEnd: be})
	case isScript(grammar) && typ == "variable_declarator":
		if value := n.ChildByFieldName("value", lang); value != nil {
			switch value.Type(lang) {
			case "function", "arrow_function", "call_expression":
				s.funcs = append(s.funcs, funcSpan{name: named(), start: line(start), end: line(end), bodyStart: line(int(value.StartByte())), bodyEnd: line(int(value.EndByte()))})
			}
		}
	case grammar == "rust" && typ == "function_item":
		name := named()
		// The attributes stand before the function as siblings: #[test]
		// above it makes it a test, and part of its range.
		from := start
		for prev, steps := n.PrevSibling(), 0; prev != nil && prev.Type(lang) == "attribute_item" && steps < 3; prev, steps = prev.PrevSibling(), steps+1 {
			text := string(s.src[prev.StartByte():prev.EndByte()])
			if strings.HasPrefix(text, "#[test]") || strings.HasPrefix(text, "#[tokio::test") {
				isTest = true
			}
			from = int(prev.StartByte())
		}
		bs, be := s.bodyOf(n, lang, "block")
		s.funcs = append(s.funcs, funcSpan{name: name, start: line(from), end: line(end), bodyStart: bs, bodyEnd: be, test: isTest})
	case grammar == "java" && typ == "method_declaration":
		name := named()
		for i := 0; i < n.ChildCount(); i++ {
			if child := n.Child(i); child != nil && child.Type(lang) == "modifiers" {
				if strings.Contains(string(s.src[child.StartByte():child.EndByte()]), "@Test") {
					isTest = true
				}
			}
		}
		bs, be := s.bodyOf(n, lang, "block")
		s.funcs = append(s.funcs, funcSpan{name: name, start: line(start), end: line(end), bodyStart: bs, bodyEnd: be, test: isTest})
	case isScript(grammar) && typ == "call_expression":
		fn := n.ChildByFieldName("function", lang)
		if fn == nil {
			return
		}
		callee := strings.TrimSpace(string(s.src[fn.StartByte():fn.EndByte()]))
		base := callee
		if dot := strings.IndexByte(base, '.'); dot > 0 {
			base = base[:dot]
		}
		// it(...) and test(...), also through it.each([...])(...),
		// test.runIf(cond)(...) and test.for(x)(...).
		if base != "it" && base != "test" && base != "describe" && base != "xit" && base != "fit" && base != "xdescribe" && base != "fdescribe" && base != "xcontext" && base != "context" {
			return
		}
		args := n.ChildByFieldName("arguments", lang)
		if args == nil {
			return
		}
		var name *gotreesitter.Node
		var callback *gotreesitter.Node
		for i := 0; i < args.ChildCount(); i++ {
			child := args.Child(i)
			if child == nil || !child.IsNamed() {
				continue
			}
			if name == nil && strings.HasSuffix(child.Type(lang), "string") {
				name = child
			}
			if t := child.Type(lang); t == "arrow_function" || t == "function" || t == "call_expression" {
				callback = child
			}
		}
		if name == nil {
			return
		}
		raw := strings.TrimSpace(string(s.src[name.StartByte():name.EndByte()]))
		caseName := strings.Trim(raw, "\"'\x60")
		bs, be := 0, 0
		if callback != nil {
			bs, be = s.bodyOf(callback, lang, "statement_block")
			if bs == 0 {
				bs, be = line(int(callback.StartByte())), line(int(callback.EndByte()))
			}
		}
		s.cases = append(s.cases, funcSpan{name: caseName, start: line(start), end: line(end), bodyStart: bs, bodyEnd: be, test: base == "it" || base == "test" || base == "xit" || base == "fit"})
	}
}

// bodyOf gives the lines of a function's block, from the line after its
// signature when the brace shares it: the name is no part of the body.
func (s *side) bodyOf(n *gotreesitter.Node, lang *gotreesitter.Language, types ...string) (int, int) {
	bs, be := s.childLines(n, lang, types...)
	if bs > 0 && bs == s.lineOf(int(n.StartByte())) {
		bs++
	}
	if name := n.ChildByFieldName("name", lang); name != nil && bs > 0 && bs == s.lineOf(int(name.StartByte())) {
		bs++
	}
	if be < bs {
		return 0, 0
	}
	return bs, be
}

// childLines gives the one-based lines of the node's first child of one of
// the types, or 0, 0.
func (s *side) childLines(n *gotreesitter.Node, lang *gotreesitter.Language, types ...string) (int, int) {
	for i := 0; i < n.ChildCount(); i++ {
		child := n.Child(i)
		if child == nil {
			continue
		}
		for _, t := range types {
			if child.Type(lang) == t {
				return s.lineOf(int(child.StartByte())), s.lineOf(int(child.EndByte()))
			}
		}
	}
	return 0, 0
}

func isScript(grammar string) bool {
	return grammar == "javascript" || grammar == "typescript" || grammar == "tsx"
}
