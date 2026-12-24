package needles

import (
	"go/ast"
	"go/token"
	"regexp"
	"strconv"
	"strings"
)

var (
	goDebugRE     = regexp.MustCompile(`\bfmt\.(?:Print|Printf|Println)\s*\(|(?:^|[^\w.])print(?:ln)?\s*\(`)
	scriptDebugRE = regexp.MustCompile(`\bconsole\.(?:log|debug|trace)\s*\(`)
	pythonPrintRE = regexp.MustCompile(`(?:^|[^\w.])print\s*\(`)
	rustDebugRE   = regexp.MustCompile(`\bdbg!\s*\(|\b(?:print|println|eprint|eprintln)!\s*\(`)
	javaDebugRE   = regexp.MustCompile(`\bSystem\.(?:out|err)\.print(?:ln|f)?\s*\(|\bprintStackTrace\s*\(\s*\)`)
	debuggerRE    = regexp.MustCompile(`\bdebugger\s*;|\bbreakpoint\s*\(\s*\)|\bpdb\.set_trace\s*\(|\b__debugbreak\s*\(|\bDebugger\.Break\s*\(`)
	goStubRE      = regexp.MustCompile("panic\\s*\\(\\s*[\"`](?:TODO|not implemented|unimplemented|unreachable|FIXME)")
	rustStubRE    = regexp.MustCompile(`\b(?:todo|unimplemented)!\s*\(`)
	pythonStubRE  = regexp.MustCompile(`\braise\s+NotImplementedError\b`)
	scriptStubRE  = regexp.MustCompile(`\bthrow\s+new\s+Error\s*\(\s*['"\x60](?:TODO|not implemented)`)
	javaStubRE    = regexp.MustCompile(`\bthrow\s+new\s+UnsupportedOperationException\s*\(\s*"(?:TODO|not implemented)`)
	todoCommentRE = regexp.MustCompile(`(?i)\bTODO\b|\bnot implemented\b|\bunimplemented\b|\bFIXME\b`)
	homePathRE    = regexp.MustCompile(`/(?:Users|home)/[A-Za-z0-9._-]+/|[A-Za-z]:\\Users\\[^\\\s"']+`)
	credentialREs = []*regexp.Regexp{
		regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36}\b`),
		regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{40,}\b`),
		regexp.MustCompile(`\bsk-(?:proj-)?[A-Za-z0-9_-]{32,}\b`),
		regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
		regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
		regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
		regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`),
		regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`),
		regexp.MustCompile(`\bhf_[A-Za-z0-9]{30,}\b`),
		regexp.MustCompile(`-{5}BEGIN [A-Z ]*PRIVATE KEY-{5}`),
		regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
	}
	docLangs = map[string]bool{"markdown": true, "rst": true, "asciidoc": true, "text": true, "plaintext": true, "tex": true, "org": true}
)

func debugRE(lang string) *regexp.Regexp {
	switch lang {
	case "go":
		return goDebugRE
	case "javascript", "typescript", "tsx":
		return scriptDebugRE
	case "python":
		return pythonPrintRE
	case "rust":
		return rustDebugRE
	case "java", "kotlin":
		return javaDebugRE
	}
	return nil
}

func stubRE(lang string) *regexp.Regexp {
	switch lang {
	case "go":
		return goStubRE
	case "rust":
		return rustStubRE
	case "python":
		return pythonStubRE
	case "javascript", "typescript", "tsx":
		return scriptStubRE
	case "java", "kotlin":
		return javaStubRE
	}
	return nil
}

// leftovers finds what a finished change should not have left in new lines.
func (a *analysis) leftovers() []Finding {
	var found []Finding
	debug, stub := debugRE(a.lang), stubRE(a.lang)
	script := strings.Contains(string(a.new.code), "__name__") && a.lang == "python"
	for _, i := range changedIndexes(a.d.new) {
		line := i + 1
		raw := a.new.lines[i]
		if !a.isTest {
			if debug != nil && !a.isCLI && !script && inCode(&a.new, line, debug) {
				found = append(found, a.finding(Leftover, NewSide, line, line, "Debug output was added.", truncate(strings.TrimSpace(raw), 100)))
			}
			if inCode(&a.new, line, debuggerRE) {
				found = append(found, a.finding(Leftover, NewSide, line, line, "A debugger stop was added.", truncate(strings.TrimSpace(raw), 100)))
			}
			if stub != nil && inCode(&a.new, line, stub) {
				found = append(found, a.finding(Leftover, NewSide, line, line, "An unfinished stub was added.", truncate(strings.TrimSpace(raw), 100)))
			}
			if !docLangs[a.lang] && homePathRE.MatchString(raw) {
				found = append(found, a.finding(Leftover, NewSide, line, line, "A home path is hard-coded.", truncate(strings.TrimSpace(raw), 100)))
			}
		}
		if secret := credentialIn(raw); secret != "" {
			found = append(found, a.finding(Leftover, NewSide, line, line, "A credential-shaped "+secret+" was added; its value is not shown here.", "The line holds a value shaped like a real "+secret+"."))
		}
		if a.commentedCode(line) {
			found = append(found, a.finding(Leftover, NewSide, line, line, "Code was commented out.", "The comment is a line the change deleted, as it was: "+truncate(strings.TrimSpace(raw), 100)))
		}
	}
	if a.lang == "go" && a.new.goast != nil {
		found = append(found, a.goStubs()...)
	}
	return found
}

