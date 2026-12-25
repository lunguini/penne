package app

import (
	"strconv"
	"testing"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
)

// typedInTerminal is what a terminal sends for k: xterm's encoding, which
// Terminal.app and tmux share, as the keyboard has it (⇧- is _).
func typedInTerminal(k flatte.KeyEvent) string {
	mod := 1
	for m, n := range map[flatte.Mod]int{flatte.ModShift: 1, flatte.ModAlt: 2, flatte.ModCtrl: 4} {
		if k.Mod.Contains(m) {
			mod += n
		}
	}
	if mod == 1 { // F1 to F4 alone
		if end := map[flatte.Key]string{flatte.KeyF1: "OP", flatte.KeyF2: "OQ", flatte.KeyF3: "OR", flatte.KeyF4: "OS"}[k.Key]; end != "" {
			return "\x1b" + end
		}
	}
	esc := ""
	if k.Mod.Contains(flatte.ModAlt) {
		esc = "\x1b"
	}
	cursor := map[flatte.Key]string{flatte.KeyUp: "A", flatte.KeyDown: "B", flatte.KeyRight: "C", flatte.KeyLeft: "D", flatte.KeyHome: "H", flatte.KeyEnd: "F",
		flatte.KeyF1: "P", flatte.KeyF2: "Q", flatte.KeyF3: "R", flatte.KeyF4: "S"}
	numbered := map[flatte.Key]int{flatte.KeyDelete: 3, flatte.KeyPageUp: 5, flatte.KeyPageDown: 6, flatte.KeyF5: 15, flatte.KeyF6: 17, flatte.KeyF7: 18,
		flatte.KeyF8: 19, flatte.KeyF9: 20, flatte.KeyF10: 21, flatte.KeyF11: 23, flatte.KeyF12: 24}
	switch end, n := cursor[k.Key], numbered[k.Key]; {
	case end != "":
		return "\x1b[1;" + strconv.Itoa(mod) + end
	case n > 0:
		return "\x1b[" + strconv.Itoa(n) + ";" + strconv.Itoa(mod) + "~"
	}
	switch k.Key {
	case flatte.KeyEnter:
		return esc + "\r"
	case flatte.KeyTab:
		if k.Mod.Contains(flatte.ModShift) {
			return "\x1b[Z"
		}
		return esc + "\t"
	case flatte.KeyBackspace:
		return esc + "\x7f"
	case flatte.KeyEscape:
		return esc + "\x1b"
	}
	r := k.Rune
	if k.Mod.Contains(flatte.ModShift) {
		if r = unicode.ToUpper(r); shiftTwin(k.Rune) != 0 {
			r = shiftTwin(k.Rune)
		}
	}
	if k.Mod.Contains(flatte.ModCtrl) {
		switch u := unicode.ToUpper(k.Rune); {
		case u >= '@' && u <= '_':
			r = u - '@'
		case u == ' ':
			r = 0
		case u == '/':
			r = 0x1f
		}
	}
	return esc + string(r)
}

// arrived is the key Flatte hands on for what a terminal sent.
func arrived(sent string) flatte.KeyEvent {
	var d uv.EventDecoder
	n, e := d.Decode([]byte(sent))
	if m, ok := e.(uv.MultiEvent); ok && len(m) > 0 { // ⇧F3 may be a report of the cursor's place too
		e = m[0]
	}
	p, ok := e.(uv.KeyPressEvent)
	if !ok || n != len(sent) {
		return flatte.KeyEvent{}
	}
	var mod flatte.Mod
	for m, to := range map[uv.KeyMod]flatte.Mod{uv.ModShift: flatte.ModShift, uv.ModAlt: flatte.ModAlt, uv.ModCtrl: flatte.ModCtrl} {
		if p.Mod.Contains(m) {
			mod |= to
		}
	}
	if p.Code == 'c' && mod.Contains(flatte.ModCtrl) {
		return flatte.KeyEvent{Key: flatte.KeyCtrlC, Mod: mod}
	}
	for code, key := range map[rune]flatte.Key{uv.KeyUp: flatte.KeyUp, uv.KeyDown: flatte.KeyDown, uv.KeyLeft: flatte.KeyLeft, uv.KeyRight: flatte.KeyRight,
		uv.KeyHome: flatte.KeyHome, uv.KeyEnd: flatte.KeyEnd, uv.KeyPgUp: flatte.KeyPageUp, uv.KeyPgDown: flatte.KeyPageDown, uv.KeyDelete: flatte.KeyDelete,
		uv.KeyEnter: flatte.KeyEnter, uv.KeyTab: flatte.KeyTab, uv.KeyBackspace: flatte.KeyBackspace, uv.KeyEscape: flatte.KeyEscape} {
		if p.Code == code {
			return flatte.KeyEvent{Key: key, Mod: mod}
		}
	}
	if p.Code >= uv.KeyF1 && p.Code <= uv.KeyF12 {
		return flatte.KeyEvent{Key: flatte.KeyF1 + flatte.Key(p.Code-uv.KeyF1), Mod: mod}
	}
	return flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: p.Code, Mod: mod}
}

