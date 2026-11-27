package app

import (
	"math"

	"github.com/lunguini/flatte"
)

// Drags that move tabs, tools, or pane bounds start after two cells.
const moveDragThreshold = 2

// pointerHold is a button held down over something that can be dragged:
// where it went down and whether it has since moved far enough to be a
// drag (threshold, in cells), rather than a click. Each feature keeps what
// it drags (which tab, split, tool) beside it.
type pointerHold struct {
	held, moved      bool
	originX, originY float64
	threshold        float64
}

// press starts a hold at m's point.
func (h *pointerHold) press(m flatte.MouseEvent, threshold float64) {
	x, y := m.Point()
	*h = pointerHold{held: true, originX: x, originY: y, threshold: threshold}
}

// move follows the pointer and reports whether the hold has become a drag.
func (h *pointerHold) move(m flatte.MouseEvent) bool {
	if !h.held {
		return false
	}
	if !h.moved {
		x, y := m.Point()
		if math.Hypot(x-h.originX, y-h.originY) >= h.threshold {
			h.moved = true
		}
	}
	return h.moved
}

// release reports whether the pointer crossed the threshold and clears the hold.
func (h *pointerHold) release() bool {
	moved := h.held && h.moved
	*h = pointerHold{}
	return moved
}