// inCode reports a match on the raw line that begins in code, not in a
// string or a comment the side's mask blanked.
func inCode(s *side, line int, re *regexp.Regexp) bool {
	raw := s.lineText(line)
	code := s.codeLine(line)
	for _, loc := range re.FindAllStringIndex(raw, -1) {
		if loc[0] < len(code) && strings.TrimSpace(code[loc[0]:min(loc[1], len(code))]) != "" {
			return true
		}
	}
	return false
}

// credentialIn names the kind of credential a line holds, or "".
func credentialIn(line string) string {
	for i, re := range credentialREs {
		for _, m := range re.FindAllString(line, -1) {
			if !trivialSecret(m) {
				return credentialNames[i]
			}
		}
	}
	return ""
}

var credentialNames = []string{
	"GitHub token", "GitHub token", "API key", "AWS access key", "Slack token", "Google API key", "npm token", "GitLab token", "Hugging Face token", "private key", "JSON web token",
}

// trivialSecret says whether a shaped value is plainly a placeholder: one
// character again and again, or digits in a row.
func trivialSecret(s string) bool {
	var body []rune
	for _, r := range s {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			body = append(body, r)
		}
	}
	if len(body) < 8 {
		return false
	}
	distinct := map[rune]bool{}
	for _, r := range body {
		distinct[r] = true
	}
	if len(distinct) <= 3 {
		return true
	}
	runes := 0
	for i := 1; i < len(body); i++ {
		if body[i] == body[i-1] {
			runes++
		}
	}
	if runes*3 >= len(body) {
		return true
	}
	for i := 0; i+8 <= len(body); i++ {
		steps := true
		for j := i + 1; j < i+8; j++ {
			if body[j] != body[j-1]+1 {
				steps = false
				break
			}
		}
		if steps {
			return true
		}
	}
	return false
}

// commentedCode reports whether a changed comment line repeats a deleted line
// of code exactly.
func (a *analysis) commentedCode(line int) bool {
	if !a.new.blank(line) || strings.TrimSpace(a.new.lineText(line)) == "" {
		return false
	}
	body := strings.TrimSpace(commentMarks.ReplaceAllString(strings.TrimSpace(a.new.lineText(line)), ""))
	if body == "" || !codeShaped(body) {
		return false
	}
	for _, i := range changedIndexes(a.d.old) {
		if strings.TrimSpace(a.old.lines[i]) == body && !a.old.blank(i+1) {
			return true
		}
	}
	return false
}

func codeShaped(s string) bool {
	return strings.ContainsAny(s, "(={};") && !strings.HasSuffix(s, ":")
}

// ---------- Go: a function left as a stub ----------

// goStubs flags a changed function whose body does nothing yet and says so
// in a comment, or with a panic.
func (a *analysis) goStubs() []Finding {
	var found []Finding
	g := a.new.goast
	for _, fn := range g.funcs {
		start, end := g.lineRange(fn)
		if fn.Body == nil || !linesChanged(a.d.new, max(start-2, 1), end) {
			continue
		}
		if !stubBody(fn.Body) {
			continue
		}
		for line := max(start-2, 1); line <= start; line++ {
			if text := a.commentText(line); text != "" && todoCommentRE.MatchString(text) {
				found = append(found, a.finding(Leftover, NewSide, start, start, fn.Name.Name+" is a stub.", "Its body returns nothing yet, and the comment above says "+strconv.Quote(truncate(strings.TrimSpace(text), 60))+"."))
				break
			}
		}
	}
	return found
}

// commentText returns the comment of a line, without its marks.
func (a *analysis) commentText(line int) string {
	offset, _ := a.new.lineOffset(line)
	for _, c := range a.new.comments {
		if c[0] >= offset && c[0] < offset+len(a.new.lineText(line)) {
			return commentMarks.ReplaceAllString(string(a.new.src[c[0]:c[1]]), "")
		}
	}
	return ""
}

// stubBody says whether a function body only returns zero values or panics.
func stubBody(body *ast.BlockStmt) bool {
	if len(body.List) == 0 {
		return true
	}
	for _, stmt := range body.List {
		ret, ok := stmt.(*ast.ReturnStmt)
		if !ok {
			return false
		}
		for _, r := range ret.Results {
			if !zeroValue(r) {
				return false
			}
		}
	}
	return true
}

func zeroValue(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name == "nil" || e.Name == "true" || e.Name == "false"
	case *ast.BasicLit:
		return e.Kind == token.INT || e.Kind == token.FLOAT || e.Kind == token.STRING
	case *ast.CompositeLit:
		return len(e.Elts) == 0
	}
	return false
}
