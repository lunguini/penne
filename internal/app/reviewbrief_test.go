package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
)

const (
	briefAsk = "Move the retry logic out of the client.\n\nKeep the exported names as they are, and do not touch the generated code. " +
		"Callers must not notice: the same errors, the same waits between tries, and the same number of tries when the server says nothing about when to come back."
	briefSaid = "The retries live in **retry.go** now, and `client.go` only calls `Do`.\n\n- the waits are unchanged\n- a cancelled context stops the wait\n\n" +
		"```go\nfunc Do(ctx context.Context) error\n```\n\nI did not touch the generated code."
)

// toolReport is a tool call's report.
func toolReport(name, session, cwd string, sec int, tool string, input map[string]any, kv ...string) agent.Event {
	e := hookReport(name, session, "", sec, append([]string{"cwd", cwd, "tool_name", tool}, kv...)...)
	e.Payload["tool_input"] = input
	switch {
	case tool != "Bash":
	case name == "PostToolUse":
		e.Payload["tool_response"] = map[string]any{"stdout": "ok", "stderr": "", "interrupted": false, "isImage": false, "noOutputExpected": false}
	case name == "PostToolUseFailure":
		e.Payload["is_interrupt"], e.Payload["duration_ms"] = false, 12.0
	}
	return e
}

func ranReport(name, cwd string, sec int, command string, kv ...string) agent.Event {
	return toolReport(name, "a", cwd, sec, "Bash", map[string]any{"command": command}, kv...)
}

func editReport(root, file string, sec int) agent.Event {
	return toolReport("PostToolUse", "a", root, sec, "Edit", map[string]any{"file_path": filepath.Join(root, file)})
}

// briefed opens the changes of session a, whose reports are events (of a
// session in root), in a frame width columns wide.
func briefed(t *testing.T, width int, events func(root string) []agent.Event, options ...testOption) (*flatest.Driver[State], string) {
	t.Helper()
	root := gitWorkspace(t, map[string]string{"client.go": "package p\n", "retry.go": "package p\n"},
		map[string]string{"client.go": "package p\n\nvar a int\n", "retry.go": "package p\n\nvar b int\n"})
	changedAt(t, root, 100)
	d := launch(t, root, append([]testOption{withReports(t, events(root)...)}, options...)...)
	d.Resize(width, 50)
	d.Settle()
	d.State().agents.clock = time.Unix(600, 0)
	openBrief(t, d, root)
	return d, root
}

// changedAt sets when root's changed files were last written.
func changedAt(t *testing.T, root string, sec int64) {
	t.Helper()
	for _, f := range []string{"client.go", "retry.go"} {
		if err := os.Chtimes(filepath.Join(root, f), time.Unix(sec, 0), time.Unix(sec, 0)); err != nil {
			t.Fatal(err)
		}
	}
}

func openBrief(t *testing.T, d *flatest.Driver[State], root string) {
	t.Helper()
	d.Send(flatte.MenuEvent{ID: actReviewAgent + actSep + "a\x00" + root})
	waitFor(t, d, "the session's changes", func(s *State) bool { cl := s.shownChanges(); return cl != nil && cl.loaded && len(cl.rows) == 2 })
	d.Settle()
}

func briefEvents(root string) []agent.Event {
	return []agent.Event{
		hookReport("SessionStart", "a", "", 1, "cwd", root, "source", "startup"),
		hookReport("UserPromptSubmit", "a", "", 2, "cwd", root, "prompt", briefAsk),
		editReport(root, "retry.go", 3),
		ranReport("PostToolUse", root, 60, "go vet ./..."),
		editReport(root, "client.go", 100),
		ranReport("PostToolUse", root, 120, "go build ./... 2>&1"),
		ranReport("PostToolUseFailure", root, 240, "cd "+root+"/sub && go test ./...", "error", "Exit code 1\n--- FAIL: TestDo"),
		ranReport("PostToolUse", root, 300, "golangci-lint run | tail -5"),
		hookReport("Stop", "a", "", 480, "cwd", root, "last_assistant_message", briefSaid),
	}
}

func wantIn(t *testing.T, d *flatest.Driver[State], want ...string) {
	t.Helper()
	text := frameText(d.Frame())
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Fatalf("frame lacks %q:\n%s", w, text)
		}
	}
}

func wantNotIn(t *testing.T, d *flatest.Driver[State], not ...string) {
	t.Helper()
	d.Frame()
	text := pageText(d) // the Agents pane shows prompts too
	for _, w := range not {
		if strings.Contains(text, w) {
			t.Fatalf("frame has %q:\n%s", w, text)
		}
	}
}

