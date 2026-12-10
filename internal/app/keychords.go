package app

import (
	"errors"
	"strings"
	"time"

	"github.com/lunguini/flatte"
)

// keyBinding is one way to run a command: a chord, or two pressed one
// after the other (VS Code's ⌘K M). The settings file writes the two
// strokes with a space between them: "cmd+k m".
type keyBinding struct {
	first flatte.KeyEvent
	then  flatte.KeyEvent // zero: a chord of one stroke
}

// two reports a binding of two strokes (a double tap's too).
func (b keyBinding) two() bool { return b.then != (flatte.KeyEvent{}) }

// tap reports a double tap of a modifier alone (IntelliJ's ⇧⇧): both
// strokes the same modifier and no key. Only a window reports it.
func (b keyBinding) tap() bool {
	return b.first.Key == flatte.KeyUnknown && single(b.first.Mod) && b.then == b.first
}

// single reports exactly one modifier.
func single(m flatte.Mod) bool { return m != 0 && m&(m-1) == 0 }

// tapBinding is a double tap of mod.
func tapBinding(mod flatte.Mod) keyBinding {
	return keyBinding{first: flatte.KeyEvent{Mod: mod}, then: flatte.KeyEvent{Mod: mod}}
}

// parseBinding reads a binding as the settings file writes it: a chord
// (parseChord), or two separated by a space. The second stroke may be a
// key alone (the M of ⌘K M); a modifier named twice ("shift shift") is
// its double tap.
func parseBinding(text string) (keyBinding, error) {
	strokes := strings.Fields(text)
	if len(strokes) == 0 || len(strokes) > 2 {
		return keyBinding{}, errors.New("not one or two chords: " + text)
	}
	if len(strokes) == 2 && strings.EqualFold(strokes[0], strokes[1]) {
		if mod, ok := modifierNamed(strokes[0]); ok {
			return tapBinding(mod), nil
		}
	}
	first, err := parseChord(strokes[0])
	if err != nil {
		return keyBinding{}, err
	}
	b := keyBinding{first: first}
	if len(strokes) == 2 {
		if b.then, err = parseChord(strokes[1]); err != nil {
			return keyBinding{}, err
		}
	}
	return b, nil
}

// format is b as the settings file writes it (parseBinding's inverse).
func (b keyBinding) format() string {
	if b.tap() {
		name := formatChord(b.first)
		name = name[:strings.LastIndexByte(name, '+')]
		return name + " " + name
	}
	if !b.two() {
		return formatChord(b.first)
	}
	return formatChord(b.first) + " " + formatChord(b.then)
}

// label is b as macOS menus write a chord (keyLabel), the strokes
// separated by a comma, as IntelliJ writes them ("⌘K, M"): a list of a
// command's bindings separates them by spaces.
func (b keyBinding) label() string {
	if b.tap() {
		return strings.Repeat(strings.TrimSuffix(keyLabel(b.first), "?"), 2)
	}
	if !b.two() {
		return keyLabel(b.first)
	}
	return keyLabel(b.first) + ", " + keyLabel(b.then)
}

// termLabel is b as a terminal's hints write it (termLabel).
func (b keyBinding) termLabel() string {
	if b.tap() {
		return b.label()
	}
	if !b.two() {
		return termLabel(b.first)
	}
	return termLabel(b.first) + ", " + termLabel(b.then)
}

// usesCmd reports a stroke with ⌘, which a terminal cannot send.
func (b keyBinding) usesCmd() bool {
	return b.first.Mod.Contains(flatte.ModSuper) || b.then.Mod.Contains(flatte.ModSuper)
}

// sendable reports a binding a plain terminal can send: no stroke with ⌘, with
// Ctrl and Shift on a character (it emits the plain control character), or
// Ctrl+` (Ctrl+Space) or Ctrl+Tab (Tab) — only a terminal with the kitty
// keyboard protocol can.
func (b keyBinding) sendable() bool {
	return !b.tap() && !b.usesCmd() && terminalStrokeSendable(b.first) && (!b.two() || terminalStrokeSendable(b.then))
}

type terminalStrokeRule struct {
	key       flatte.Key
	char      rune
	need, ban flatte.Mod
	sendable  bool
	label     func(flatte.KeyEvent) string
}

var terminalStrokeRules = []terminalStrokeRule{
	{
		key: flatte.KeyTab, need: flatte.ModCtrl,
		label: func(k flatte.KeyEvent) string {
			k.Mod &^= flatte.ModCtrl
			return keyLabel(k)
		},
	},
	{key: flatte.KeyCharacter, need: flatte.ModCtrl | flatte.ModShift},
	{key: flatte.KeyCharacter, char: '`', need: flatte.ModCtrl},
	{key: flatte.KeyCharacter, char: '`', need: flatte.ModCtrl, ban: flatte.ModAlt, label: func(flatte.KeyEvent) string { return "^Space" }},
}

func (r terminalStrokeRule) matches(k flatte.KeyEvent) bool {
	return k.Key == r.key && (r.char == 0 || k.Rune == r.char) && k.Mod&r.need == r.need && k.Mod&r.ban == 0
}

