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

// sessionInTree is Penne over a repository where session s1 edited a.txt in
// a worktree on branch agent/ws, at at from the repository's top, its review
// of that file open. later sends it one more report, on F12.
func sessionInTree(t *testing.T, width int, at string) (d *flatest.Driver[State], wt string, later *[]agent.Event) {
	t.Helper()
	root := commitRepo(t, map[string]string{"a.txt": "one\n", ".gitignore": "trees/\n"}, nil)
	wt = filepath.Join(root, at)
	gitIn(t, root, "worktree", "add", "-q", "-b", "agent/ws", wt)
	wt = realPath(wt)
	writeTestFile(t, wt, "a.txt", "one\ntwo\n")
	gitIn(t, wt, "commit", "-qam", "two")
	edit := agent.Event{Name: "PostToolUse", At: time.Unix(2, 0), Payload: map[string]any{
		"hook_event_name": "PostToolUse", "session_id": "s1", "cwd": wt, "tool_name": "Edit",
		"tool_input": map[string]any{"file_path": filepath.Join(wt, "a.txt")},
	}}
	later = &[]agent.Event{}
	app := App(testState(t, root, withReports(t, hookReport("UserPromptSubmit", "s1", "", 1, "cwd", wt, "prompt", "add two"), edit, hookReport("Stop", "s1", "", 3, "cwd", wt))))
	handle := app.Handle
	app.Handle = func(s *State, ev flatte.Event, fx flatte.Effects[State]) {
		if k, ok := ev.(flatte.KeyEvent); ok && k.Key == flatte.KeyF12 {
			for _, e := range *later {
				s.agentReport(e, fx)
			}
			return
		}
		handle(s, ev, fx)
	}
	d = flatest.Start(app, width)
	t.Cleanup(d.Close)
	d.Resize(width, 40)
	d.Settle()
	waitFor(t, d, "the session's place", func(s *State) bool {
		sess := s.agents.sessions["s1"]
		return sess != nil && len(sess.Places) == 1 && sess.Places[0].Repo != ""
	})
	d.Send(flatte.MenuEvent{ID: actReviewAgent + actSep + "s1\x00" + wt})
	waitFor(t, d, "the session's changes", func(s *State) bool { cl := s.shownChanges(); return cl != nil && cl.loaded && len(cl.rows) == 1 })
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the review diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed && dv.reviewing() })
	return d, wt, later
}

func TestRemovedWorktreeSaysSoAndOffersItsBranch(t *testing.T) {
	t.Parallel()
	// Beside the repository, and inside it (where git would find the main
	// working tree above the folder that is gone).
	for _, c := range []struct {
		at    string
		width int
	}{{"../shop-ws", 180}, {"trees/shop-ws", 100}} {
		d, wt, later := sessionInTree(t, c.width, c.at)
		s := d.State()
		if err := os.RemoveAll(wt); err != nil {
			t.Fatal(err)
		}
		d.Advance(checkEvery)
		waitFor(t, d, "the removal", func(s *State) bool { return len(s.removed) == 1 })

		const title = "The worktree shop-ws was removed"
		text := frameText(d.Frame())
		for _, want := range []string{title, "agent/ws has what was committed there.", "Review Branch"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s: the diff lacks %q:\n%s", c.at, want, text)
			}
		}
		for _, not := range []string{"Accept", "Reject", "Deleted"} {
			if strings.Contains(text, not) {
				t.Fatalf("%s: the diff still has %q:\n%s", c.at, not, text)
			}
		}
		if s.shownDiff().reviewing() {
			t.Fatal("its changes can still be judged")
		}

		// A later report finds the session where it was.
		*later = []agent.Event{hookReport("Stop", "s1", "", 4, "cwd", wt)}
		d.Send(key(flatte.KeyF12))
		d.Settle()
		if places := s.agents.sessions["s1"].Places; len(places) != 1 || places[0].Top != wt {
			t.Fatalf("%s: places %+v", c.at, places)
		}
		if c.width > 120 {
			card := frameText(d.Frame())
			if strings.Count(card, "was removed") < 2 || strings.Contains(card, "1 file ") {
				t.Fatalf("%s: the card:\n%s", c.at, card)
			}
		}
		if items := s.reviewItems(s.agents.sessions["s1"]); len(items) != 1 || items[0].Label != "Review Branch agent/ws" {
			t.Fatalf("%s: the card's menu %+v", c.at, items)
		}

		// The Changes page says the same.
		list := s.changes[changesKey(wt, "")]
		if list == nil {
			for _, cl := range s.changes {
				list = cl
			}
		}
		s.openTab(changesTab(list.key()), true, flatte.Effects[State]{})
		d.Send(key(flatte.KeyF12))
		d.Settle()
		if text := frameText(d.Frame()); s.shownChanges() == nil || !strings.Contains(text, title) || strings.Contains(text, "Not in a git") || strings.Contains(text, "file changed") {
			t.Fatalf("%s: the list:\n%s", c.at, text)
		}

		// ↩ (and the button) review the branch.
		d.Send(key(flatte.KeyEnter))
		d.Settle()
		waitFor(t, d, "the branch's review", func(s *State) bool {
			cl := s.shownChanges()
			return cl != nil && cl.branch != nil && cl.loaded && len(cl.rows) == 1
		})
		s.openTab(changesTab(list.key()), true, flatte.Effects[State]{})
		d.Send(key(flatte.KeyF12))
		d.Settle()
		clickTarget(t, d, removedReviewPrefix+wt)
		if cl := s.shownChanges(); cl == nil || cl.branch == nil {
			t.Fatalf("%s: the button did nothing", c.at)
		}
	}
}

// removedWorktreeSnapshot is a session's review after its worktree went.
func removedWorktreeSnapshot(t *testing.T) *State {
	t.Helper()
	d, wt, _ := sessionInTree(t, 120, "../shop-ws")
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	d.Advance(checkEvery)
	waitFor(t, d, "the removal", func(s *State) bool { return len(s.removed) == 1 })
	return d.State()
}

// With the branch gone too there is nothing left to offer.
func TestRemovedWorktreeWithoutItsBranch(t *testing.T) {
	t.Parallel()
	d, wt, _ := sessionInTree(t, 180, "../shop-ws")
	root := d.State().rootAbs()
	gitIn(t, root, "worktree", "remove", "--force", wt)
	gitIn(t, root, "branch", "-q", "-D", "agent/ws")
	d.Advance(checkEvery)
	waitFor(t, d, "the removal", func(s *State) bool {
		_, ok := s.removedBranch(wt)
		return len(s.removed) == 1 && !ok
	})
	if text := frameText(d.Frame()); !strings.Contains(text, "The worktree shop-ws was removed") || strings.Contains(text, "Review Branch") {
		t.Fatalf("frame:\n%s", text)
	}
}