// pageText is the changes page of a frame, from the heading down.
func pageText(d *flatest.Driver[State]) string {
	r := d.State().rects[idChangesView]
	var out []string
	for i, line := range strings.Split(frameText(d.Frame()), "\n") {
		if i >= r.Y && i < r.Y+r.H {
			rs := []rune(line)
			out = append(out, strings.TrimRight(string(rs[min(r.X, len(rs)):min(r.X+r.W, len(rs))]), " "))
		}
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n"
}

func TestReviewBriefGolden(t *testing.T) {
	t.Parallel()
	for name, width := range map[string]int{"brief": 150, "brief-narrow": 80} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, _ := briefed(t, width, briefEvents)
			d.Frame()
			flatest.AssertGolden(t, "testdata/"+name+".golden", pageText(d))
		})
	}
}

// reviewBriefSnapshot is the design snapshot's brief.
func reviewBriefSnapshot(t *testing.T) *State {
	t.Helper()
	d, _ := briefed(t, 140, briefEvents)
	return d.State()
}

func TestReviewBriefShowsTheRest(t *testing.T) {
	t.Parallel()
	d, _ := briefed(t, 150, briefEvents)
	const askEnd, saidEnd = "when to come back.", "I did not touch the generated code."
	wantIn(t, d, "You", "Claude Code", "passed 9m ago, files changed since", "failed 6m ago", "result unknown, 5m ago", "in sub")
	wantNotIn(t, d, askEnd, saidEnd, "**", "seen")

	// By click.
	clickTarget(t, d, idBriefAsked+briefMore)
	wantIn(t, d, askEnd, "Show less")
	wantNotIn(t, d, saidEnd)
	clickTarget(t, d, idBriefAsked+briefMore)
	wantNotIn(t, d, askEnd)

	// By key: up from the first file, through the controls.
	s := d.State()
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyUp))
	if at := s.shownChanges().brief.at; at != idBriefAnswer {
		t.Fatalf("Up from the first file: %q", at)
	}
	d.Send(key(flatte.KeyEnter))
	wantIn(t, d, saidEnd, "func Do(ctx context.Context) error")
	d.Send(key(flatte.KeyUp))
	d.Send(char(' '))
	wantIn(t, d, askEnd)
	d.Send(key(flatte.KeyUp)) // the top
	if cl := s.shownChanges(); cl.scroll.at != 0 || cl.brief.at != idBriefAsked {
		t.Fatalf("scroll %v, at %q", cl.scroll.at, cl.brief.at)
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	if cl := s.shownChanges(); cl.brief.at != "" || cl.list.Cursor() != 0 {
		t.Fatalf("Down past the controls: %q, file %d", cl.brief.at, cl.list.Cursor())
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if dv := s.shownDiff(); dv == nil || dv.path != "retry.go" {
		t.Fatalf("Enter on the second file showed %q", s.currentFile().path)
	}
}

// The files scroll into view under a brief taller than the page.
func TestReviewBriefScrollsWithTheFiles(t *testing.T) {
	t.Parallel()
	d, _ := briefed(t, 100, briefEvents)
	d.Resize(100, 22)
	clickTarget(t, d, idBriefAsked+briefMore)
	d.Send(key(flatte.KeyDown))
	d.Settle()
	wantIn(t, d, "M  retry.go")
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyUp))
	d.Settle()
	if cl := d.State().shownChanges(); cl.scroll.at != 0 {
		t.Fatalf("Up to the top left the page at %v", cl.scroll.at)
	}
	x, y := textAt(t, d, "Move the retry")
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	d.Settle()
	if cl := d.State().shownChanges(); cl.scroll.at == 0 {
		t.Fatal("the wheel over the brief did not scroll")
	}
}