func terminalStrokeSendable(k flatte.KeyEvent) bool {
	for _, rule := range terminalStrokeRules {
		if rule.matches(k) && !rule.sendable {
			return false
		}
	}
	return true
}

func terminalStrokeLabel(k flatte.KeyEvent) (string, bool) {
	for _, rule := range terminalStrokeRules {
		if rule.matches(k) && rule.label != nil {
			return rule.label(k), true
		}
	}
	return "", false
}

// eq reports the same binding (chordEq stroke by stroke).
func (b keyBinding) eq(o keyBinding) bool {
	if b.two() != o.two() || !chordEq(b.first, o.first) {
		return false
	}
	return !b.two() || chordEq(b.then, o.then)
}

// overlaps reports bindings that cannot both work: the same, or a chord
// that is the other's first stroke.
func (b keyBinding) overlaps(o keyBinding) bool {
	return b.eq(o) || b.two() != o.two() && chordEq(b.first, o.first)
}

// chordTimeout is how long a sequence's first stroke waits for its second.
const chordTimeout = 3 * time.Second

// chordWait is a sequence's first stroke, pressed, waiting for the second
// (on), until timer ends the wait.
type chordWait struct {
	on    bool
	first flatte.KeyEvent
	timer *flatte.Scope
}

// commandSequence is one command's two-stroke binding, with where the
// command can run.
type commandSequence struct {
	id    string
	scope scope
	b     keyBinding
}

// sequenceIn is the first sequence, of a command that can run with pane
// focused, that match accepts.
func (s *State) sequenceIn(pane Pane, match func(keyBinding) bool) (commandSequence, bool) {
	if s.settings.keys == nil {
		s.resolveKeys()
	}
	return bindingIn(s.settings.sequences, pane, match)
}

// bindingIn is the first of list, of a command that can run with pane
// focused, that match accepts.
func bindingIn(list []commandSequence, pane Pane, match func(keyBinding) bool) (commandSequence, bool) {
	for _, q := range list {
		if (q.scope != inEditor || pane == PaneEditor) && match(q.b) {
			return q, true
		}
	}
	return commandSequence{}, false
}

// startsSequence reports whether k, pressed with pane focused, begins a
// sequence of a command that can run there. In the terminal a chord of
// its own is the chord instead (VS Code's ⌘K clears there).
func (s *State) startsSequence(k flatte.KeyEvent, pane Pane) bool {
	if pane == PaneTerminal && s.lookup(k, anywhere) != "" {
		return false
	}
	_, ok := s.sequenceIn(pane, func(b keyBinding) bool { return chordEq(b.first, k) })
	return ok
}

// sequencePrefix reports a chord that begins any command's sequence: a
// menu never takes it, or the sequence could not start.
func (s *State) sequencePrefix(k flatte.KeyEvent) bool {
	_, ok := s.sequenceIn(PaneEditor, func(b keyBinding) bool { return chordEq(b.first, k) }) // the editor allows every scope
	return ok
}

// startSequence begins waiting for k's second stroke when k begins a
// sequence here; it reports whether it did.
func (s *State) startSequence(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	if s.chordWait.on || !s.startsSequence(k, s.focused()) {
		return false
	}
	s.endChordWait()
	s.chordWait = chordWait{on: true, first: k}
	s.chordWait.timer = waitChord(fx, "keys.chord", func(s *State, scope *flatte.Scope) {
		if s.chordWait.timer == scope {
			s.endChordWait()
		}
	})
	return true
}

// waitChord calls done once, chordTimeout from now, with the scope it
// returns (to cancel it, or to tell it from a later wait).
func waitChord(fx flatte.Effects[State], name string, done func(*State, *flatte.Scope)) *flatte.Scope {
	scope := flatte.NewScope(fx, name)
	_ = flatte.ScopeEvery(scope, fx, chordTimeout, func(s *State, _ time.Time) {
		scope.Cancel()
		done(s, scope)
	})
	return scope
}

// endChordWait stops waiting for a second stroke.
func (s *State) endChordWait() {
	if s.chordWait.timer != nil {
		s.chordWait.timer.Cancel()
	}
	s.chordWait = chordWait{}
}

// secondStroke finishes the sequence the waiting first stroke began: it
// runs the command bound to both strokes where it can run, Escape gives
// up, and any other key says it is no shortcut.
func (s *State) secondStroke(k flatte.KeyEvent, fx flatte.Effects[State]) {
	first := s.chordWait.first
	s.endChordWait()
	if k.Key == flatte.KeyEscape && k.Mod == 0 {
		return
	}
	pressed := keyBinding{first: first, then: k}
	if q, ok := s.sequenceIn(s.focused(), pressed.eq); ok {
		s.menu(q.id, fx)
		return
	}
	s.notice = pressed.label() + " is not a shortcut"
}

// chordHint is the status bar's while a first stroke waits ("" none).
func (s *State) chordHint() string {
	if !s.chordWait.on {
		return ""
	}
	return keyLabel(s.chordWait.first) + " was pressed. Waiting for the second key…"
}
