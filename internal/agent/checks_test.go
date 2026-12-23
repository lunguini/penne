package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/testwait"
)

// What a line's exit says of each check in it: on 0, and on 1 with other
// output. "?" is unknown.
func TestChecksInACommandLine(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ line, want string }{
		// The check's exit is the line's.
		{"go test ./...", "go test ./... pass fail"},
		{"  go   vet ./...  ", "go vet ./... pass fail"},
		{"GOOS=windows CGO_ENABLED=0 go build ./...", "GOOS=windows CGO_ENABLED=0 go build ./... pass fail"},
		{"cd x && go test ./...", "[x] go test ./... pass fail"},
		{"cd /w/x && cd y && npm test", "[/w/x/y] npm test pass fail"},
		{"cd x 2>/dev/null && go test ./...", "[x] go test ./... pass ?"},
		{"cd x; go test ./...", "[x] go test ./... pass fail"},
		{"go test ./... 2>&1", "go test ./... pass fail"},
		{"go test ./... > out.txt 2>&1", "go test ./... pass fail"},
		{"go test ./... && echo ok", "go test ./... pass fail"},
		{"echo start; go test ./...", "go test ./... pass fail"},
		{"yes | npm test", "npm test pass fail"},
		{"make lint # then go test ./...", "make lint pass fail"},
		{"go test \\\n  -run 'A|B' ./...", `go test -run 'A|B' ./... pass fail`},
		{"go test $(go list ./... | grep -v gen)", "go test $(go list ./... | grep -v gen) pass fail"},
		{`"go" test "./..."`, `"go" test "./..." pass fail`},
		// Only success is certain.
		{"mkdir -p out && go test ./...", "go test ./... pass ?"},
		{"source .venv/bin/activate && pytest -q", "pytest -q pass ?"},
		{"go vet ./... && go test ./...", "go vet ./... pass ?, go test ./... pass ?"},
		{"set -e\ngo test ./...", "go test ./... pass ?"},
		// Only failure is.
		{"ruff check --exit-zero .", "ruff check --exit-zero . ? fail"},
		{"golangci-lint run --issues-exit-code 0", "golangci-lint run --issues-exit-code 0 ? fail"},
		// Neither.
		{"go test ./... | tail -5", "go test ./... ? ?"},
		{"go test ./... |& tee out", "go test ./... ? ?"},
		{"npm test || true", "npm test ? ?"},
		{"go test ./...; echo done", "go test ./... ? ?"},
		{"go test ./...\necho done", "go test ./... ? ?"},
		{"go test ./... &", "go test ./... ? ?"},
		{"! go test ./...", "go test ./... ? ?"},
		{"(cd x && go test ./...)", "[x] go test ./... ? ?"},
		{"if go test ./...; then echo ok; fi", "go test ./... ? ?"},
		{"for p in a b; do go test ./$p; done", "go test ./$p ? ?"},
		{"exit 0; go test ./...", "go test ./... ? ?"},
		{"go test ./... && grep -q x y", "go test ./... ? ?"}, // grep's 1 is not reported as a failure
		{`out=$(go test ./... 2>&1); echo "$out"`, "go test ./... ? ?"},
		{"echo \"`npm test`\"", "npm test ? ?"},
		{"diff <(go vet ./...) want", "go vet ./... ? ?"},
		{"go vet ./...; go test ./...", "go vet ./... ? ?, go test ./... pass fail"},
		{"go test ./... & go vet ./...", "go test ./... ? ?, go vet ./... pass fail"},
		// Not checks.
		{`grep "go test" README.md`, ""},
		{"echo go test ./...", ""},
		{`echo "go test ./..."`, ""},
		{`git commit -m "fix: go test; npm test && make lint"`, ""},
		{"git commit -m 'a\ngo test ./...\n'", ""},
		{"cat > ci.sh <<'EOF'\ngo test ./...\nEOF", ""},
		{"cat <<-X\n\tgo test\n\tX\necho", ""},
		{"# go test ./...", ""},
		{"for x in go test; do echo $x; done", ""},
		{"X='go test'", ""},
		{`"go test ./..."`, ""},
		{"cat go test > go", ""},
		{"echo > go test", ""},
		{"which pytest", ""},
		{"pytest --version", ""},
		{"go test -list . ./...", ""},
		{"make -n test", ""},
		{"go run ./test", ""},
		{"npm run dev", ""},
		{"npm install && npm run start", ""},
		{"go test './...", ""}, // a line that does not end
		{"echo $(go test", ""},
		{"", ""},
	} {
		var got []string
		for _, f := range checksIn(c.line) {
			s := f.command
			if f.dir != "" {
				s = "[" + filepath.ToSlash(f.dir) + "] " + s
			}
			mark := func(o Outcome, word string) string {
				if o == OutcomeUnknown {
					return "?"
				}
				return word
			}
			got = append(got, s+" "+mark(f.outcome(shellExit{known: true, zero: true}), "pass")+" "+mark(f.outcome(shellExit{known: true, output: "FAIL"}), "fail"))
		}
		if g := strings.Join(got, ", "); g != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.line, g, c.want)
		}
	}
}

