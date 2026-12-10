package app

import (
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/penne/internal/term"
)

// A terminal with this much scrollback or less reflows at once when its
// size changes; a larger one when the size has held for reflowSettle, as
// reflowing all of it takes long enough (tens of milliseconds for ten
// thousand lines) to stutter a window's edge being dragged.
const (
	reflowNowBelow = 2000
	reflowSettle   = 80 * time.Millisecond
)

// resize gives the terminal its new size: its screen reflowed, its program
// told (SIGWINCH).
func (tm *terminal) resize(cols, rows int) {
	tm.resizeScreen(cols, rows)
	if tm.proc != nil {
		_ = tm.proc.Resize(cols, rows) // fails only once the program has gone
	}
}

// reflowLater (re)starts the wait for the size to settle, after which the
// terminals waiting for a size take it.
func (s *State) reflowLater(fx flatte.Effects[State]) {
	t := &s.terms
	t.reflowDue = false
	t.reflow.start(fx, "term.reflow", reflowSettle, "", func(s *State) {
		for _, tm := range s.terms.list {
			if r := tm.pending; r.W > 0 {
				tm.pending = layout.Rect{}
				tm.resize(r.W, r.H)
			}
		}
		s.refreshTerminalHover()
		s.refindResized(fx)
	})
}

func (tm *terminal) resizeScreen(cols, rows int) {
	top := tm.screen.At(tm.back, 0, 0)
	sel, anchor := tm.sel, tm.anchor
	track := []term.Pos{top, sel.From, sel.To, anchor, tm.pick}
	follow := tm.find.open && !tm.find.searching && len(tm.find.matches) <= maxFollowedMatches
	if follow {
		for _, m := range tm.find.matches {
			track = append(track, m.From, m.To)
		}
	}
	positions := tm.screen.Resize(cols, rows, track...)

	mapPos := positions.Map
	if !sel.Empty() {
		from, fromOK := mapPos(sel.From)
		to, toOK := mapPos(sel.To)
		if fromOK && toOK && tm.screen.HasLine(from) && tm.screen.HasLine(to) {
			tm.sel = term.Span{From: from, To: to}
		} else {
			tm.sel = term.Span{}
		}
	}
	if mapped, ok := mapPos(anchor); ok {
		tm.anchor = mapped
	}
	if mapped, ok := mapPos(tm.pick); ok && tm.picked {
		tm.pick = mapped
	}
	if follow && tm.find.follow(mapPos) {
		return
	}
	if tm.find.open {
		tm.find.reflows++ // its matches are searched again (refindResized)
	}
	if tm.back > 0 {
		if mapped, ok := mapPos(top); ok {
			tm.back = min(max(tm.screen.At(0, 0, 0).Line-mapped.Line, 0), tm.screen.Scrollback())
		} else {
			tm.back = tm.screen.Scrollback()
		}
	}
}
