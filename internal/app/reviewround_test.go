package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
)

// The round fixture: the session has changed four files; none was opened.
var roundFiles = map[string]string{"a.txt": numbered(60, nil), "b.txt": numbered(60, nil), "c.txt": numbered(60, nil), "d.txt": numbered(60, nil)}

func inFirstRound(t *testing.T, options ...testOption) *liveAgent {
	t.Helper()
	a := follow(t, gitWorkspace(t, roundFiles, nil), options...)
	a.start()
	a.report("UserPromptSubmit")
	a.edit("a.txt", numbered(60, map[int]string{5: "FIVE", 30: "THIRTY"}))
	a.edit("c.txt", numbered(60, map[int]string{5: "FIVE", 30: "THIRTY"}))
	a.edit("d.txt", numbered(60, map[int]string{5: "FIVE"}))
	a.report("Stop")
	a.page()
	return a
}

// read waits for the page to have what the session wrote.
func (a *liveAgent) read() *changeList {
	a.t.Helper()
	cl := a.d.State().reviewPageOf("a")
	waitFor(a.t, a.d, "the page read again", func(s *State) bool {
		return !cl.listing && !cl.symbolsReading && cl.reviews != nil && s.notReviewed(cl, false).unread == 0
	})
	return cl
}

func (a *liveAgent) wantLeft(want string) {
	a.t.Helper()
	cl := a.read()
	if got := a.d.State().reviewLeft(cl); got != want {
		a.t.Fatalf("the heading says %q, want %q\n%s", got, want, frameText(a.d.Frame()))
	}
}

// rowsInOrder are the page's files in order, with its groups' titles.
func rowsInOrder(cl *changeList) string {
	var out []string
	for _, it := range cl.items {
		if it.group && it.head != "" {
			out = append(out, it.head+":")
		}
		if it.isFile() {
			out = append(out, strings.TrimSuffix(it.path, ".txt"))
		}
	}
	return strings.Join(out, " ")
}

func TestARequestBeginsARound(t *testing.T) {
	t.Parallel()
	a := inFirstRound(t)
	s := a.d.State()
	a.wantLeft("5 changes left")
	if s.inRound("a") {
		t.Fatal("the first round is no later one")
	}
	a.report("UserPromptSubmit", "prompt", "/compact") // no request of the user's
	if s.inRound("a") {
		t.Fatal("a command began a round")
	}
	a.report("UserPromptSubmit", "prompt", "Louder")
	a.wantLeft("5 changes left")

	// While it works what is new is marked, and each row stays where it is.
	a.edit("d.txt", numbered(60, map[int]string{5: "FIVE", 40: "FORTY"}))
	a.edit("b.txt", numbered(60, map[int]string{9: "NINE"}))
	a.wantLeft("2 new since your last request, 5 left from before")
	cl := s.reviewPageOf("a")
	if got := rowsInOrder(cl); got != "a c d b" {
		t.Fatalf("while it works: %s", got)
	}
	wantIn(t, a.d, "◆ 1 new")
	a.report("Stop")
	a.wantLeft("2 new since your last request, 5 left from before")
	if got := rowsInOrder(cl); got != "New: b d Docs: a c" {
		t.Fatalf("when it is ready: %s\n%s", got, frameText(a.d.Frame()))
	}

	// The walk goes to what is new first, then to what was left.
	a.d.Send(nextKey)
	dv := waitReview(t, a.d, "b.txt")
	dv.clearPicks()
	dv.at = 0
	wantIn(t, a.d, "◆ 1 new since your last request · 0 of 1 accepted")
	dv.pickChange(0)
	for _, k := range []flatte.KeyEvent{acceptKey, nextKey} {
		a.d.Send(k)
		want := map[flatte.KeyEvent]string{acceptKey: "d.txt FORTY", nextKey: "a.txt FIVE"}[k]
		path, line, _ := strings.Cut(want, " ")
		if got := pickedText(waitReview(t, a.d, path)); got != line {
			t.Fatalf("goes to %q, want %q", got, want)
		}
	}
	a.wantLeft("6 changes left") // d.txt was looked at and left

	// The next one: nothing is new again, and rows go back to their order.
	a.report("UserPromptSubmit", "prompt", "Quieter")
	a.wantLeft("6 changes left")
	if got := rowsInOrder(cl); got != "a b c d" {
		t.Fatalf("a new round: %s", got)
	}
}

