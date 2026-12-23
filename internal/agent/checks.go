package agent

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Outcome is how a check ended, as far as its report says.
type Outcome string

const (
	OutcomeUnknown Outcome = "" // it was run; the report does not say how it went
	OutcomePassed  Outcome = "passed"
	OutcomeFailed  Outcome = "failed"
)

// Check is the latest run of a command that tests, lints, type checks or
// builds.
type Check struct {
	Command string    `json:"command"`       // as written, secrets masked, without the rest of its command line
	Dir     string    `json:"dir,omitempty"` // where it ran
	Outcome Outcome   `json:"outcome,omitempty"`
	Began   time.Time `json:"began"`
	At      time.Time `json:"at"` // when it was reported
	// Outdated: a file changed after it began, by a tool or as
	// FilesChanged was told.
	Outdated bool `json:"outdated,omitempty"`
}

// maxChecks is how many checks a session keeps, maxCheckText the longest
// command, in characters.
const (
	maxChecks    = 20
	maxCheckText = 300
	maxStarted   = 50 // checks started and not reported on
)

// shellTools run their tool_input.command in a shell: Claude Code's and
// Codex's, and Gemini CLI's.
var shellTools = map[string]bool{"Bash": true, "run_shell_command": true}

// NoChecks reports a session that changed files and is known to have run
// no check Penne can tell: its hooks reported all it did.
func (s *Session) NoChecks() bool {
	return s.Whole && len(s.Checks) == 0 && len(s.started) == 0 && len(s.Files) > 0
}

// check follows the session's checks through a tool call's reports, and
// what its other tools change under them.
func (s *Session) check(e Event) {
	if e.Name != "PreToolUse" && e.Name != "PostToolUse" && e.Name != "PostToolUseFailure" {
		return
	}
	if !shellTools[e.str("tool_name")] {
		if e.Name == "PostToolUse" && len(changedFiles(e)) > 0 {
			s.FilesChanged(e.At)
		}
		return
	}
	found := checksIn(e.toolInput("command"))
	if len(found) == 0 {
		return
	}
	call := e.str("tool_use_id")
	if e.Name == "PreToolUse" {
		if s.started == nil {
			s.started = map[string]time.Time{}
		}
		s.started[call] = e.At
		if len(s.started) > maxStarted {
			s.dropStarted(1)
		}
		return
	}
	began, ok := s.started[call]
	if !ok {
		began = e.At
	}
	delete(s.started, call)
	exit := exitOf(e)
	for _, f := range found {
		c := Check{Command: PlainText(f.command, maxCheckText), Dir: dirIn(e.str("cwd"), f.dir), Outcome: f.outcome(exit), Began: began, At: e.At, Outdated: s.edited.After(began)}
		s.Checks = slices.Clone(s.Checks)
		if i := s.checkIndex(c); i >= 0 {
			s.Checks = slices.Delete(s.Checks, i, i+1)
		}
		s.Checks = append(s.Checks, c)
	}
	s.trimChecks()
}

// FilesChanged takes note that files were changed at t, however that was:
// checks that began before are outdated.
func (s *Session) FilesChanged(t time.Time) {
	if t.After(s.edited) {
		s.edited = t
	}
	s.Checks = slices.Clone(s.Checks) // the kept state may still be being written
	for i := range s.Checks {
		if t.After(s.Checks[i].Began) {
			s.Checks[i].Outdated = true
		}
	}
}

// dropStarted forgets the n checks started first (all, for fewer), whose
// end was not reported. Something ran that Penne knows no more of, so the
// session is no longer known whole.
func (s *Session) dropStarted(n int) {
	for ; n > 0 && len(s.started) > 0; n-- {
		first := ""
		for call, at := range s.started {
			if f, ok := s.started[first]; !ok || at.Before(f) {
				first = call
			}
		}
		delete(s.started, first)
		s.Whole = false
	}
}

// checkIndex is the index of the kept run of c's command (-1: none).
func (s *Session) checkIndex(c Check) int {
	return slices.IndexFunc(s.Checks, func(k Check) bool { return k.Command == c.Command && k.Dir == c.Dir })
}

func (s *Session) trimChecks() {
	if n := len(s.Checks) - maxChecks; n > 0 {
		s.Checks = slices.Clone(s.Checks[n:])
	}
}

// dirIn is the folder dir, from cwd.
func dirIn(cwd, dir string) string {
	if dir == "" {
		return cwd
	}
	if filepath.IsAbs(dir) || strings.HasPrefix(dir, "~") || strings.HasPrefix(dir, "$") {
		return filepath.Clean(dir)
	}
	return filepath.Join(cwd, dir)
}

