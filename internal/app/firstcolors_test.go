package app

import (
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
)

// A long file is seen first where it is opened at, or where it was left: its
// colours are there with its text, not a pass or two later.
func TestFileShowsWithItsColours(t *testing.T) {
	t.Parallel()
	const line = 7002 // a statement in genLines' functions
	root := restoreRoot(t, map[string]string{"big.go": genLines(10_000)})
	state := stateAt(withState(t))
	for _, c := range []struct {
		name string
		open func(*flatest.Driver[State], flatte.Effects[State])
	}{
		{"opened at a line", func(d *flatest.Driver[State], fx flatte.Effects[State]) {
			d.State().openAt(place{path: "big.go", line: line + 1, col: 1}, fx)
		}},
		{"after a restart", nil}, // where the first left it
	} {
		var fx flatte.Effects[State]
		a := App(testState(t, root, state))
		start := a.Init
		a.Init = func(s *State, e flatte.Effects[State]) { fx = e; start(s, e) }
		spans := -1
		look := func() {
			if f := a.State.currentFile(); spans < 0 && f.path == "big.go" && f.ready() {
				spans = len(f.colors.Line(line))
			}
		}
		a.Tracer = flatte.UpdateTracer(func(string) { look() }) // before each update: the first after it loaded
		d := flatest.Start(a, 120)
		if c.open != nil {
			d.Settle()
			c.open(d, fx)
		}
		d.Settle()
		look()
		if f := d.State().currentFile(); f.path != "big.go" || f.doc.Cursor() != (buffer.Pos{Line: line}) {
			t.Fatalf("%s: %q at %v", c.name, f.path, f.doc.Cursor())
		}
		if spans <= 0 {
			t.Errorf("%s: shown plain first", c.name)
		}
		d.Advance(autosaveEvery) // what a restart restores
		d.Close()
	}
}