func TestReviewBriefSaysOnlyWhatIsKnown(t *testing.T) {
	t.Parallel()
	const none = "No tests, linters or builds seen"
	started := func(root string) agent.Event {
		return hookReport("SessionStart", "a", "", 1, "cwd", root, "source", "startup")
	}
	prompt := func(root, text string, sec int) agent.Event {
		return hookReport("UserPromptSubmit", "a", "", sec, "cwd", root, "prompt", text)
	}
	edits := func(root string) []agent.Event {
		return []agent.Event{editReport(root, "client.go", 5), editReport(root, "retry.go", 6)}
	}
	for name, c := range map[string]struct {
		events    func(root string) []agent.Event
		want, not []string
	}{
		"seen whole, nothing checked": {func(root string) []agent.Event {
			return append([]agent.Event{started(root), prompt(root, "tidy the client up", 2)}, edits(root)...)
		}, []string{"tidy the client up", none}, []string{"Claude Code\n", "Show"}},
		"begun before Penne": {func(root string) []agent.Event {
			return append([]agent.Event{prompt(root, "tidy the client up", 2)}, edits(root)...)
		}, []string{"tidy the client up"}, []string{none, "passed"}},
		"asked again": {func(root string) []agent.Event {
			return append(edits(root), prompt(root, "tidy the client up", 7),
				hookReport("Stop", "a", "", 8, "cwd", root, "last_assistant_message", "\x1b[31mTidied\x1b[0m \u202eit\x07."),
				prompt(root, "now the server too", 9))
		}, []string{"Tidied it.", "Claude Code, before the latest request", "Show 1 later request"}, []string{"now the server too"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, _ := briefed(t, 150, c.events)
			wantIn(t, d, c.want...)
			wantNotIn(t, d, c.not...)
			if name == "asked again" {
				clickTarget(t, d, idBriefAsked+briefMore)
				wantIn(t, d, "now the server too")
			}
		})
	}
	// A session that said nothing has none but whose the changes are, and
	// the workspace's own list has none at all.
	d, _ := briefed(t, 150, edits)
	if text := strings.TrimSpace(pageText(d)); !strings.HasPrefix(text, unsureStart) {
		t.Fatalf("a brief of nothing:\n%s", text)
	}
	d, _ = briefed(t, 150, briefEvents)
	d.Send(changedFilesKey)
	d.Settle()
	if text := pageText(d); !strings.Contains(text, "client.go") {
		t.Fatalf("the workspace's list:\n%s", text)
	}
	wantNotIn(t, d, "go build", "Move the retry")
}

// A file changed through the shell, or by the user, outdates the checks
// before it, also one the session's list does not show.
func TestReviewBriefSeesFilesChangedOutsideTools(t *testing.T) {
	t.Parallel()
	d, root := briefed(t, 150, briefEvents)
	if text := pageText(d); !strings.Contains(text, "passed 8m ago\n") { // go build, at 120
		t.Fatalf("before:\n%s", text)
	}
	if err := os.Remove(filepath.Join(root, "client.go")); err != nil { // a deleted file has no time
		t.Fatal(err)
	}
	other := filepath.Join(root, "notes.txt")
	if err := os.WriteFile(other, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(other, time.Unix(200, 0), time.Unix(200, 0)); err != nil {
		t.Fatal(err)
	}
	clickTarget(t, d, idChangesRefresh)
	d.Settle()
	if text := pageText(d); !strings.Contains(text, "passed 8m ago, files changed since") || !strings.Contains(text, "failed 6m ago\n") { // go test, at 240
		t.Fatalf("after:\n%s", text)
	}
	wantNotIn(t, d, "notes.txt")
}

// The brief is there again after a restart.
func TestReviewBriefSurvivesARestart(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	d, root := briefed(t, 150, func(root string) []agent.Event {
		return append(briefEvents(root), hookReport("SessionEnd", "a", "", 500, "cwd", root))
	}, stateAt(dir))
	if !d.State().keepState() {
		t.Fatal(d.State().notice)
	}
	if err := filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), "Move the retry") {
			if fi, err := e.Info(); err != nil || fi.Mode().Perm() != 0o600 {
				t.Errorf("%s holds the prompt with mode %v", path, fi.Mode())
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	d = launch(t, root, stateAt(dir))
	d.Resize(150, 50)
	d.Settle()
	openBrief(t, d, root)
	wantIn(t, d, "Move the retry logic", "The retries live in", "go build ./...", "failed", "files changed since")
}

func TestClipMarkdown(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("word ", 60)
	for _, c := range []struct {
		in, want string
		cut      bool
	}{
		{"short", "short", false},
		{"a\nb\nc\nd\ne\nf", "a\nb\nc\nd\ne…", true},
		{"Done:\n```go\nx\n```\n" + long, "Done:\n\n…", true},
		{"```\na\nb\nc\nd\ne\nf\n```", "```\na\nb\nc\nd…", true},
		{"Done **" + long + "**", "Done " + strings.TrimSpace(strings.Repeat("word ", 46)) + "…", true},
	} {
		if got, cut := clipMarkdown(c.in); got != c.want || cut != c.cut {
			t.Errorf("%q:\n got %q %v\nwant %q %v", c.in, got, cut, c.want, c.cut)
		}
	}
}
