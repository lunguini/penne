package app

import (
	"math"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// windowScene is s as a window 140 columns wide and 40 lines tall draws it.
func windowScene(s *State) layout.Scene {
	m, th := windowMetrics, theme.Default()
	m.Step, m.Sizes = th.Space[1], th.Size
	return layout.LayoutScene(View(s, flatte.RenderContext{Width: 140, Height: 40, Graphical: true}).Root, 140*m.Column, 40*m.Line, m)
}

// textAtX is where the text starting with prefix starts, in any case.
func textAtX(t *testing.T, sc layout.Scene, prefix string) float64 {
	t.Helper()
	for _, op := range sc.Ops {
		if x, ok := op.(layout.TextOp); ok && strings.HasPrefix(strings.ToLower(opText(x)), strings.ToLower(prefix)) {
			return x.Rect.X
		}
	}
	t.Fatalf("no text %q", prefix)
	return 0
}

func opText(op layout.TextOp) string {
	if len(op.Runs) == 0 {
		return op.Text
	}
	var b strings.Builder
	for _, r := range op.Runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

// A page's title, its captions and what its cards say start at one edge.
func TestPagesStartTheirTextAtOneEdge(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mSettings})
	d.Settle()
	line := func(page string, sc layout.Scene, texts ...string) {
		t.Helper()
		want := textAtX(t, sc, texts[0])
		for _, text := range texts[1:] {
			if x := textAtX(t, sc, text); math.Abs(x-want) > .5 {
				t.Errorf("%s: %q starts at %v, %q at %v", page, text, x, texts[0], want)
			}
		}
	}
	s.settings.group = "terminal"
	sc := windowScene(s)
	for _, op := range sc.Ops {
		if x, ok := op.(layout.TextOp); ok && x.Style.Role == layout.TextPageTitle {
			if want := textAtX(t, sc, "Shell"); math.Abs(x.Rect.X-want) > .5 {
				t.Errorf("settings: the title starts at %v, the cards' text at %v", x.Rect.X, want)
			}
		}
	}
	d.Send(flatte.MenuEvent{ID: mShowWelcome})
	d.Settle()
	line("welcome", windowScene(s), "Which keys", "Welcome to", "Open a project", "Start", "Recent workspaces", "Set up")
}
