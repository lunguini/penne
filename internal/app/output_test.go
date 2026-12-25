package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte/flatui/layout"
)

// A frame of the output's tab draws the places the page found when it was
// made, and does not read its lines for them again.
func TestAnOutputFrameDrawsThePagesPlaces(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	v := s.paneView(s.pane)
	p := newOutputPage([]string{"pkg/a.go:12:3: undefined: b", "see pkg/c.go:7", "check 1 passed"}, "/r")
	m := windowMetrics
	links := func() int {
		sc := layout.LayoutScene(s.outputPageAt(v, p), 80*m.Column, 6*m.Line, m)
		seen := map[string]bool{}
		for x := 0.0; x < 80*m.Column; x += m.Column / 2 {
			for _, y := range []float64{m.Line / 2, m.Line * 3 / 2} {
				if id, _ := sc.HitTest(x, y); strings.HasPrefix(id, outputLinkPrefix) {
					seen[id] = true
				}
			}
		}
		return len(seen)
	}
	if n := links(); n != 2 {
		t.Fatalf("%d links drawn, want the two lines' places", n)
	}
	p.lines[0] = "pkg/a/go 12 3 undefined: x" // as long, naming nothing
	if n := links(); n != 2 {
		t.Fatalf("%d links once a line no longer names one: a frame read the line again", n)
	}
}
