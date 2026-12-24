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

// liveAgent is session a reporting as it works in root. The driver runs a
// stream to its end, so reports go straight to agentReport, as the stream's
// fold does.
type liveAgent struct {
	t    *testing.T
	d    *flatest.Driver[State]
	fx   flatte.Effects[State]
	root string
	id   string // "": a
}

// follow launches Penne on root with session a able to report.
func follow(t *testing.T, root string, options ...testOption) *liveAgent {
	t.Helper()
	return followAt(t, realPath(root), options...)
}

// followAt is follow with the workspace opened as root is written (a link,
// say); the agent reports real paths.
func followAt(t *testing.T, root string, options ...testOption) *liveAgent {
	t.Helper()
	a := &liveAgent{t: t, root: realPath(root)}
	app := App(testState(t, root, options...))
	start := app.Init
	app.Init = func(s *State, fx flatte.Effects[State]) {
		a.fx = fx
		start(s, fx)
	}
	a.d = flatest.Start(app, 160)
	t.Cleanup(a.d.Close)
	a.d.Settle()
	a.d.Resize(170, 50)
	return a
}

func (a *liveAgent) session() string {
	if a.id == "" {
		return "a"
	}
	return a.id
}

func (a *liveAgent) report(name string, kv ...any) {
	a.t.Helper()
	p := map[string]any{"hook_event_name": name, "session_id": a.session(), "cwd": a.root, "prompt": "Shout about it all"}
	e := agent.Event{Name: name, At: time.Now(), Payload: p}
	for i := 0; i+1 < len(kv); i += 2 {
		p[kv[i].(string)] = kv[i+1]
	}
	if in, ok := p["tool_input"].(map[string]any); ok && name == "PreToolUse" { // as the receiver does
		path := in["file_path"].(string)
		if data, err := os.ReadFile(path); err == nil {
			e.Prior = map[string][]byte{path: data}
		} else {
			e.Absent = []string{path}
		}
	}
	a.d.State().agentReport(e, a.fx)
	a.d.Settle()
}

// start begins the session and waits for its snapshot.
func (a *liveAgent) start() {
	a.t.Helper()
	a.report("SessionStart", "source", "startup")
	waitFor(a.t, a.d, "the snapshot", func(s *State) bool {
		_, ok, err := s.localStore().Baseline(a.session(), startName)
		return ok && err == nil
	})
}

// edit has the session's Edit tool write path.
func (a *liveAgent) edit(path, text string) {
	a.t.Helper()
	file := filepath.Join(a.root, path)
	in := map[string]any{"file_path": file}
	a.report("PreToolUse", "tool_name", "Edit", "tool_input", in)
	a.write(path, text)
	a.report("PostToolUse", "tool_name", "Edit", "tool_input", in)
	a.d.Settle()
}

func (a *liveAgent) write(path, text string) {
	a.t.Helper()
	if err := os.WriteFile(filepath.Join(a.root, path), []byte(text), 0o644); err != nil {
		a.t.Fatal(err)
	}
}

// rejectAll presses Reject All and agrees; asked says whether it asked.
func (a *liveAgent) rejectAll() (asked bool) {
	a.t.Helper()
	clickText(a.t, a.d, "Reject All", 0, 0, flatte.MouseLeft, 1)
	if quitAlert(a.t, a.d) == nil {
		return false
	}
	a.d.Answer(flatte.DialogResult{Button: 0})
	return true
}

// In a checkout shared with the user, a review shows the session's changes
// alone, and Reject takes out those alone: what was there before it, not
// committed or not even tracked, stays.
func TestReviewLeavesTheUsersWork(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.txt": "a\nb\nc\n"}, map[string]string{"a.txt": "a\nMINE\nc\n", "notes.txt": "my note\n"})
	for _, c := range []struct{ path, mine string }{{"a.txt", "a\nMINE\nc\n"}, {"notes.txt", "my note\n"}} {
		a := follow(t, root)
		a.start()
		a.edit(c.path, c.mine+"the agent's\n")
		dv := openReview(t, a.d, a.root)
		text := frameText(a.d.Frame())
		if dv.unsure != "" || dv.base.New || len(dv.hunks()) != 1 || dv.removed != 0 || dv.added != 1 || !strings.Contains(text, "Before the session") {
			t.Fatalf("%s: unsure %q, −%d +%d:\n%s", c.path, dv.unsure, dv.removed, dv.added, text)
		}
		if !a.rejectAll() {
			t.Fatal("Reject All did not ask")
		}
		waitFor(t, a.d, "the edit taken out", func(*State) bool { b, _ := os.ReadFile(filepath.Join(a.root, c.path)); return string(b) == c.mine })
		if s := a.d.State(); kept(t, s, c.path)[0] != "Reject" || kept(t, s, c.path)[1] != keptReject || versionText(t, s, c.path, 1) != c.mine+"the agent's\n" {
			t.Fatalf("%s: what was rejected is not kept: %v", c.path, kept(t, s, c.path))
		}
	}
}

