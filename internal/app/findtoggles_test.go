package app

import (
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// The find bar's option toggles are the kit's toggle buttons: in a window
// control-sized squares, selected while on, with their tooltips and the
// focus look; in a terminal their labels, which a click flips.
func TestFindTogglesAreToggleButtons(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(cmdKey('f'))
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'r', Mod: flatte.ModAlt | flatte.ModSuper})
	d.Send(key(flatte.KeyTab)) // Aa
	if !s.find.opts.Regex || s.find.focusedControl() != idFindCase {
		t.Fatalf("regex %v, focus %q", s.find.opts.Regex, s.find.focusedControl())
	}

	m := windowMetrics
	sc := layout.LayoutScene(View(s, flatte.RenderContext{Width: 140, Height: 40, Graphical: true}).Root, 140*m.Column, 40*m.Line, m)
	selected := map[string]bool{}
	controls := map[string]layout.ControlOp{}
	for _, op := range sc.Ops {
		switch op := op.(type) {
		case layout.BoxOp:
			selected[op.ID] = op.Box.Fill == layout.FillInset // on: pressed in
		case layout.ControlOp:
			controls[op.ID] = op
		}
	}
	for id, want := range map[string]struct {
		on, focused bool
		tip         string
	}{
		idFindCase:  {false, true, "Match case"},
		idFindRegex: {true, false, "Regular expression"},
		idFindWord:  {false, false, "Whole words"},
	} {
		r := sc.Rects[id]
		if side := theme.Default().Size.Control; r.W != side || r.H != side {
			t.Errorf("%s is %vx%v, want a %vpt square (the control size)", id, r.W, r.H, side)
		}
		if selected[id] != want.on {
			t.Errorf("%s inset %v, want %v", id, selected[id], want.on)
		}
		if c := controls[id]; c.Focused != want.focused || !c.Plain {
			t.Errorf("%s control %+v, want focused %v", id, c, want.focused)
		}
		if tip := sc.TooltipAt(r.X+r.W/2, r.Y+r.H/2); tip != want.tip {
			t.Errorf("%s tooltip %q, want %q", id, tip, want.tip)
		}
	}

	x, y := textAt(t, d, "Aa")
	d.Send(click(x, y))
	x, y = textAt(t, d, ".*")
	d.Send(click(x, y))
	if !s.find.opts.Case || s.find.opts.Regex {
		t.Fatalf("terminal clicks: case %v regex %v, want case on and regex off", s.find.opts.Case, s.find.opts.Regex)
	}
}
