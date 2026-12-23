package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/vcs"
)

const reviewBefore = "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\n"

// reviewing opens, as an Agents row's Review Changes does, session a's
// review of a.txt, where the session changed lines 2 and 8.
func reviewing(t *testing.T, open ...string) (*flatest.Driver[State], string, *diffView) {
	t.Helper()
	after := strings.Replace(strings.Replace(reviewBefore, "two", "TWO", 1), "eight", "EIGHT", 1)
	root := gitWorkspace(t, map[string]string{"a.txt": reviewBefore}, map[string]string{"a.txt": after})
	d := launch(t, root)
	d.Resize(160, 50)
	s := d.State()
	s.agents.sessions["a"] = &agent.Session{ID: "a", State: agent.Working, Reported: true, Files: []string{filepath.Join(root, "a.txt")}, Cwd: root, Goal: "Shout"}
	keepBefore(t, s, root, "a.txt", reviewBefore)
	for _, p := range open {
		selectPath(t, d, p)
		d.Send(key(flatte.KeyEnter))
		d.Settle()
	}
	d.Send(flatte.MenuEvent{ID: actReviewAgent + actSep + "a\x00" + root})
	waitFor(t, d, "the session's changes", func(s *State) bool { cl := s.shownChanges(); return cl != nil && cl.loaded && len(cl.rows) == 1 })
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the review diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed && dv.reviewing() })
	d.Frame()
	return d, root, s.shownDiff()
}

// keepBefore is session a seen from its beginning, in root as committed,
// where path had text before its first edit.
func keepBefore(t *testing.T, s *State, root, path, text string) {
	t.Helper()
	at := time.Now()
	start, err := json.Marshal(vcs.Snapshot{Top: root, Head: gitOut(t, root, "rev-parse", "HEAD"), Done: at})
	if err != nil {
		t.Fatal(err)
	}
	store := s.localStore()
	if err := errors.Join(store.KeepBaseline(at, "a", startName, start, false), store.KeepBaseline(at, "a", path, []byte(text), false)); err != nil {
		t.Fatal(err)
	}
	s.agents.sessions["a"].FirstTool = at.Add(time.Millisecond)
}

// A click picks a whole change; Reject takes only that one back out of the
// file on disk, and the diff follows.
func TestReviewRejectHunk(t *testing.T) {
	t.Parallel()
	d, root, dv := reviewing(t)
	if !strings.Contains(frameText(d.Frame()), "0 of 2 accepted") {
		t.Fatalf("no review strip:\n%s", frameText(d.Frame()))
	}
	clickText(t, d, "TWO", 0, 0, flatte.MouseLeft, 1)
	if dv.pickCount() != 2 || !strings.Contains(frameText(d.Frame()), "1 change picked") {
		t.Fatalf("picked %d lines:\n%s", dv.pickCount(), frameText(d.Frame()))
	}
	clickText(t, d, "Reject", 0, 0, flatte.MouseLeft, 1)
	want := strings.Replace(reviewBefore, "eight", "EIGHT", 1)
	waitFor(t, d, "the change rejected on disk", func(*State) bool { b, _ := os.ReadFile(filepath.Join(root, "a.txt")); return string(b) == want })
	waitFor(t, d, "the diff to follow", func(s *State) bool {
		dv := s.shownDiff()
		return dv != nil && dv.computed && dv.reviewing() && len(dv.hunks()) == 1
	})
}

// With the file open, Reject edits its buffer (one undo step) and saves
// it, as it had no unsaved edits.
func TestReviewRejectInOpenBuffer(t *testing.T) {
	t.Parallel()
	d, root, _ := reviewing(t, "a.txt")
	f := d.State().files["a.txt"]
	if f == nil || !f.ready() {
		t.Fatal("a.txt is not open")
	}
	clickText(t, d, "EIGHT", 0, 0, flatte.MouseLeft, 1)
	clickText(t, d, "Reject", 0, 0, flatte.MouseLeft, 1)
	want := strings.Replace(reviewBefore, "two", "TWO", 1)
	if got := f.doc.Text().String() + "\n"; got != want {
		t.Fatalf("buffer %q", got)
	}
	waitFor(t, d, "the buffer saved", func(*State) bool { b, _ := os.ReadFile(filepath.Join(root, "a.txt")); return string(b) == want })
	d.State().viewForFile(f).Undo()
	if !strings.Contains(f.doc.Text().String(), "EIGHT") {
		t.Fatal("the rejection is not one undo step")
	}
}

