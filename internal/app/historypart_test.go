package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
)

// A commit opened from the history of some lines shows what it did to those,
// wherever they were then; the rest is a press away.
func TestHistoryOfLinesShowsThoseLines(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": numbered(200, nil)}, nil)
	writeTestFile(t, root, "a.txt", numbered(200, map[int]string{5: "five", 100: "a hundred", 180: "late"}))
	gitIn(t, root, "commit", "-qam", "three places")
	writeTestFile(t, root, "a.txt", "new\nnew\nnew\n"+numbered(200, map[int]string{5: "five", 100: "a hundred", 180: "late"}))
	gitIn(t, root, "commit", "-qam", "on top")
	d := openWorkspace(t, root, 140)
	s := d.State()
	openAll(t, d, "a.txt")
	doc := s.currentFile().doc
	doc.SetCursor(buffer.Pos{Line: 101}, false)
	doc.SetCursor(buffer.Pos{Line: 103, Col: 3}, true)
	d.Send(flatte.MenuEvent{ID: mSelectionHistory})
	waitFor(t, d, "the history", func(s *State) bool { hl := s.shownHistory(); return hl != nil && !hl.loading })
	if n := len(s.shownHistory().commits); n != 2 {
		t.Fatalf("%d commits", n)
	}
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed && dv.pending == nil })
	text := frameText(d.Frame())
	for _, want := range []string{"a hundred", "1 change above", "1 change below"} {
		if !strings.Contains(text, want) {
			t.Fatalf("no %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "five") {
		t.Fatalf("the whole file:\n%s", text)
	}
	x, y := textAt(t, d, "1 change below")
	d.Send(click(x, y))
	d.Settle()
	if dv := s.shownDiff(); dv.part != nil || !strings.Contains(frameText(d.Frame()), "a hundred") {
		t.Fatalf("the press lost the place:\n%s", frameText(d.Frame()))
	}

	// A step to a change outside the lines shows it.
	d.Send(flatte.MenuEvent{ID: mGoBack})
	d.Settle()
	hl := s.histories[historyKey("a.txt", 102, 104)]
	s.openHistoryRow(hl, 0, flatte.Effects[State]{})
	d.Settle()
	d.Send(f7)
	d.Send(f7)
	d.Settle()
	if text := frameText(d.Frame()); !strings.Contains(text, "late") {
		t.Fatalf("F7 went nowhere (%q):\n%s", s.notice, text)
	}
}