// shellExit is what a report says of the whole command line's end.
type shellExit struct {
	known, zero bool
	output      string // what it printed, when it failed and the report has it
}

// maxFailure is the highest exit code that is a program's own verdict:
// from 124 on they are a timeout's, the shell's (not found, not
// executable) and signals'.
const maxFailure = 123

// exitOf reads how a shell tool's command ended. Claude Code reports a
// nonzero exit apart (PostToolUseFailure, its error starting "Exit code
// N"); Codex reports every exit the same way, and says which only when its
// response has an exit_code; Gemini CLI's response has an error when it
// failed, and none is not said to mean success.
func exitOf(e Event) shellExit {
	in, _ := e.Payload["tool_input"].(map[string]any)
	res, _ := e.Payload["tool_response"].(map[string]any)
	yes := func(m map[string]any, keys ...string) bool {
		return slices.ContainsFunc(keys, func(k string) bool {
			b, _ := m[k].(bool)
			t, _ := m[k].(string)
			return b || t != ""
		})
	}
	if yes(in, "run_in_background", "is_background") || yes(e.Payload, "is_interrupt") ||
		yes(res, "interrupted", "backgroundTaskId", "returnCodeInterpretation") {
		return shellExit{} // it goes on, was stopped, or its nonzero exit was read as fine
	}
	verdict := func(code int, output string) shellExit {
		return shellExit{known: code >= 0 && code <= maxFailure, zero: code == 0, output: output}
	}
	switch e.Agent {
	case Gemini:
		text, _ := res["error"].(string)
		if m, ok := res["error"].(map[string]any); ok {
			if text, _ = m["message"].(string); text == "" && len(m) > 0 {
				text = " "
			}
		}
		return shellExit{known: text != "", output: text}
	case Codex:
		if code, ok := res["exit_code"].(float64); ok {
			out, _ := res["output"].(string)
			return verdict(int(code), out)
		}
		return shellExit{}
	}
	if e.Name == "PostToolUse" {
		return verdict(0, "")
	}
	first, output, _ := strings.Cut(e.str("error"), "\n")
	if n, ok := strings.CutPrefix(strings.TrimSpace(first), "Exit code "); ok {
		if code, err := strconv.Atoi(n); err == nil && code > 0 {
			return verdict(code, output)
		}
	}
	return shellExit{}
}

// foundCheck is a check in a command line, and what the line's exit says
// of it.
type foundCheck struct {
	command, dir string
	passes       bool // exit 0: it passed
	fails        bool // any other: it failed
	afterCd      bool // unless a cd in the line did
}

func (f foundCheck) outcome(x shellExit) Outcome {
	switch {
	case !x.known:
	case x.zero && f.passes:
		return OutcomePassed
	case !x.zero && f.fails && (!f.afterCd || strings.TrimSpace(x.output) != "" && !strings.Contains(x.output, "cd:")):
		return OutcomeFailed // a cd that fails says "cd: …"
	}
	return OutcomeUnknown
}

// Commands that change what a line's exit means.
var (
	// leaves can end the line early, or have it run something unseen.
	leaves = []string{"exit", "return", "exec", "trap", "eval", "break", "continue"}
	// judged are commands whose exit of 1 is an answer: Claude Code does
	// not report it as a failure when they come last.
	judged = []string{"grep", "egrep", "fgrep", "rg", "find", "diff", "test", "["}
	// harmless do not fail.
	harmless = []string{"echo", "printf", "true", ":", "export", "pwd"}
)

// checksIn finds the checks a shell command line runs. It is cautious: a
// check it finds in a construct whose exit it does not follow (a
// condition, a loop, a pipe into another command, …) says nothing of how
// it went, and a line it cannot read has none.
func checksIn(line string) []foundCheck {
	sh, ok := parseShell(line)
	if !ok {
		return nil
	}
	cmds := sh.cmds
	last := 0 // where the last list begins, whose exit is the line's
	for i := range cmds[:max(len(cmds)-1, 0)] {
		if n := cmds[i].next; n == ";" || n == "&" {
			last = i + 1
		}
	}
	followed, plain := !sh.compound, true
	for i, c := range cmds {
		name := c.name()
		if slices.Contains(leaves, name) || i >= last && c.next == "||" || i == len(cmds)-1 && (c.next == "&" || slices.Contains(judged, name)) {
			followed = false
		}
		if name == "set" { // set -e: any command before may have ended it
			plain = false
		}
	}
	// What else in the last list can fail.
	others, cds := 0, false
	for i := last; i < len(cmds); i++ {
		switch name := cmds[i].name(); {
		case cmds[i].next == "|" || slices.Contains(harmless, name):
		case name == "cd" && !cmds[i].redirected:
			cds = true
		default:
			others++
		}
	}
	var out []foundCheck
	add := func(f foundCheck) {
		out = slices.DeleteFunc(out, func(o foundCheck) bool { return o.command == f.command && o.dir == f.dir })
		out = append(out, f)
	}
	dir := ""
	for i, c := range cmds {
		for _, sub := range c.subs {
			for _, f := range checksIn(sub) {
				f.passes, f.fails, f.dir = false, false, dirIn(dir, f.dir)
				add(f)
			}
		}
		if c.name() == "cd" {
			dir = c.cd(dir)
			continue
		}
		args := c.args()
		ok, forgiving := isCheck(args)
		if !ok {
			continue
		}
		own := followed && i >= last && c.next != "|"
		add(foundCheck{command: c.text(), dir: dir, passes: own && !forgiving, fails: own && plain && others == 1, afterCd: cds})
	}
	return out
}