func TestCheckRunners(t *testing.T) {
	t.Parallel()
	for _, line := range []string{
		"go -C sub test ./...", "~/go/bin/golangci-lint run ./...", "npm t", "npm run test:unit", "npm --prefix web run typecheck", "pnpm test", "pnpm lint",
		"pnpm run build", "pnpm --filter web test", "yarn test", "yarn tsc --noEmit", "bun test", "bun run lint", "npx vitest run", "npx --yes tsc", "pnpm exec eslint .",
		"./node_modules/.bin/jest", "eslint src", "pytest -n 4", "python -m pytest tests", "python3 -m unittest", "uv run pytest", "uv run --with x mypy .", "ruff check", "mypy .",
		"cargo test", "cargo +nightly clippy", "cargo build --release", "cargo check", "make test", "make -C web lint", "just check", "swift test", "swift build",
		"xcodebuild -scheme build test", "./gradlew :app:test", "gradle check", "mvn -q clean verify", "bundle exec rspec", "vendor/bin/phpunit", "dotnet test",
		"time go test ./...", "timeout -k 5 60 go test ./...", "env A=1 go test ./...", "nice -n 5 make test",
	} {
		if n := len(checksIn(line)); n != 1 {
			t.Errorf("%q: %d checks", line, n)
		}
	}
	for _, line := range []string{"npm run testify", "yarn add test", "pnpm install", "gradle -x test assemble", "make contest", "xcodebuild -scheme test -list", "ruff format", "uv sync", "timeout 5", "python -m http.server", "time", "npx"} {
		if n := len(checksIn(line)); n != 0 {
			t.Errorf("%q: %d checks", line, n)
		}
	}
}

func bash(name string, sec int, command string, kv ...any) Event {
	return ev(name, sec, append([]any{"tool_name", "Bash", "tool_input", map[string]any{"command": command}}, kv...)...)
}