// What Penne shows as a command's chord in a terminal comes through one: it
// is sent as a terminal does and read back as that chord. What the rules
// leave out does not come through.
func TestShownChordsArriveFromATerminal(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	stroke := func(where string, k flatte.KeyEvent, shown bool) {
		t.Helper()
		if k.Mod.Contains(flatte.ModSuper) || k.Key == flatte.KeyUnknown {
			return
		}
		if got := arrived(typedInTerminal(k)); chordEq(k, got) != terminalStrokeSendable(k) || shown && !chordEq(k, got) {
			t.Errorf("%s: %s arrives as %s, and is taken to arrive: %v", where, keyLabel(k), keyLabel(got), terminalStrokeSendable(k))
		}
	}
	for _, p := range presets {
		s.settings.cfg.Keymap.Preset = p.id
		s.resolveKeys()
		for _, c := range commands {
			where := "preset " + p.id + ", " + c.id
			for _, b := range s.bindings(c.id) {
				stroke(where, b.first, false)
				if b.two() {
					stroke(where, b.then, false)
				}
			}
			if b, ok := s.surfaceKey(c.id); ok && !b.usesCmd() {
				stroke(where, b.first, true)
			}
		}
	}
	for r := ' '; r < 0x7f; r++ {
		if r >= 'A' && r <= 'Z' {
			continue
		}
		stroke("Ctrl", flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: r, Mod: flatte.ModCtrl}, false)
	}
}

// A command shows no chord that a terminal cannot send, and the keys as a
// terminal sends them run it: ⌥⇧, comes as ⌥<.
func TestTerminalChordsRunAsTheyArrive(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.go": "package a\n\nfunc f() {\n\tprintln()\n}\n"}))
	s := d.State()
	openAll(t, d, "a.go")
	press := func(id string) {
		t.Helper()
		b, ok := s.surfaceKey(id)
		if !ok || !b.sendable() {
			t.Fatalf("%s shows %q", id, b.label())
		}
		d.Send(arrived(typedInTerminal(b.first)))
		d.Settle()
	}
	f := s.currentFile()
	f.doc.SetCursor(buffer.Pos{Line: 2, Col: 0}, false)
	press(mFold)
	if _, folded := f.doc.FoldAt(2); !folded {
		t.Error("the function did not fold")
	}
	press(mUnfold)
	if _, folded := f.doc.FoldAt(2); folded {
		t.Error("the function did not unfold")
	}
	press(mStartLine)
	if f.doc.Cursor().Line != 3 {
		t.Errorf("a new line: the caret is at %v", f.doc.Cursor())
	}
	press(mSettings)
	if !s.settingsShown() {
		t.Error("Settings did not open")
	}
	for _, p := range presets {
		s.settings.cfg.Keymap.Preset = p.id
		s.resolveKeys()
		for _, c := range commands {
			if b, ok := s.surfaceKey(c.id); ok && !b.sendable() && c.id != mPaste {
				t.Errorf("preset %q: %s shows %s in a terminal", p.id, c.id, b.label())
			}
		}
	}
	if !s.applies(arrived(typedInTerminal(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModAlt}))) || applyKeys(false) != "⌥↩" {
		t.Error("⌥↩ does not apply in a terminal")
	}
}