// Text typed after the diff was read is never replaced by a Reject built
// from the old lines: it refuses and asks to choose again.
func TestReviewRejectKeepsNewerText(t *testing.T) {
	t.Parallel()
	d, _, dv := reviewing(t, "a.txt")
	s := d.State()
	f := s.files["a.txt"]
	clickText(t, d, "EIGHT", 0, 0, flatte.MouseLeft, 1)
	s.viewForFile(f).Insert("typed ")
	s.rejectChanges(dv, false, flatte.Effects[State]{})
	if got := f.doc.Text().String(); !strings.Contains(got, "typed ") || !strings.Contains(got, "EIGHT") {
		t.Fatalf("the newer text was replaced: %q", got)
	}
	if !strings.Contains(s.notice, "changed meanwhile") {
		t.Fatalf("notice %q", s.notice)
	}
}

// Accepted marks go with their session: forgotten, ended empty, or its
// worktree cleaned up.
func TestReviewAcceptedMarksGoWithTheSession(t *testing.T) {
	t.Parallel()
	d, _, _ := reviewing(t)
	s := d.State()
	clickText(t, d, "Accept All", 0, 0, flatte.MouseLeft, 1)
	s.agents.accepted["gone\x00b.txt"] = map[string]bool{"x": true}
	s.agents.accepted["b\x00c.txt"] = map[string]bool{"x": true}
	s.agents.sessions["b"] = &agent.Session{ID: "b", State: agent.Working, Reported: true}
	s.forgetAcceptedOf("") // sessions that are gone
	if _, ok := s.agents.accepted["gone\x00b.txt"]; ok || len(s.agents.accepted) != 2 {
		t.Fatalf("after pruning: %v", s.agents.accepted)
	}
	d.Send(flatte.MenuEvent{ID: actForget + actSep + "b"})
	if _, ok := s.agents.accepted["b\x00c.txt"]; ok {
		t.Fatalf("a forgotten session's marks stay: %v", s.agents.accepted)
	}
	s.forgetAcceptedOf("a") // its review is over
	if len(s.agents.accepted) != 0 {
		t.Fatalf("left %v", s.agents.accepted)
	}
}

// Accept marks the picked change reviewed (a check in the gutter, the
// count); Accept All takes the rest; nothing on disk changes.
func TestReviewAccept(t *testing.T) {
	t.Parallel()
	d, root, dv := reviewing(t)
	clickText(t, d, "EIGHT", 0, 0, flatte.MouseLeft, 1)
	clickText(t, d, "Accept", 0, 0, flatte.MouseLeft, 1)
	frame := frameText(d.Frame())
	if dv.pickCount() != 0 || !strings.Contains(frame, "1 of 2 accepted") || !strings.Contains(frame, "✓") {
		t.Fatalf("after Accept:\n%s", frame)
	}
	clickText(t, d, "Accept All", 0, 0, flatte.MouseLeft, 1)
	if !strings.Contains(frameText(d.Frame()), "2 of 2 accepted") {
		t.Fatalf("after Accept All:\n%s", frameText(d.Frame()))
	}
	if got := readFile(t, root, "a.txt"); !strings.Contains(got, "TWO") || !strings.Contains(got, "EIGHT") {
		t.Fatalf("accepting changed the file: %q", got)
	}
}

// Reject All asks first, then puts the file back as it was.
func TestReviewRejectAll(t *testing.T) {
	t.Parallel()
	d, root, _ := reviewing(t)
	clickText(t, d, "Reject All", 0, 0, flatte.MouseLeft, 1)
	d.Answer(flatte.DialogResult{Button: 0})
	waitFor(t, d, "the file put back", func(*State) bool { b, _ := os.ReadFile(filepath.Join(root, "a.txt")); return string(b) == reviewBefore })
}

// Comment types the picked change's place and the comment into the
// session's terminal, without Enter.
func TestReviewComment(t *testing.T) {
	t.Parallel()
	d, _, _ := reviewing(t)
	s := d.State()
	tm, q := withTerminal(t, d)
	tm.id = 7
	s.agents.sessions["a"].Terminal = "7"
	s.activatePane(0)
	s.focus.Select(int(PaneEditor))
	d.Frame()
	clickText(t, d, "EIGHT", 0, 0, flatte.MouseLeft, 1)
	clickText(t, d, "Comment…", 0, 0, flatte.MouseLeft, 1)
	if !s.prompt.open || s.prompt.comment == nil {
		t.Fatal("no comment prompt")
	}
	typeText(d, "use a constant")
	d.Send(key(flatte.KeyEnter))
	if got := readQueue(q, "constant "); got != "@a.txt#L8 — use a constant " {
		t.Fatalf("typed %q", got)
	}
}