func TestCheckOutcomes(t *testing.T) {
	t.Parallel()
	const cmd = "go test ./..."
	response := func(kv ...any) []any {
		m := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return []any{"tool_response", m}
	}
	failure := func(text string) []any { return []any{"error", text} }
	background := []any{"tool_input", map[string]any{"command": cmd, "run_in_background": true}}
	for i, c := range []struct {
		agent Kind
		name  string
		line  string
		more  []any
		want  Outcome
	}{
		{Claude, "PostToolUse", cmd, nil, OutcomePassed},
		{Claude, "PostToolUse", cmd, []any{"tool_response", "text"}, OutcomePassed},
		{Claude, "PostToolUse", cmd, response("interrupted", false), OutcomePassed},
		{Claude, "PostToolUse", cmd, response("interrupted", true), OutcomeUnknown},
		{Claude, "PostToolUse", cmd, response("backgroundTaskId", "b1"), OutcomeUnknown},
		{Claude, "PostToolUse", cmd, background, OutcomeUnknown},
		{Claude, "PostToolUse", cmd + " | tail", nil, OutcomeUnknown},
		{Claude, "PostToolUseFailure", cmd, failure("Exit code 1\nFAIL"), OutcomeFailed},
		{Claude, "PostToolUseFailure", cmd, failure("Exit code 1"), OutcomeFailed},
		{Claude, "PostToolUseFailure", cmd, append(failure("Exit code 1\nFAIL"), "is_interrupt", true), OutcomeUnknown},
		{Claude, "PostToolUseFailure", cmd, failure("Exit code 127\ngo: command not found"), OutcomeUnknown},
		{Claude, "PostToolUseFailure", cmd, failure("Exit code 137"), OutcomeUnknown},
		{Claude, "PostToolUseFailure", cmd, failure("Command timed out"), OutcomeUnknown},
		{Claude, "PostToolUseFailure", cmd, nil, OutcomeUnknown},
		{Claude, "PostToolUseFailure", cmd, []any{"error", 7}, OutcomeUnknown},
		{Claude, "PostToolUseFailure", "cd x && " + cmd, failure("Exit code 1\nFAIL p"), OutcomeFailed},
		{Claude, "PostToolUseFailure", "cd x && " + cmd, failure("Exit code 1\nbash: line 1: cd: x: No such file or directory"), OutcomeUnknown},
		{Claude, "PostToolUseFailure", "cd x && " + cmd, failure("Exit code 1"), OutcomeUnknown},
		{Codex, "PostToolUse", cmd, nil, OutcomeUnknown},
		{Codex, "PostToolUse", cmd, []any{"tool_response", "ok"}, OutcomeUnknown},
		{Codex, "PostToolUse", cmd, response("exit_code", 0.0), OutcomePassed},
		{Codex, "PostToolUse", cmd, response("exit_code", 1.0), OutcomeFailed},
		{Codex, "PostToolUse", cmd, response("exit_code", "0"), OutcomeUnknown},
	} {
		ss := Sessions{}
		e := bash(c.name, i, c.line, c.more...)
		e.Agent = c.agent
		ss.Apply(e)
		if cs := ss["s1"].Checks; len(cs) != 1 || cs[0].Outcome != c.want || !cs[0].At.Equal(e.At) || cs[0].Command != cmd {
			t.Errorf("%d %s %s %q %v: %+v, want %q", i, c.agent, c.name, c.line, c.more, cs, c.want)
		}
	}
	for _, c := range []struct {
		response any
		want     Outcome
	}{{nil, OutcomeUnknown}, {map[string]any{"llmContent": "ok"}, OutcomeUnknown}, {map[string]any{"error": nil}, OutcomeUnknown},
		{map[string]any{"error": "exited 1"}, OutcomeFailed}, {map[string]any{"error": map[string]any{"message": "exited 1"}}, OutcomeFailed}} {
		ss := Sessions{}
		e := ev("AfterTool", 1, "tool_name", "run_shell_command", "tool_input", map[string]any{"command": cmd}, "tool_response", c.response)
		e.Agent = Gemini
		ss.Apply(e)
		if cs := ss["s1"].Checks; len(cs) != 1 || cs[0].Outcome != c.want {
			t.Errorf("Gemini %v: %+v, want %q", c.response, cs, c.want)
		}
	}
	for _, input := range []any{nil, "go test", map[string]any{"command": 3}, map[string]any{"command": []any{"go", "test"}}} {
		ss := Sessions{}
		ss.Apply(ev("PostToolUse", 1, "tool_name", "Bash", "tool_input", input))
		if len(ss["s1"].Checks) != 0 {
			t.Errorf("input %v made a check", input)
		}
	}
}

func edit(sec int, path string, kv ...any) Event {
	return ev("PostToolUse", sec, append([]any{"tool_name", "Edit", "tool_input", map[string]any{"file_path": path}}, kv...)...)
}

// The latest run of a command replaces the one before it, and an edit
// after a check began outdates it, a subagent's too.
func TestChecksReplaceAndOutdate(t *testing.T) {
	t.Parallel()
	ss := Sessions{}
	ss.Apply(ev("UserPromptSubmit", 0, "prompt", "fix the flaky checkout test"))
	ss.Apply(bash("PostToolUseFailure", 1, "go test ./...", "error", "Exit code 1\nFAIL"))
	ss.Apply(bash("PostToolUse", 2, "go vet ./..."))
	s := ss["s1"]
	kept := ss.Keep("")[0].Checks
	ss.Apply(edit(3, "/repo/a.go"))
	if !s.Checks[0].Outdated || !s.Checks[1].Outdated {
		t.Fatalf("an edit after: %+v", s.Checks)
	}
	if kept[0].Outdated {
		t.Fatal("the kept state, which may still be being written, changed")
	}
	ss.Apply(bash("PostToolUse", 4, "go test ./... 2>&1", "agent_id", "sub", "agent_type", "x"))
	if len(s.Checks) != 2 || s.Checks[1].Command != "go test ./..." || s.Checks[1].Outcome != OutcomePassed || s.Checks[1].Outdated {
		t.Fatalf("a subagent's later run: %+v", s.Checks)
	}
	ss.Apply(bash("PostToolUse", 5, "cd sub && go test ./..."))
	if len(s.Checks) != 3 || filepath.ToSlash(s.Checks[2].Dir) != "/repo/sub" {
		t.Fatalf("the same command elsewhere: %+v", s.Checks)
	}
	// An edit while a check runs outdates it.
	ss.Apply(bash("PreToolUse", 6, "make test", "tool_use_id", "c1"))
	ss.Apply(edit(7, "/repo/b.go", "agent_id", "sub", "agent_type", "x"))
	ss.Apply(bash("PostToolUse", 8, "make test", "tool_use_id", "c1"))
	if c := s.Checks[len(s.Checks)-1]; c.Command != "make test" || !c.Outdated {
		t.Fatalf("edited meanwhile: %+v", c)
	}
	// An edit that failed changed nothing.
	ss.Apply(bash("PostToolUse", 9, "make lint"))
	failed := edit(10, "/repo/a.go")
	failed.Name = "PostToolUseFailure"
	ss.Apply(failed)
	if c := s.Checks[len(s.Checks)-1]; c.Outdated {
		t.Fatalf("a failed edit outdated %+v", c)
	}
	for i := range maxChecks + 5 {
		ss.Apply(bash("PostToolUse", 20+i, fmt.Sprintf("go test ./p%d", i)))
	}
	if len(s.Checks) != maxChecks || s.Checks[maxChecks-1].Command != fmt.Sprintf("go test ./p%d", maxChecks+4) {
		t.Fatalf("%d kept, last %+v", len(s.Checks), s.Checks[len(s.Checks)-1])
	}
}

