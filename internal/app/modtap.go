package app

import (
	"time"

	"github.com/lunguini/flatte"
)

// doubleTapInterval is how quickly a modifier tapped alone must be tapped
// again to be a double tap (⇧⇧), and how briefly it is held to be a tap:
// IntelliJ's feel.
const doubleTapInterval = 300 * time.Millisecond

// modifierTaps follows a window's modifiers toward a double tap: held is
// what is held now, down the modifier pressed alone and when, first the
// tap before it and when it ended. Any key or click between clears it.
type modifierTaps struct {
	held, down, first flatte.Mod
	downAt, firstAt   time.Time
}

// modifierTap follows ev toward a double tap of one modifier alone and
// runs the command bound to it (s.tapped). Only a window reports
// modifiers alone, so a terminal never gets here.
func (s *State) modifierTap(ev flatte.ModifiersEvent, fx flatte.Effects[State]) {
	if ev.Window != "" {
		return
	}
	t := &s.taps
	now := s.deps.now()
	prev := t.held
	t.held = ev.Mod
	switch {
	case prev == 0 && single(ev.Mod):
		if t.first != ev.Mod || now.Sub(t.firstAt) > doubleTapInterval {
			t.first = 0
		}
		t.down, t.downAt = ev.Mod, now
	case ev.Mod == 0 && t.down != 0 && prev == t.down && now.Sub(t.downAt) <= doubleTapInterval:
		if t.first == t.down {
			mod := t.down
			*t = modifierTaps{}
			s.tapped(mod, fx)
			return
		}
		t.first, t.firstAt, t.down = t.down, now, 0
	default: // another modifier with it, or held too long
		*t = modifierTaps{held: ev.Mod}
	}
}

// single reports exactly one modifier.
func single(m flatte.Mod) bool { return m != 0 && m&(m-1) == 0 }

// tapped runs the command bound to a double tap of mod where focus is.
// As in IntelliJ with the terminal overriding the IDE's shortcuts, a
// focused terminal keeps it (its program owns the keyboard there; ⌘P
// still opens the launcher). A shortcut being recorded takes it.
func (s *State) tapped(mod flatte.Mod, fx flatte.Effects[State]) {
	b := tapBinding(mod)
	if s.settings.recording != "" && s.settingsShown() {
		s.recordTap(b, fx)
		return
	}
	if s.chordWait.on || s.focused() == PaneTerminal {
		return
	}
	q, ok := s.tapIn(s.focused(), b)
	if !ok {
		return
	}
	if q.id == mGoToFile && s.activeOverlay() == overlayQuick {
		s.closeQuick() // ⇧⇧ again puts the launcher away
		return
	}
	s.menu(q.id, fx)
}

// tapIn is the first double tap, of a command that can run with pane
// focused, that is b.
func (s *State) tapIn(pane Pane, b keyBinding) (commandSequence, bool) {
	if s.settings.keys == nil {
		s.resolveKeys()
	}
	return bindingIn(s.settings.taps, pane, b.eq)
}

// tapChord is how a double tap bound to id shows in a window ("⇧⇧"); ""
// in a terminal, which cannot report one, or when id has none.
func (s *State) tapChord(id string) string {
	if s.line == 0 {
		return ""
	}
	for _, b := range s.bindings(id) {
		if b.tap() {
			return b.label()
		}
	}
	return ""
}