// A finished session's worktree is offered for removal; git's refusal
// keeps uncommitted work, and once committed the folder goes, its branch
// staying.
func TestCleanUpWorktree(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n", ".gitignore": ".env\n"}, nil)
	tree, branch, err := vcs.NewWorktree(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root)
	d.Resize(160, 50)
	s := d.State()
	s.agents.sessions["w"] = &agent.Session{ID: "w", State: agent.Done, Cwd: tree}
	d.Send(flatte.MenuEvent{ID: actReviewAgent + actSep + "w\x00" + tree})
	waitFor(t, d, "the worktree's changes", func(s *State) bool { cl := s.shownChanges(); return cl != nil && cl.loaded })
	clickText(t, d, "Clean Up Worktree", 0, 0, flatte.MouseLeft, 1)
	waitFor(t, d, "the refusal", func(s *State) bool { return strings.Contains(s.notice, "uncommitted changes") })
	if _, err := os.Stat(filepath.Join(tree, "b.txt")); err != nil {
		t.Fatal("uncommitted work lost")
	}
	git := exec.Command("git", "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-am", "x")
	git.Dir = tree
	if out, err := exec.Command("git", "-C", tree, "add", ".").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if out, err := git.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(tree, ".env"), []byte("SECRET\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clickText(t, d, "Clean Up Worktree", 0, 0, flatte.MouseLeft, 1)
	waitFor(t, d, "the question", func(*State) bool { return quitAlert(t, d) != nil })
	if a := quitAlert(t, d); !strings.Contains(a.Message, "git ignores them:\n.env") || !strings.Contains(a.Message, branch) {
		t.Fatalf("the ignored file is not named: %q", a.Message)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	waitFor(t, d, "the worktree removed", func(s *State) bool { return strings.Contains(s.notice, "Removed the worktree") })
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Fatalf("worktree still there: %v", err)
	}
	if !strings.Contains(s.notice, branch+" kept") || s.shownChanges() != nil {
		t.Fatalf("notice %q, list still shown: %v", s.notice, s.shownChanges() != nil)
	}
}

// agentReviewSnapshot is the design snapshot's review: one change
// accepted, the other picked.
func agentReviewSnapshot(t *testing.T) *State {
	t.Helper()
	d, _, _ := reviewing(t)
	clickText(t, d, "EIGHT", 0, 0, flatte.MouseLeft, 1)
	clickText(t, d, "Accept", 0, 0, flatte.MouseLeft, 1)
	clickText(t, d, "TWO", 0, 0, flatte.MouseLeft, 1)
	return d.State()
}

// A clean tab never hides what the disk has: an agent's newer edit shows in
// the review by itself, and is not accepted by an Accept All made before it
// showed. Unsaved edits show, and are said to be unsaved.
func TestReviewShowsTheDiskOverACleanTab(t *testing.T) {
	t.Parallel()
	d, root, dv := reviewing(t, "a.txt")
	s := d.State()
	p := filepath.Join(root, "a.txt")
	agentWrites := func(old, text string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(strings.Replace(readFile(t, root, "a.txt"), old, text, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	agentWrites("five", "FIVE")
	clickText(t, d, "Accept All", 0, 0, flatte.MouseLeft, 1) // before Penne looked
	tick(d)
	waitFor(t, d, "the newer edit", func(*State) bool { return dv.computed && len(dv.hunks()) == 3 })
	if text := frameText(d.Frame()); !strings.Contains(text, "FIVE") || !strings.Contains(text, "2 of 3 accepted") || strings.Contains(text, "(unsaved)") {
		t.Fatalf("the review:\n%s", text)
	}
	// Reject works on the disk's text; the clean tab's older one is not written back.
	clickText(t, d, "FIVE", 0, 0, flatte.MouseLeft, 1)
	clickText(t, d, "Reject", 0, 0, flatte.MouseLeft, 1)
	waitFor(t, d, "the edit taken out", func(*State) bool { return !strings.Contains(readFile(t, root, "a.txt"), "FIVE") })
	if got := readFile(t, root, "a.txt"); !strings.Contains(got, "TWO") || !strings.Contains(got, "EIGHT") {
		t.Fatalf("a.txt = %q", got)
	}
	agentWrites("ten", "TEN") // opened afresh with the tab still behind
	d.Send(flatte.MenuEvent{ID: actReviewAgent + actSep + "a\x00" + root})
	d.Settle()
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the review again", func(s *State) bool {
		dv = s.shownDiff()
		return dv != nil && dv.computed && strings.Contains(frameText(d.Frame()), "TEN")
	})
	// Unsaved edits are shown as such.
	s.viewForFile(s.files["a.txt"]).Insert("typed ")
	d.Send(key(flatte.KeyHome)) // the diff follows each event
	waitFor(t, d, "the unsaved text", func(*State) bool { return dv.computed && dv.from != nil })
	if text := frameText(d.Frame()); !strings.Contains(text, "typed ") || !strings.Contains(text, "(unsaved)") {
		t.Fatalf("unsaved edits:\n%s", text)
	}
}

// reviewingFile opens session a's review of path in root's working tree.
func reviewingFile(t *testing.T, root, path string, options ...testOption) *flatest.Driver[State] {
	t.Helper()
	d := launch(t, root, options...)
	d.Resize(160, 50)
	d.State().agents.sessions["a"] = &agent.Session{ID: "a", State: agent.Working, Reported: true, Files: []string{filepath.Join(root, path)}, Cwd: root, Goal: "Shout"}
	keepBefore(t, d.State(), root, path, reviewBefore)
	openReview(t, d, root)
	return d
}

// openReview opens the first file of session a's changes in root.
func openReview(t *testing.T, d *flatest.Driver[State], root string) *diffView {
	t.Helper()
	d.Send(flatte.MenuEvent{ID: actReviewAgent + actSep + "a\x00" + root})
	waitFor(t, d, "the session's changes", func(s *State) bool { cl := s.shownChanges(); return cl != nil && cl.loaded && len(cl.rows) == 1 })
	d.Settle()
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the review diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed && dv.reviewing() })
	d.Frame()
	return d.State().shownDiff()
}

