package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/vcs"
)

var changedFilesKey = flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'd', Mod: flatte.ModSuper | flatte.ModShift | flatte.ModAlt}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func TestChangedFilesListsTheWorkspaceAndOpensEachDiff(t *testing.T) {
	root := gitWorkspace(t,
		map[string]string{"a.txt": numbered(10, nil), "c.txt": "gone\n"},
		map[string]string{"a.txt": numbered(10, map[int]string{5: "five"}), "b.txt": "new\nfile\n"})
	os.Remove(filepath.Join(root, "c.txt"))
	d := openWorkspace(t, root, 160)
	d.Send(changedFilesKey)
	d.Settle()
	s := d.State()
	cl := s.shownChanges()
	if cl == nil || cl.loading || cl.err != nil {
		t.Fatalf("⌥⇧⌘D showed %q (%+v)", s.file.path, cl)
	}
	text := frameText(d.Frame())
	for _, want := range []string{"3 files changed since HEAD", "a.txt", "b.txt", "c.txt", "+1", "−1", "+2", "Refresh", "Changes"} {
		if !strings.Contains(text, want) {
			t.Fatalf("frame lacks %q:\n%s", want, text)
		}
	}
	// Keys move down the list; Enter opens the diff.
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s := d.State(); s.file.path != diffTab("b.txt") || s.shownDiff() == nil || !s.shownDiff().base.New {
		t.Fatalf("Enter on b.txt showed %q", s.file.path)
	}
	// Back on the list, a click opens a file's diff.
	d.Send(changedFilesKey)
	d.Settle()
	clickText(t, d, "c.txt", 20, 160, flatte.MouseLeft, 1)
	d.Settle()
	if s := d.State(); s.file.path != diffTab("c.txt") || s.shownDiff() == nil || !s.shownDiff().gone {
		t.Fatalf("clicking c.txt showed %q", s.file.path)
	}
	if !strings.Contains(frameText(d.Frame()), "HEAD ↔ Deleted") {
		t.Fatalf("the deleted file's diff:\n%s", frameText(d.Frame()))
	}
}

func TestChangedFilesRefreshAndEmpty(t *testing.T) {
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, nil)
	d := openWorkspace(t, root, 160)
	d.Send(changedFilesKey)
	d.Settle()
	if text := frameText(d.Frame()); !strings.Contains(text, "No changes since HEAD") {
		t.Fatalf("a clean tree:\n%s", text)
	}
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("b\n"), 0o644)
	clickText(t, d, "Refresh", 0, 160, flatte.MouseLeft, 1)
	d.Settle()
	if text := frameText(d.Frame()); !strings.Contains(text, "1 file changed since HEAD") {
		t.Fatalf("after Refresh:\n%s", text)
	}
	// The tab toggles nothing else: closing it forgets the list.
	d.Send(cmdChord('w'))
	d.Settle()
	if s := d.State(); len(s.changes) != 0 || s.file.path != "" {
		t.Fatalf("closing the tab kept %v, shows %q", s.changes, s.file.path)
	}
}

func TestChangedFilesOutsideARepository(t *testing.T) {
	d := openWorkspace(t, t.TempDir(), 120)
	d.Send(changedFilesKey)
	d.Settle()
	if text := frameText(d.Frame()); !strings.Contains(text, "Not in a git repository") {
		t.Fatalf("outside a repository:\n%s", text)
	}
}

// agentWorktree is a repository with an agent's worktree beside it: the
// agent committed one edit and left another file uncommitted, and the main
// branch moved on since.
func agentWorktree(t *testing.T) (root, wt string) {
	t.Helper()
	root = gitWorkspace(t, map[string]string{"a.txt": numbered(10, nil), "b.txt": "b\n"}, nil)
	wt = filepath.Join(t.TempDir(), "session-1")
	gitIn(t, root, "worktree", "add", "-q", "-b", "penne/session-1", wt, "HEAD")
	os.WriteFile(filepath.Join(wt, "a.txt"), []byte(numbered(10, map[int]string{3: "three"})), 0o644)
	gitIn(t, wt, "commit", "-q", "-am", "agent")
	os.WriteFile(filepath.Join(wt, "new.go"), []byte("package p\n"), 0o644)
	os.WriteFile(filepath.Join(root, "b.txt"), []byte("main\n"), 0o644)
	gitIn(t, root, "commit", "-q", "-am", "main moves")
	return root, wt
}