// With the page closed a round begins from the files as they are, read for
// it; in a review nobody began it does not.
func TestARoundBeginsWithThePageClosed(t *testing.T) {
	t.Parallel()
	a := inFirstRound(t)
	s := a.d.State()
	close := func() {
		for key := range s.changes {
			s.closeTab(changesTab(key), a.fx)
		}
		a.d.Settle()
		if s.reviewPageOf("a") != nil {
			t.Fatal("the page is still there")
		}
	}
	close()
	a.report("UserPromptSubmit", "prompt", "Louder")
	if len(s.changes) != 0 || s.inRound("a") {
		t.Fatal("a review nobody began has a round")
	}
	a.page()
	a.d.Send(nextKey)
	waitReview(t, a.d, "a.txt")
	a.d.Send(acceptKey)
	close()
	a.report("UserPromptSubmit", "prompt", "Louder still")
	waitFor(t, a.d, "the round", func(s *State) bool { return s.inRound("a") && len(s.changes) == 0 })
	a.edit("b.txt", numbered(60, map[int]string{9: "NINE"}))
	a.report("Stop")
	a.page()
	a.wantLeft("1 new since your last request, 4 left from before")
}

// A round goes on after a restart; what was looked at since it began is new
// no more.
func TestARoundOverARestart(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	a := inFirstRound(t, stateAt(state))
	a.report("UserPromptSubmit", "prompt", "Louder")
	a.edit("b.txt", numbered(60, map[int]string{9: "NINE"}))
	a.edit("d.txt", numbered(60, map[int]string{5: "FIVE", 40: "FORTY"}))
	a.report("Stop")
	a.read()
	a.d.State().writeState(a.fx)
	a.d.Settle()
	a.d.Close()
	b := follow(t, a.root, stateAt(state))
	waitFor(t, b.d, "the state", func(s *State) bool { return s.restore.loaded })
	b.page()
	b.wantLeft("2 new since your last request, 5 left from before")
	if got := rowsInOrder(b.d.State().reviewPageOf("a")); got != "New: b d Docs: a c" {
		t.Fatalf("after a restart: %s", got)
	}
}

// A file the agent renamed is no new one, a commit makes nothing new, and a
// file put back takes its changes with it.
func TestARoundFollowsNamesAndCommits(t *testing.T) {
	t.Parallel()
	a := inFirstRound(t)
	a.report("UserPromptSubmit", "prompt", "Move it")
	a.ran("mv", "c.txt", "z.txt")
	a.git("commit", "-qam", "Shout")
	a.report("Stop")
	cl := a.read()
	waitFor(t, a.d, "the new name", func(*State) bool { return cl.rowOf("z.txt") >= 0 })
	a.wantLeft("5 changes left")
	a.edit("z.txt", numbered(60, map[int]string{5: "FIVE", 30: "THIRTY", 50: "FIFTY"}))
	a.wantLeft("1 new since your last request, 5 left from before")
	a.edit("d.txt", roundFiles["d.txt"])
	a.wantLeft("1 new since your last request, 4 left from before")
}

// What was looked at in the round is new no more once the look is over.
func TestALookInARoundCounts(t *testing.T) {
	t.Parallel()
	a := inFirstRound(t)
	s := a.d.State()
	a.report("UserPromptSubmit", "prompt", "Louder")
	a.edit("b.txt", numbered(60, map[int]string{9: "NINE"}))
	a.report("Stop")
	a.read()
	a.d.Send(nextKey)
	dv := waitReview(t, a.d, "b.txt")
	a.d.Send(key(flatte.KeyDown))
	a.wantLeft("1 new since your last request, 5 left from before")
	s.endLook(dv)
	a.wantLeft("6 changes left")
}
