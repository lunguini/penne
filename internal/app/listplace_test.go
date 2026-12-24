package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
)

func TestBackReturnsToTheListACommitWasOpenedFrom(t *testing.T) {
	t.Parallel()
	d := withFile(t)
	s := d.State()
	fx := flatte.Effects[State]{}
	back := func() { d.Send(flatte.MenuEvent{ID: mGoBack}); d.Settle() }
	d.Send(flatte.MenuEvent{ID: mFileHistory})
	d.Settle()
	list := s.currentFile().path
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.shownDiff() == nil {
		t.Fatalf("no commit opened: %q", s.currentFile().path)
	}
	commit := s.currentFile().path
	back()
	if got := s.currentFile().path; got != list {
		t.Fatalf("Back shows %q, want the history", got)
	}
	d.Send(flatte.MenuEvent{ID: mGoForward})
	d.Settle()
	if got := s.currentFile().path; got != commit {
		t.Fatalf("Forward shows %q, want the commit", got)
	}
	back()
	back()
	if got := s.currentFile().path; got != "a.txt" {
		t.Fatalf("Back again shows %q, want a.txt", got)
	}
	// Closed since, the list opens again.
	d.Send(flatte.MenuEvent{ID: mGoForward})
	d.Settle()
	d.Send(flatte.MenuEvent{ID: mGoForward})
	d.Settle()
	s.closeTab(list, fx)
	d.Settle()
	back()
	if hl := s.shownHistory(); hl == nil || len(hl.commits) == 0 {
		t.Fatalf("Back to a closed list shows %q", s.currentFile().path)
	}
}

func TestBackReturnsToTheChangesList(t *testing.T) {
	t.Parallel()
	d, _ := overTerminal(t)
	s := d.State()
	openAll(t, d, "a.txt")
	d.Send(flatte.MenuEvent{ID: mChangedFiles})
	d.Settle()
	list := s.currentFile().path
	cl := s.shownChanges()
	if cl == nil || len(cl.rows) != 1 {
		t.Fatalf("changes: %+v", cl)
	}
	s.openChange(cl, 0, flatte.Effects[State]{})
	d.Settle()
	d.Send(flatte.MenuEvent{ID: mRecentLocations}) // the list has a name there
	if text := frameText(d.Frame()); strings.Contains(text, "\x00") || !strings.Contains(text, "Changes") {
		t.Fatalf("recent locations:\n%s", text)
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.MenuEvent{ID: mGoBack})
	d.Settle()
	if got := s.currentFile().path; got != list {
		t.Fatalf("Back shows %q, want the list", got)
	}
}