// runner is a program that checks code, or does with one of some
// subcommands.
type runner struct {
	program string
	subs    []string // "": whatever its arguments
	under   []string // the subcommand they come after (npm run …)
	any     bool     // they may be any of its arguments (make's targets)
	family  bool     // "test" also names test:unit and test-race
	valued  []string // flags whose value is the next argument
	dry     string   // the flag that only prints what it would do
}

var (
	scripts  = []string{"test", "lint", "build", "typecheck", "type-check", "check"}
	jsValued = []string{"--prefix", "-w", "--workspace", "-C", "--dir", "--filter", "-F", "--cwd"}
)

// runners are the checks Penne knows. To add one, add a line.
var runners = []runner{
	{program: "go", subs: []string{"test", "vet", "build"}, valued: []string{"-C"}, dry: "-n"},
	{program: "golangci-lint", subs: []string{"run"}},
	{program: "staticcheck"},
	{program: "npm", subs: []string{"test", "t"}, valued: jsValued},
	{program: "npm", under: []string{"run", "run-script"}, subs: scripts, family: true, valued: jsValued},
	{program: "pnpm", subs: scripts, family: true, valued: jsValued},
	{program: "pnpm", under: []string{"run"}, subs: scripts, family: true, valued: jsValued},
	{program: "yarn", subs: scripts, family: true, valued: jsValued},
	{program: "yarn", under: []string{"run"}, subs: scripts, family: true, valued: jsValued},
	{program: "bun", subs: []string{"test", "build"}, valued: jsValued},
	{program: "bun", under: []string{"run"}, subs: scripts, family: true, valued: jsValued},
	{program: "deno", subs: []string{"test", "lint", "check"}},
	{program: "vitest"}, {program: "jest"}, {program: "mocha"}, {program: "tsc"}, {program: "vue-tsc"}, {program: "eslint"},
	{program: "playwright", subs: []string{"test"}},
	{program: "biome", subs: []string{"check", "ci", "lint"}},
	{program: "pytest"}, {program: "unittest"}, {program: "mypy"}, {program: "pyright"}, {program: "flake8"}, {program: "pylint"}, {program: "tox"},
	{program: "ruff", subs: []string{"check"}},
	{program: "cargo", subs: []string{"test", "clippy", "build", "check", "nextest"}, valued: []string{"--manifest-path", "--config"}},
	{program: "make", subs: []string{"test", "lint", "check", "build", "vet"}, any: true, family: true, valued: []string{"-C", "-f"}, dry: "-n"},
	{program: "just", subs: []string{"test", "lint", "check", "build"}, any: true, family: true, valued: []string{"-f", "-d"}, dry: "-n"},
	{program: "swift", subs: []string{"test", "build"}},
	{program: "xcodebuild", subs: []string{"test", "build", "analyze", "build-for-testing", "test-without-building"}, any: true,
		valued: []string{"-scheme", "-target", "-project", "-workspace", "-configuration", "-destination", "-sdk", "-derivedDataPath"}},
	{program: "gradle", subs: []string{"test", "check", "build", "lint"}, any: true, valued: []string{"-p", "-x"}, dry: "-m"},
	{program: "gradlew", subs: []string{"test", "check", "build", "lint"}, any: true, valued: []string{"-p", "-x"}, dry: "-m"},
	{program: "mvn", subs: []string{"test", "verify", "compile", "package"}, any: true, valued: []string{"-f", "-pl"}},
	{program: "mvnw", subs: []string{"test", "verify", "compile", "package"}, any: true, valued: []string{"-f", "-pl"}},
	{program: "rspec"}, {program: "rubocop"}, {program: "phpunit"}, {program: "phpstan"},
	{program: "dotnet", subs: []string{"test", "build"}},
	{program: "ctest"},
}

