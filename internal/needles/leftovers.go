package needles

import (
	"regexp"
	"strings"
)

// stopRE finds what stops or dumps for a debugging session and is never meant
// to stay. Printing is not among it: on real history nearly every print a
// change added was the program's own message.
var stopREs = map[string]*regexp.Regexp{
	"go":         regexp.MustCompile(`\bruntime\.Breakpoint\s*\(\s*\)`),
	"javascript": scriptStopRE,
	"typescript": scriptStopRE,
	"tsx":        scriptStopRE,
	"python":     regexp.MustCompile(`(?:^|[;:\s])breakpoint\s*\(\s*\)|\b(?:i?pdb|pudb)\.set_trace\s*\(`),
	"rust":       regexp.MustCompile(`\bdbg!\s*[(\[{]`),
	"ruby":       regexp.MustCompile(`\bbinding\.(?:pry|irb|break)\b|^\s*(?:debugger|byebug)\s*$`),
	"php":        regexp.MustCompile(`(?:^|[;{\s])(?:var_dump|dd|xdebug_break)\s*\(`),
}

var scriptStopRE = regexp.MustCompile(`(?:^|[;{)\s])debugger\s*(?:;|$)`)

var (
	goStubRE      = regexp.MustCompile("panic\\s*\\(\\s*[\"`](?:TODO|not implemented|unimplemented|FIXME)")
	rustStubRE    = regexp.MustCompile(`\b(?:todo|unimplemented)!\s*\(`)
	pythonStubRE  = regexp.MustCompile(`\braise\s+NotImplementedError\s*\(\s*f?['"](?i:TODO|FIXME|not (?:yet )?implemented)`) // bare it is an abstract method, or a value refused
	scriptStubRE  = regexp.MustCompile(`\bthrow\s+new\s+Error\s*\(\s*['"\x60](?:TODO|not implemented)`)
	javaStubRE    = regexp.MustCompile(`\bthrow\s+new\s+UnsupportedOperationException\s*\(\s*"(?:TODO|not implemented)`)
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
	}
	docLangs = map[string]bool{"markdown": true, "rst": true, "asciidoc": true, "text": true, "plaintext": true, "tex": true, "org": true}
)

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
	stop, stub := stopREs[a.lang], stubRE(a.lang)
	stubs := 0 // more than before: a stub reformatted is not new
	if stub != nil {
		stubs = len(stub.FindAll(a.new.src, -1)) - len(stub.FindAll(a.old.src, -1))
	}
	for _, i := range changedIndexes(a.d.new) {
		line := i + 1
		raw := a.new.lines[i]
		if stop != nil && !a.isExample && inCode(&a.new, line, stop) {
			found = append(found, a.finding(Leftover, line, line, "A debugging stop or dump was added.", truncate(strings.TrimSpace(raw), 100)))
		}
		if !a.isTest {
			if stubs > 0 && inCode(&a.new, line, stub) && !a.stubIsAHook(line) {
				found = append(found, a.finding(Leftover, line, line, "An unfinished stub was added.", truncate(strings.TrimSpace(raw), 100)))
			}
			if !docLangs[a.lang] && !a.isExample && homePathRE.MatchString(raw) && a.homePathInCode(line) {
				found = append(found, a.finding(Leftover, line, line, "A home path is hard-coded.", truncate(strings.TrimSpace(raw), 100)))
			}
		}
		if secret := credentialIn(raw); secret != "" {
			found = append(found, a.finding(Leftover, line, line, "A credential-shaped "+secret+" was added; its value is not shown here.", "The line holds a value shaped like a real "+secret+"."))
		}
	}
	return found
}

// stubIsAHook says whether a Python raise NotImplementedError is a base
// class's hook: the one statement of its method, for subclasses to override.
func (a *analysis) stubIsAHook(line int) bool {
	if a.lang != "python" {
		return false
	}
	for _, f := range a.new.funcs {
		if line < f.start || line > f.end {
			continue
		}
		statements := 0
		for l := f.start + 1; l <= f.end && l <= a.new.lineCount(); l++ {
			if strings.TrimSpace(a.new.codeLine(l)) != "" {
				statements++
			}
		}
		return statements <= 1
	}
	return false
}

// homePathInCode says whether a home path on the line is the program's: not
// in a comment, and not in a test, where a path is data.
func (a *analysis) homePathInCode(line int) bool {
	if a.isTest || a.inTest(&a.new, line) {
		return false
	}
	raw := a.new.lineText(line)
	offset, _ := a.new.lineOffset(line)
	for _, loc := range homePathRE.FindAllStringIndex(raw, -1) {
		if !a.new.commentHolds(offset+loc[0], offset+loc[1]) {
			return true
		}
	}
	return false
}

// inTest says whether the line lies in a test function or case of the side.
func (a *analysis) inTest(s *side, line int) bool {
	for _, f := range s.funcs {
		if f.test && line >= f.start && line <= f.end {
			return true
		}
	}
	for _, c := range s.cases {
		if line >= c.start && line <= c.end {
			return true
		}
	}
	return false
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
	"GitHub token", "GitHub token", "API key", "AWS access key", "Slack token", "Google API key", "npm token", "GitLab token", "Hugging Face token", "private key",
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
