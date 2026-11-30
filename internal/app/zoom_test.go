package app

import (
	"testing"

	"github.com/lunguini/flatte"
)

// ⌘= and ⌘- step the code text by a point and ⌘0 sets it back, as the
// Settings page's code size would; the terminal follows unless it has a
// size of its own.
func TestZoomStepsTheCodeText(t *testing.T) {
	t.Parallel()
	d := openText(t, "package main\n")
	s := d.State()
	base := codeSize.shown(s.settings.cfg.Appearance)
	d.Send(cmdKey('='))
	d.Send(cmdKey('+', flatte.ModShift)) // ⌘+ is ⇧⌘= on a US keyboard
	d.Settle()
	if got := codeSize.shown(s.settings.cfg.Appearance); got != base+2 {
		t.Fatalf("after two zoom-ins code is %vpt, want %vpt", got, base+2)
	}
	d.Send(cmdKey('-'))
	d.Settle()
	if got := codeSize.shown(s.settings.cfg.Appearance); got != base+1 {
		t.Fatalf("after zoom-out code is %vpt, want %vpt", got, base+1)
	}
	d.Send(cmdKey('0'))
	d.Settle()
	if a := s.settings.cfg.Appearance; a.CodeFontSize != 0 || codeSize.shown(a) != base {
		t.Fatalf("⌘0 left code at %vpt (set %v)", codeSize.shown(a), a.CodeFontSize)
	}
	for _, id := range []string{mZoomIn, mZoomOut, mZoomReset} {
		if s.chord(id) == "" {
			t.Errorf("%s has no shortcut", id)
		}
	}
}