// wrappers run the command after them and exit as it does.
var wrappers = []struct {
	words  []string
	skip   int      // arguments of its own (timeout's duration)
	valued []string // flags whose value is the next argument
}{
	{words: []string{"time"}}, {words: []string{"command"}}, {words: []string{"nohup"}}, {words: []string{"env"}, valued: []string{"-u", "-C"}},
	{words: []string{"nice"}, valued: []string{"-n"}},
	{words: []string{"timeout"}, skip: 1, valued: []string{"-k", "-s"}},
	{words: []string{"npx"}, valued: []string{"-p", "--package"}}, {words: []string{"bunx"}}, {words: []string{"pnpx"}},
	{words: []string{"npm", "exec"}}, {words: []string{"pnpm", "exec"}}, {words: []string{"pnpm", "dlx"}}, {words: []string{"yarn", "exec"}}, {words: []string{"yarn", "dlx"}}, {words: []string{"bun", "x"}},
	{words: []string{"pnpm"}}, {words: []string{"yarn"}}, // pnpm vitest
	{words: []string{"uvx"}}, {words: []string{"uv", "run"}, valued: []string{"--with", "--project", "--python", "-p"}}, {words: []string{"poetry", "run"}}, {words: []string{"pipenv", "run"}},
	{words: []string{"python", "-m"}}, {words: []string{"python3", "-m"}},
	{words: []string{"bundle", "exec"}},
}

var (
	// asksOnly are arguments with which a runner says something about
	// itself, or what it would run, and checks nothing.
	asksOnly = []string{"-h", "--help", "-help", "--version", "-version", "--list", "-list", "--dry-run", "--collect-only", "--co", "--init", "--showConfig", "--listTests", "-showsdks"}
	// forgives are arguments (or their beginnings) with which a runner
	// exits 0 whatever it finds.
	forgives = []string{"--exit-zero", "--issues-exit-code", "--ignore-errors", "--if-present", "--fail-never", "-fn", "-Dmaven.test.failure.ignore"}
)

// isCheck reports whether args is a check's command, and whether its exit
// of 0 may hide a failure.
func isCheck(args []string) (ok, forgiving bool) {
	if len(args) == 0 {
		return false, false
	}
	for _, r := range runners {
		if programOf(args[0]) == r.program && r.matches(args[1:]) {
			return true, slices.ContainsFunc(args[1:], func(a string) bool {
				return slices.ContainsFunc(forgives, func(f string) bool { return strings.HasPrefix(a, f) }) || r.program == "make" && a == "-i"
			})
		}
	}
	for _, w := range wrappers {
		if len(args) <= len(w.words) || programOf(args[0]) != w.words[0] || !slices.Equal(args[1:len(w.words)], w.words[1:]) {
			continue
		}
		rest, skip := args[len(w.words):], w.skip
		for len(rest) > 0 {
			switch a := rest[0]; {
			case slices.Contains(w.valued, a) && len(rest) > 1:
				rest = rest[2:]
				continue
			case strings.HasPrefix(a, "-") || w.words[0] == "env" && assigns(a):
			case skip > 0:
				skip--
			default:
				return isCheck(rest)
			}
			rest = rest[1:]
		}
	}
	return false, false
}

// matches reports a check in the runner's arguments.
func (r runner) matches(args []string) bool {
	var words []string // without the flags
	for i := 0; i < len(args); i++ {
		a := args[i]
		if slices.Contains(asksOnly, a) || r.dry != "" && a == r.dry {
			return false
		}
		if slices.Contains(r.valued, a) {
			i++
		} else if !strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "+") { // cargo +nightly
			words = append(words, a)
		}
	}
	if r.under != nil {
		if len(words) == 0 || !slices.Contains(r.under, words[0]) {
			return false
		}
		words = words[1:]
	}
	if r.subs == nil {
		return true
	}
	if !r.any && len(words) > 1 {
		words = words[:1]
	}
	return slices.ContainsFunc(words, func(w string) bool {
		if r.any && !r.family {
			w = w[strings.LastIndexByte(w, ':')+1:] // gradle's :app:test
		}
		return slices.ContainsFunc(r.subs, func(sub string) bool {
			rest, ok := strings.CutPrefix(w, sub)
			return ok && (rest == "" || r.family && (rest[0] == ':' || rest[0] == '-'))
		})
	})
}

// programOf is the program a command's first word names, without its path.
func programOf(word string) string {
	word = word[strings.LastIndexAny(word, `/\`)+1:]
	for _, ext := range []string{".exe", ".cmd", ".bat"} {
		word = strings.TrimSuffix(word, ext)
	}
	return word
}
