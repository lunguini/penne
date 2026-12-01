package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
)

func TestParseBinding(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]struct {
		b     keyBinding
		label string
	}{
		"cmd+s":          {keyBinding{first: cmdKey('s')}, "⌘S"},
		"cmd+k m":        {keyBinding{first: cmdKey('k'), then: char('m')}, "⌘K M"},
		"cmd+k cmd+s":    {keyBinding{first: cmdKey('k'), then: cmdKey('s')}, "⌘K ⌘S"},
		" cmd+k  cmd+\\": {keyBinding{first: cmdKey('k'), then: cmdKey('\\')}, "⌘K ⌘\\"},
		"ctrl+k f7":      {keyBinding{first: flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'k', Mod: flatte.ModCtrl}, then: key(flatte.KeyF7)}, "⌃K F7"},
	} {
		got, err := parseBinding(text)
		if err != nil || got != want.b {
			t.Errorf("%q = %+v, %v; want %+v", text, got, err, want.b)
			continue
		}
		if l := got.label(); l != want.label {
			t.Errorf("%q label %q, want %q", text, l, want.label)
		}
		if back, err := parseBinding(got.format()); err != nil || back != got {
			t.Errorf("%q does not round-trip: %q", text, got.format())
		}
	}
	for _, text := range []string{"", " ", "cmd+k m x", "cmd+k cmd+", "hyper+k m"} {
		if _, err := parseBinding(text); err == nil {
			t.Errorf("%q parsed", text)
		}
	}
}

// keymapState is a State whose keymap binds the language picker to ⌘K M
// and keeps ⌘K for Clear: a chord that is also a sequence's first.
func keymapState(t *testing.T) *State {
	t.Helper()
	s := testState(t, t.TempDir())
	s.settings.cfg.Keymap.Bindings = map[string][]string{mLanguage: {"cmd+k m", "f6"}, mClearTerm: {"cmd+k"}}
	s.resolveKeys()
	return s
}

func TestTwoStrokeChordRunsItsCommand(t *testing.T) {
	t.Parallel()
	d := launch(t, t.TempDir())
	s := d.State()
	s.settings.cfg.Keymap.Bindings = map[string][]string{mCommandPalette: {"cmd+k m"}}
	s.resolveKeys()
	d.Send(cmdKey('k'))
	if !s.chordWait.on {
		t.Fatal("⌘K did not wait for a second key")
	}
	if text := frameText(d.Frame()); !strings.Contains(text, "⌘K was pressed") {
		t.Fatalf("no hint in the status bar:\n%s", text)
	}
	if it := s.commandItem(mSave); len(it.Keys) != 0 {
		t.Fatalf("the menus kept their chords while waiting: %v", it.Keys)
	}
	d.Send(char('m'))
	if s.chordWait.on || s.activeOverlay() != overlayQuick {
		t.Fatalf("⌘K M: waiting %v, overlay %v", s.chordWait.on, s.activeOverlay())
	}
	if it := s.commandItem(mSave); len(it.Keys) == 0 {
		t.Fatal("the menus did not get their chords back")
	}
}

func TestTwoStrokeChordThatIsNoShortcut(t *testing.T) {
	t.Parallel()
	d := launch(t, t.TempDir())
	s := d.State()
	s.settings.cfg.Keymap.Bindings = map[string][]string{mCommandPalette: {"cmd+k m"}}
	s.resolveKeys()
	d.Send(cmdKey('k'))
	d.Send(char('x'))
	if s.chordWait.on || s.activeOverlay() != overlayNone || !strings.Contains(s.notice, "⌘K X is not a shortcut") {
		t.Fatalf("⌘K X: waiting %v, overlay %v, notice %q", s.chordWait.on, s.activeOverlay(), s.notice)
	}
	d.Send(cmdKey('k'))
	d.Send(key(flatte.KeyEscape))
	if s.chordWait.on || s.notice != "" {
		t.Fatalf("Esc: waiting %v, notice %q", s.chordWait.on, s.notice)
	}
	d.Send(cmdKey('k'))
	d.Advance(chordTimeout + 1)
	if s.chordWait.on {
		t.Fatal("the wait did not time out")
	}
	d.Send(char('m'))
	if s.activeOverlay() == overlayQuick {
		t.Fatal("M after the timeout finished the chord")
	}
}

// A chord that also starts a sequence starts it, except in the terminal,
// where the shell's context makes it the chord (as VS Code's ⌘K clears
// there); and the menus never take it, or the sequence could not start.
func TestChordThatStartsASequence(t *testing.T) {
	t.Parallel()
	s := keymapState(t)
	if _, ok := s.menuKey(mClearTerm); ok {
		t.Fatal("the menu took ⌘K, which starts ⌘K M")
	}
	if k, ok := s.menuKey(mLanguage); ok {
		t.Fatalf("the menu shows %v for a sequence", k)
	}
	s.focus.Select(int(PaneEditor))
	if !s.startsSequence(cmdKey('k'), PaneEditor) {
		t.Fatal("⌘K in the editor does not start ⌘K M")
	}
	if s.startsSequence(cmdKey('k'), PaneTerminal) {
		t.Fatal("⌘K in the terminal starts a sequence instead of clearing")
	}
	// A terminal cannot send ⌘: F6 is the chord that works there.
	if got := s.shortcutChords(mLanguage); got != "F6  ⌘K M" {
		t.Fatalf("Language's row in a terminal shows %q", got)
	}
	s.line = 18 // a window
	if got := s.chord(mLanguage); got != "⌘K M" {
		t.Fatalf("Language's chord shows %q", got)
	}
	if got := s.shortcutChords(mLanguage); got != "⌘K M  F6" {
		t.Fatalf("Language's row shows %q", got)
	}
}

// A sequence takes the swap of a keyboard without ⌘ stroke by stroke.
func TestSequencesSwapOnWindowsLinux(t *testing.T) {
	t.Parallel()
	s := keymapState(t)
	s.settings.cfg.Keymap.Preset = "winlinux"
	s.resolveKeys()
	if got := s.shortcutChords(mLanguage); got != "⌃K M  F6" {
		t.Fatalf("Language's row shows %q", got)
	}
}