func TestAgentSessionChangesSinceItsBranchBegan(t *testing.T) {
	root, wt := agentWorktree(t)
	withReports(t, hookReport("UserPromptSubmit", "s1", "", 1, "cwd", wt, "prompt", "add new.go"), hookReport("Stop", "s1", "", 1, "cwd", wt))
	// Later reports arrive on F12: the driver settles a stream to its end,
	// so a test cannot hold one open.
	var later []agent.Event
	app := App(New(root))
	handle := app.Handle
	app.Handle = func(s *State, ev flatte.Event, fx flatte.Effects[State]) {
		if k, ok := ev.(flatte.KeyEvent); ok && k.Key == flatte.KeyF12 {
			for _, e := range later {
				s.agentReport(e, fx)
			}
			return
		}
		handle(s, ev, fx)
	}
	d := flatest.Start(app, 200)
	t.Cleanup(d.Close)
	d.Settle()
	clickText(t, d, "Review changes", 0, 200, flatte.MouseLeft, 1)
	d.Settle()
	cl := d.State().shownChanges()
	if cl == nil || cl.err != nil || cl.set.Branch != "penne/session-1" || cl.set.Base == "HEAD" {
		t.Fatalf("the session's changes: %+v", cl)
	}
	text := frameText(d.Frame())
	for _, want := range []string{"2 files changed on penne/session-1 since its branch began", "a.txt", "new.go"} {
		if !strings.Contains(text, want) {
			t.Fatalf("frame lacks %q:\n%s", want, text)
		}
	}
	for _, r := range cl.rows {
		if r.Path == "b.txt" {
			t.Fatalf("the main branch's own change is listed: %+v", cl.rows)
		}
	}
	clickText(t, d, "a.txt", 20, 200, flatte.MouseLeft, 1)
	d.Settle()
	s := d.State()
	dv := s.shownDiff()
	if dv == nil || dv.err != nil || dv.rev != cl.set.Base || !filepath.IsAbs(dv.path) {
		t.Fatalf("a.txt's diff: %q %+v", s.file.path, dv)
	}
	if del, ins := diffStats(dv.ops); del != 1 || ins != 1 {
		t.Fatalf("a.txt −%d +%d, want the agent's committed edit −1 +1", del, ins)
	}
	text = frameText(d.Frame())
	for _, want := range []string{"Branch start " + shortRev(cl.set.Base) + " ↔ Working copy", "three", "a.txt (changes)"} {
		if !strings.Contains(text, want) {
			t.Fatalf("frame lacks %q:\n%s", want, text)
		}
	}
	// Show File opens the worktree's file beside the workspace's, and back.
	d.Send(showChangesKey)
	d.Settle()
	if s := d.State(); s.file.path != dv.path || !filepath.IsAbs(s.file.path) || !s.file.ready() {
		t.Fatalf("⇧⌘D on the session's diff: %q, notice %q", s.file.path, s.notice)
	}
	d.State().requestCloseTab(d.State().tabIndex(dv.path), flatte.Effects[State]{})
	d.State().open(diffTab(diffKey(dv.path, dv.rev)), flatte.Effects[State]{})

	// The agent goes on working: its reports refresh the list, open in
	// its tab behind the diff.
	os.WriteFile(filepath.Join(wt, "more.txt"), []byte("x\n"), 0o644)
	later = []agent.Event{hookReport("PostToolUse", "s1", "", 2, "cwd", wt, "tool_name", "Write")}
	d.Send(key(flatte.KeyF12))
	d.Settle()
	cl = d.State().changes[changesKey(cl.dir, cl.session)]
	if cl == nil || len(cl.set.Files) != 3 {
		t.Fatalf("after the agent wrote more.txt: %+v", cl)
	}
}

func TestChangeRowsUseWorkspacePathsInside(t *testing.T) {
	root := t.TempDir()
	in := changeRows(vcs.ChangeSet{Top: root, Files: []vcs.Change{{Path: "x/a.go"}}}, root)
	out := changeRows(vcs.ChangeSet{Top: root, Files: []vcs.Change{{Path: "x/a.go"}}}, filepath.Join(root, "y"))
	if in[0].path != "x/a.go" || out[0].path != filepath.Join(root, "x", "a.go") {
		t.Fatalf("paths: inside %q, outside %q", in[0].path, out[0].path)
	}
}

func TestSessionInTheWorkspaceListsOnlyItsOwnFiles(t *testing.T) {
	root := gitWorkspace(t,
		map[string]string{"a.txt": "a\n", "b.txt": "b\n"},
		map[string]string{"a.txt": "agent\n", "b.txt": "mine\n"})
	withReports(t,
		hookReport("UserPromptSubmit", "busy", "", 1, "cwd", root, "prompt", "edit a"),
		agent.Event{Name: "PostToolUse", At: time.Unix(2, 0), Payload: map[string]any{
			"hook_event_name": "PostToolUse", "session_id": "busy", "cwd": root, "tool_name": "Edit",
			"tool_input": map[string]any{"file_path": filepath.Join(root, "a.txt")}}},
		hookReport("UserPromptSubmit", "idle", "", 3, "cwd", root, "prompt", "just asking"),
	)
	d := openWorkspace(t, root, 200)
	text := frameText(d.Frame())
	if n := strings.Count(text, "Review changes"); n != 1 {
		t.Fatalf("%d Review changes links, want 1 (the session that changed nothing has none):\n%s", n, text)
	}
	clickText(t, d, "Review changes", 0, 200, flatte.MouseLeft, 1)
	d.Settle()
	cl := d.State().shownChanges()
	if cl == nil || len(cl.rows) != 1 || cl.rows[0].Path != "a.txt" {
		t.Fatalf("the session's list: %+v", cl)
	}
	if text := frameText(d.Frame()); !strings.Contains(text, "1 file changed by this session") {
		t.Fatalf("heading:\n%s", text)
	}
	// The workspace's own list still has both.
	d.Send(changedFilesKey)
	d.Settle()
	if cl := d.State().shownChanges(); cl == nil || len(cl.rows) != 2 {
		t.Fatalf("the workspace's list: %+v", cl)
	}
}