// No check ran is only said of a session followed from its start.
func TestNoChecksOnlyWhenTheWholeSessionWasSeen(t *testing.T) {
	t.Parallel()
	start := func(source string) Event { return ev("SessionStart", 0, "source", source) }
	lost := edit(3, "/repo/a.go")
	lost.Lost = true
	for name, c := range map[string]struct {
		events []Event
		want   bool
	}{
		"whole":              {[]Event{start("startup"), edit(1, "/repo/a.go")}, true},
		"cleared":            {[]Event{start("clear"), edit(1, "/repo/a.go")}, true},
		"compacted":          {[]Event{start("startup"), edit(1, "/repo/a.go"), start("compact")}, true},
		"changed nothing":    {[]Event{start("startup"), bash("PostToolUse", 1, "ls")}, false},
		"start not seen":     {[]Event{edit(1, "/repo/a.go")}, false},
		"start of no source": {[]Event{ev("SessionStart", 0), edit(1, "/repo/a.go")}, false},
		"resumed":            {[]Event{start("resume"), edit(1, "/repo/a.go")}, false},
		"resumed later":      {[]Event{start("startup"), edit(1, "/repo/a.go"), start("resume")}, false},
		"checked":            {[]Event{start("startup"), edit(1, "/repo/a.go"), bash("PostToolUse", 2, "go test")}, false},
		"check not reported": {[]Event{start("startup"), edit(1, "/repo/a.go"), bash("PreToolUse", 2, "go test", "tool_use_id", "x")}, false},
		"a report lost":      {[]Event{start("startup"), edit(1, "/repo/a.go"), lost}, false},
	} {
		ss := Sessions{}
		for _, e := range c.events {
			ss.Apply(e)
		}
		if got := ss["s1"].NoChecks(); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	// It stays known of a session that ended, not of one that may go on
	// while no Penne runs.
	for _, ended := range []bool{true, false} {
		ss := Sessions{}
		ss.Apply(start("startup"))
		ss.Apply(edit(1, "/repo/a.go"))
		if ended {
			ss.Apply(ev("SessionEnd", 2))
		}
		if got := restart(t, ss)["s1"].NoChecks(); got != ended {
			t.Errorf("ended %v, after a restart: %v", ended, got)
		}
	}
}

// restart is ss as the next Penne finds it.
func restart(t *testing.T, ss Sessions) Sessions {
	t.Helper()
	data, err := json.Marshal(ss.Keep(""))
	if err != nil {
		t.Fatal(err)
	}
	var kept []Session
	if err := json.Unmarshal(data, &kept); err != nil {
		t.Fatal(err)
	}
	back := Sessions{}
	back.Restore("", kept)
	return back
}

// A report that does not get through is told of by the next that does.
func TestReceiverTellsOfLostReports(t *testing.T) {
	t.Parallel()
	r, err := Listen()
	if err != nil {
		t.Skip("no loopback here:", err)
	}
	defer r.Close()
	post := func(body string) {
		t.Helper()
		res, err := http.Post(r.URL(), "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
	}
	post(`{"hook_event_name":"Stop"`) // cut short, as one past the size limit is
	post(`{"hook_event_name":"Stop"}`)
	post(`{"hook_event_name":"Stop"}`)
	if a, b := testwait.Recv(t, r.Events(), "the first"), testwait.Recv(t, r.Events(), "the second"); !a.Lost || b.Lost {
		t.Fatalf("lost: %v, then %v", a.Lost, b.Lost)
	}
}
