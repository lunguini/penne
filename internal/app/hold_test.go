package app

import (
	"testing"

	"github.com/lunguini/flatte"
)

func TestPointerHold(t *testing.T) {
	t.Parallel()
	var h pointerHold
	press := flatte.MouseEvent{
		HasPrecise: true,
		PreciseX:   10.25,
		PreciseY:   5.5,
	}
	h.press(press, 2)
	if !h.held || h.moved || h.originX != 10.25 || h.originY != 5.5 {
		t.Fatalf("press: %+v", h)
	}
	if h.move(flatte.MouseEvent{HasPrecise: true, PreciseX: 11.25, PreciseY: 5.5}) {
		t.Fatal("a one-cell move crossed the threshold")
	}
	if !h.move(flatte.MouseEvent{HasPrecise: true, PreciseX: 10.25, PreciseY: 7.5}) {
		t.Fatal("a move at the threshold did not start the drag")
	}
	if !h.move(flatte.MouseEvent{HasPrecise: true, PreciseX: 10.25, PreciseY: 5.5}) {
		t.Fatal("the drag stopped after crossing the threshold")
	}
	if !h.release() || h.held || h.moved {
		t.Fatalf("release: %+v", h)
	}
	if h.release() {
		t.Fatal("an idle release reported a drag")
	}
	h.press(press, 2)
	if h.release() || h.held || h.moved {
		t.Fatalf("click release: %+v", h)
	}
}
