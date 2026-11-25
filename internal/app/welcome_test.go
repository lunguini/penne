package app

import (
	"testing"

	"github.com/lunguini/flatte/flatui/layout"
)

func TestWelcomeActionsFitNarrowPaneWidths(t *testing.T) {
	s := New(fixture)
	for _, width := range []int{0, 30, 39, 55, 78, 100} {
		s.editorBody.W = width
		frameWidth := width
		if frameWidth <= 0 {
			frameWidth = 100
		}
		_, rects := layout.SolveAndCompose(s.welcome(true), frameWidth, 30)
		ids := []string{mGoToFile, mOpen, mOpenFolder, mToggleTerm}
		rows := map[int]bool{}
		for _, id := range ids {
			r, ok := rects[welcomePrefix+id]
			if !ok {
				t.Fatalf("width %d: missing %q", width, id)
			}
			if r.X < 0 || r.X+r.W > frameWidth {
				t.Errorf("width %d: %q is clipped: %+v", width, id, r)
			}
			rows[r.Y] = true
		}
		want := 1
		if width <= 0 || width < welcomePairCols {
			want = 4
		} else if width < welcomeRowCols {
			want = 2
		}
		if len(rows) != want {
			t.Errorf("width %d: actions occupy %d rows, want %d", width, len(rows), want)
		}
	}
}

func TestSplitWelcomeUsesEachPaneWidth(t *testing.T) {
	s := New(fixture)
	s.paneBodies = map[int]layout.Rect{0: {W: 30}, 1: {W: 100}}
	for i, tc := range map[int]struct{ width, rows int }{0: {30, 4}, 1: {100, 1}} {
		pane := s.viewState(i, editorView{})
		_, rects := layout.SolveAndCompose(pane.welcome(true), tc.width, 30)
		rows := map[int]bool{}
		for _, id := range []string{mGoToFile, mOpen, mOpenFolder, mToggleTerm} {
			rows[rects[welcomePrefix+id].Y] = true
		}
		if len(rows) != tc.rows {
			t.Errorf("pane %d width %d: actions occupy %d rows, want %d", i, pane.editorBody.W, len(rows), tc.rows)
		}
	}
}

func TestUnmeasuredSplitWelcomeUsesSafeWidth(t *testing.T) {
	s := New(fixture)
	s.editorBody.W = 100
	pane := s.viewState(0, editorView{})
	if pane.editorBody.W != 0 {
		t.Fatalf("unmeasured pane inherited width %d", pane.editorBody.W)
	}
	_, rects := layout.SolveAndCompose(pane.welcome(true), 100, 30)
	rows := map[int]bool{}
	for _, id := range []string{mGoToFile, mOpen, mOpenFolder, mToggleTerm} {
		rows[rects[welcomePrefix+id].Y] = true
	}
	if len(rows) != 4 {
		t.Fatalf("unmeasured pane actions occupy %d rows, want the safe column", len(rows))
	}
}