// A file the session made goes to the Trash, unless it changed since the
// review was read.
func TestReviewRejectsAFileTheSessionMade(t *testing.T) {
	t.Parallel()
	bucket := t.TempDir()
	a := follow(t, gitWorkspace(t, map[string]string{"a.txt": "a\n"}, nil), trashTo(bucket))
	a.start()
	a.edit("new.txt", "made\n")
	if dv := openReview(t, a.d, a.root); dv.unsure != "" || !dv.base.New {
		t.Fatalf("unsure %q, new %v", dv.unsure, dv.base.New)
	}
	a.write("new.txt", "made\nmore\n")
	a.rejectAll()
	waitFor(t, a.d, "the refusal", func(s *State) bool { return strings.Contains(s.notice, "changed on disk") })
	if got := readFile(t, a.root, "new.txt"); got != "made\nmore\n" {
		t.Fatalf("new.txt = %q", got)
	}
	tick(a.d)
	waitFor(t, a.d, "the newer text", func(s *State) bool { dv := s.shownDiff(); return dv.computed && dv.added == 2 })
	a.rejectAll()
	waitFor(t, a.d, "the file gone", func(*State) bool { _, err := os.Stat(filepath.Join(a.root, "new.txt")); return os.IsNotExist(err) })
	if readFile(t, bucket, "new.txt") != "made\nmore\n" || versionText(t, a.d.State(), "new.txt", 0) != "made\nmore\n" {
		t.Fatal("the file cannot be brought back")
	}
}

// Where Penne cannot tell the session's changes from the user's, the
// review says so and shows them all, and nothing is rejected.
func TestReviewUnsureRejectsNothing(t *testing.T) {
	t.Parallel()
	mine := "a\nMINE\nc\n"
	for name, c := range map[string]struct {
		run func(a *liveAgent)
		why string
	}{
		"begun before Penne saw it": {func(a *liveAgent) { a.edit("a.txt", mine+"agent\n") }, unsureStart},
		"resumed": {func(a *liveAgent) {
			a.report("SessionStart", "source", "resume")
			a.edit("a.txt", mine+"agent\n")
		}, unsureStart},
		"changed after it began, before its edit": {func(a *liveAgent) {
			a.start()
			a.write("a.txt", mine+"who wrote this?\n")
			a.edit("a.txt", mine+"who wrote this?\nagent\n")
		}, unsureFile},
		"no history kept": {func(a *liveAgent) {
			a.report("SessionStart", "source", "startup")
			a.edit("a.txt", mine+"agent\n")
		}, unsureStart},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := gitWorkspace(t, map[string]string{"a.txt": "a\nb\nc\n"}, map[string]string{"a.txt": mine})
			var options []testOption
			if name == "no history kept" {
				options = append(options, stateOff())
			}
			a := follow(t, root, options...)
			c.run(a)
			dv := openReview(t, a.d, a.root)
			was := readFile(t, a.root, "a.txt")
			text := frameText(a.d.Frame())
			if dv.unsure != c.why || !strings.Contains(text, "Some changes may not be the session's") || !strings.Contains(text, "MINE") || !strings.Contains(text, "agent") {
				t.Fatalf("unsure %q:\n%s", dv.unsure, text)
			}
			if a.rejectAll() {
				t.Fatal("offered to reject what may be the user's")
			}
			clickText(t, a.d, "agent", 0, 0, flatte.MouseLeft, 1)
			clickText(t, a.d, "Reject", 0, 0, flatte.MouseLeft, 1)
			a.d.State().rejectChanges(dv, true, flatte.Effects[State]{}) // nor by another way in
			a.d.Settle()
			if got := readFile(t, a.root, "a.txt"); got != was {
				t.Fatalf("a.txt = %q", got)
			}
		})
	}
}

// The baseline and the accepted marks outlive Penne: a later launch
// reviews against the one with the other.
func TestReviewBaselineAfterARelaunch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mine := "a\nMINE\nc\n"
	root := gitWorkspace(t, map[string]string{"a.txt": "a\nb\nc\n"}, map[string]string{"a.txt": mine})
	a := follow(t, root, stateAt(dir))
	a.start()
	a.edit("a.txt", mine+"agent\n")
	openReview(t, a.d, a.root)
	clickText(t, a.d, "Accept All", 0, 0, flatte.MouseLeft, 1)
	a.d.Send(flatte.QuitRequest{})
	d := launch(t, a.root, stateAt(dir))
	d.Resize(170, 50)
	waitFor(t, d, "the session kept", func(s *State) bool { return s.agents.sessions["a"] != nil })
	if dv := openReview(t, d, a.root); dv.unsure != "" || dv.added != 1 || dv.removed != 0 {
		t.Fatalf("unsure %q, −%d +%d", dv.unsure, dv.removed, dv.added)
	}
	if text := frameText(d.Frame()); !strings.Contains(text, "1 of 1 accepted") {
		t.Fatalf("the accepted mark is lost:\n%s", text)
	}
}