// Rejecting a deletion writes the file back as git has it, its permissions
// too, unless a file is there again.
func TestReviewRejectsADeletion(t *testing.T) {
	t.Parallel()
	for _, again := range []bool{false, true} {
		root := gitWorkspace(t, map[string]string{"run.sh": reviewBefore, "b.txt": "b\n"}, nil)
		p := filepath.Join(root, "run.sh")
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatal(err)
		}
		gitIn(t, root, "commit", "-qam", "executable")
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
		d := reviewingFile(t, root, "run.sh")
		clickText(t, d, "Reject All", 0, 0, flatte.MouseLeft, 1)
		if again { // while the question is up
			if err := os.WriteFile(p, []byte("newer\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		d.Answer(flatte.DialogResult{Button: 0})
		if again {
			waitFor(t, d, "the refusal", func(s *State) bool { return strings.Contains(s.notice, "Could not reject") })
			if got := readFile(t, root, "run.sh"); got != "newer\n" {
				t.Fatalf("written over a file made again: %q", got)
			}
			continue
		}
		waitFor(t, d, "the file back", func(*State) bool { _, err := os.Stat(p); return err == nil })
		fi, err := os.Stat(p)
		if err != nil || readFile(t, root, "run.sh") != reviewBefore || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o755 {
			t.Fatalf("run.sh = %q, %v %v", readFile(t, root, "run.sh"), fi, err)
		}
	}
}

// Accepting one of two changes alike accepts that one, wherever lines
// around it move.
func TestReviewAcceptedIsPerChange(t *testing.T) {
	t.Parallel()
	before := []string{"a", "x", "b", "c", "x", "d"}
	view := func(work ...string) *diffView {
		return &diffView{path: "a", review: "a", computed: true, base: vcs.Base{Lines: before}, work: work, ops: diff.Lines(before, work)}
	}
	s := &State{}
	dv := view("a", "y", "b", "c", "y", "d")
	hs := dv.hunks()
	_, bs := opLines(dv.ops[hs[1].from:hs[1].to])
	dv.pickB = map[int]bool{bs[0]: true}
	s.acceptChanges(dv, false)
	accepted := func(dv *diffView) (out []bool) {
		for _, h := range dv.hunks() {
			out = append(out, s.reviewAccepted(dv)[dv.hunkKey(h)])
		}
		return out
	}
	if got := accepted(dv); !slices.Equal(got, []bool{false, true}) {
		t.Fatalf("accepted %v", got)
	}
	if got := accepted(view("new", "a", "y", "b", "c", "y", "d")); !slices.Equal(got, []bool{false, false, true}) {
		t.Fatalf("after a line above: accepted %v", got)
	}
	if got := accepted(view("a", "y", "b", "c", "y", "more", "d")); !slices.Equal(got, []bool{false, false}) {
		t.Fatalf("a change that changed: accepted %v", got)
	}
}
