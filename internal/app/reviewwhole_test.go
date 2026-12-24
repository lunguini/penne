package app

import (
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
)

// wholeReview is a session's page with both its parts: the brief, and the
// changes grouped by what needs judgement.
func wholeReview(t *testing.T) (*flatest.Driver[State], string) {
	t.Helper()
	d, root := reviewPage(t, reviewFiles, reviewEdits)
	sess := d.State().agents.sessions["a"]
	at := time.Now().Add(time.Hour) // after the files were written
	sess.Asks = []agent.Ask{{Text: briefAsk, At: at}}
	sess.Answer = agent.Answer{Text: briefSaid, At: at}
	sess.Checks = []agent.Check{{Command: "go test ./...", Dir: root, Outcome: agent.OutcomePassed, Began: at, At: at}}
	d.State().agents.clock = at.Add(2 * time.Minute)
	openReviewPage(t, d, root)
	d.Settle()
	d.Frame()
	return d, root
}

func TestWholeReviewPage(t *testing.T) {
	t.Parallel()
	d, _ := wholeReview(t)
	wantIn(t, d, "Move the retry logic", "The retries live in", "go test ./...", "passed", "3 changes left + 4 mechanical", "2 files with only formatting and renames")
	cl := d.State().shownChanges()

	// One selection: up from the first file to the brief's controls, back
	// down to the files, and the fold takes it by mouse.
	d.Send(key(flatte.KeyHome))
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyUp))
	if cl.brief.at != idBriefAnswer {
		t.Fatalf("the brief's selection is at %q", cl.brief.at)
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	if it, ok := cl.selected(); cl.brief.at != "" || !ok || it.path != "b.go" {
		t.Fatalf("back at %q, %+v", cl.brief.at, it)
	}
	d.Send(key(flatte.KeyUp))
	d.Frame()
	clickTarget(t, d, idChangesMechanical)
	if it, _ := cl.selected(); cl.brief.at != "" || !it.fold || !cl.open {
		t.Fatalf("after the fold's click: %q, %+v, open %v", cl.brief.at, it, cl.open)
	}

	// The walk starts from the brief as from the first file, and ends when
	// every change, the mechanical ones too, is accepted.
	d.Send(key(flatte.KeyHome))
	d.Send(key(flatte.KeyUp))
	d.Send(nextKey)
	waitReview(t, d, "b.go")
	for range 7 {
		d.Send(acceptKey)
		waitFor(t, d, "the next change", func(s *State) bool {
			dv := s.shownDiff()
			return dv != nil && dv.computed && dv.pending == nil && dv.next == nil
		})
	}
	if got := d.State().notice; got != "Every change is reviewed" {
		t.Fatalf("notice %q", got)
	}
	if got := d.State().reviewLeft(cl); got != "All reviewed" {
		t.Fatalf("heading %q", got)
	}
}

func wholeReviewSnapshot(t *testing.T) *State {
	d, _ := wholeReview(t)
	if !strings.Contains(frameText(d.Frame()), "go test") {
		t.Fatal("no brief")
	}
	return d.State()
}
