package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
)

// tapClock is the time a test's modifier taps happen at.
type tapClock struct{ now time.Time }

func withTapClock(c *tapClock) testOption {
	return func(d *deps) { d.now = func() time.Time { return c.now } }
}

// tapper presses and releases a modifier alone in the main window, as a
// window's flagsChanged reports it.
type tapper struct {
	d *flatest.Driver[State]
	c *tapClock
}

func (p tapper) wait(d time.Duration) { p.c.now = p.c.now.Add(d) }

func (p tapper) press(m flatte.Mod) { p.d.Send(flatte.ModifiersEvent{Mod: m}) }

func (p tapper) release() { p.d.Send(flatte.ModifiersEvent{}) }

// tap is a quick press and release, then a moment.
func (p tapper) tap(m flatte.Mod) {
	p.press(m)
	p.wait(60 * time.Millisecond)
	p.release()
	p.wait(80 * time.Millisecond)
}

func tapping(t *testing.T) (*flatest.Driver[State], tapper) {
	t.Helper()
	c := &tapClock{now: time.Unix(1_000_000, 0)}
	d, _ := editing(t, "README.md", withTapClock(c))
	inWindow(d)
	return d, tapper{d: d, c: c}
}

func launcherShown(d *flatest.Driver[State]) bool {
	return d.State().activeOverlay() == overlayQuick && strings.Contains(d.Frame().Content, "Search files, commands")
}

// ⇧⇧ opens the launcher, as Search Everywhere opens in IntelliJ, and
// again puts it away.
func TestDoubleShiftOpensTheLauncher(t *testing.T) {
	t.Parallel()
	d, p := tapping(t)
	p.tap(flatte.ModShift)
	if launcherShown(d) {
		t.Fatal("one tap opened the launcher")
	}
	p.tap(flatte.ModShift)
	if !launcherShown(d) {
		t.Fatal("⇧⇧ did not open the launcher")
	}
	typeText(d, "readme")
	if got := d.State().quick.query.Value; got != "readme" {
		t.Fatalf("query %q after ⇧⇧", got)
	}
	p.tap(flatte.ModShift)
	p.tap(flatte.ModShift)
	if d.State().activeOverlay() == overlayQuick {
		t.Fatal("⇧⇧ again left the launcher open")
	}
}

// Shift typing a capital, a click, another modifier or slow taps are no
// double tap.
func TestDoubleShiftNeedsTwoCleanQuickTaps(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		between func(tapper)
	}{
		{"capital typed", func(p tapper) {
			p.press(flatte.ModShift)
			p.d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'A', Mod: flatte.ModShift})
			p.release()
		}},
		{"click", func(p tapper) {
			p.d.Send(flatte.MouseEvent{X: 1, Y: 1, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1})
			p.d.Send(flatte.MouseEvent{X: 1, Y: 1, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
		}},
		{"with command", func(p tapper) {
			p.press(flatte.ModShift)
			p.press(flatte.ModShift | flatte.ModSuper)
			p.press(flatte.ModShift)
			p.release()
		}},
		{"slow", func(p tapper) { p.wait(doubleTapInterval) }},
		{"held", func(p tapper) {
			p.press(flatte.ModShift)
			p.wait(doubleTapInterval + time.Millisecond)
			p.release()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d, p := tapping(t)
			p.tap(flatte.ModShift)
			tc.between(p)
			p.tap(flatte.ModShift)
			if d.State().activeOverlay() == overlayQuick {
				t.Fatal("opened the launcher")
			}
			p.tap(flatte.ModShift) // the last tap was a first one
			if !launcherShown(d) {
				t.Fatal("a clean ⇧⇧ after it did not open the launcher")
			}
		})
	}
}

// A double tap of another modifier is not ⇧⇧.
func TestOtherModifierDoubleTapIsNotShift(t *testing.T) {
	t.Parallel()
	d, p := tapping(t)
	p.tap(flatte.ModSuper)
	p.tap(flatte.ModSuper)
	if d.State().activeOverlay() == overlayQuick {
		t.Fatal("⌘⌘ opened the launcher")
	}
}

// A focused terminal keeps ⇧⇧, as IntelliJ's does when it overrides the
// IDE's shortcuts: its program has the keyboard.
func TestDoubleShiftIsTheTerminalsWhenFocused(t *testing.T) {
	d, p := tapping(t)
	withTerminal(t, d)
	d.State().focus.Select(int(PaneTerminal))
	p.tap(flatte.ModShift)
	p.tap(flatte.ModShift)
	if d.State().activeOverlay() == overlayQuick {
		t.Fatal("⇧⇧ in the terminal opened the launcher")
	}
	d.State().focus.Select(int(PaneEditor))
	p.tap(flatte.ModShift)
	p.tap(flatte.ModShift)
	if !launcherShown(d) {
		t.Fatal("⇧⇧ back in the editor did not open the launcher")
	}
}

// ⇧⇧ is a binding like any other: written "shift shift", shown ⇧⇧ in a
// window (the title bar's field and the launcher's command row), in the
// default and IntelliJ keymaps, never in a terminal.
func TestDoubleShiftIsABinding(t *testing.T) {
	t.Parallel()
	b, err := parseBinding("shift shift")
	if err != nil || !b.tap() || b.format() != "shift shift" || b.label() != "⇧⇧" || b.sendable() {
		t.Fatalf("shift shift: %+v %v %q %q", b, err, b.format(), b.label())
	}
	if c, err := parseBinding("Cmd cmd"); err != nil || !c.tap() || c.label() != "⌘⌘" {
		t.Fatalf("cmd cmd: %+v %v", c, err)
	}
	if k, err := parseBinding("cmd+k cmd+k"); err != nil || k.tap() {
		t.Fatalf("cmd+k cmd+k: %+v %v", k, err)
	}
	for _, preset := range []string{"", "intellij"} {
		s := testState(t, t.TempDir())
		s.settings.cfg.Keymap.Preset = preset
		s.resolveKeys()
		s.line = 16
		if got := s.tapChord(mGoToFile); got != "⇧⇧" {
			t.Errorf("%q keymap: Go to File's tap %q", preset, got)
		}
		if got := s.shortcutChords(mGoToFile); !strings.Contains(got, "⇧⇧") {
			t.Errorf("%q keymap: Shortcuts row %q", preset, got)
		}
		s.line = 0
		if got, tap := s.chord(mGoToFile), s.tapChord(mGoToFile); got == "⇧⇧" || tap != "" {
			t.Errorf("%q keymap: terminal shows %q, tap %q", preset, got, tap)
		}
	}

	s := testState(t, t.TempDir())
	s.line = 16
	if got := labelTexts(s.goToFileButton(true)); !slices.Contains(got, "⇧⇧") {
		t.Fatalf("the title bar's field shows %q", got)
	}
	// A terminal keeps ⇧⇧: with the keyboard there the field names what works.
	s.focus.Select(int(PaneTerminal))
	if got := labelTexts(s.goToFileButton(true)); slices.Contains(got, "⇧⇧") || !slices.Contains(got, "⌘P") {
		t.Fatalf("with a terminal focused the title bar's field shows %q", got)
	}
	s.focus.Select(int(PaneTree))
	for _, c := range s.quickCatalog().commands {
		if c.id == mGoToFile && c.shortcut != "⌘P  ⇧⇧" {
			t.Fatalf("the launcher's Go to File row shows %q", c.shortcut)
		}
	}
}

// labelTexts is every label's text in n, in order.
func labelTexts(n layout.Node) []string {
	switch n := n.(type) {
	case layout.Label:
		return []string{n.Text}
	case layout.Row:
		var texts []string
		for _, c := range n.Children {
			texts = append(texts, labelTexts(c)...)
		}
		return texts
	}
	return nil
}

// Recording a shortcut takes a double tap as the binding, beside the
// command's chords; one another command has is the conflict to settle.
func TestRecordingTakesADoubleTap(t *testing.T) {
	t.Parallel()
	d, p := tapping(t)
	d.Send(flatte.MenuEvent{ID: mKeyboardShortcuts})
	s := d.State()
	s.startRecording(keyShortcutPrefix + mGoToSymbol)
	p.tap(flatte.ModShift)
	p.tap(flatte.ModShift)
	if s.settings.recording != "" || s.activeOverlay() == overlayQuick {
		t.Fatalf("recording %q, overlay %v", s.settings.recording, s.activeOverlay())
	}
	s.line = 16 // a window's: a terminal cannot report the tap
	if got := s.shortcutChords(mGoToSymbol); !strings.Contains(got, "⇧⇧") {
		t.Fatalf("Go to Symbol's chords %q", got)
	}
	if c := s.settings.conflict; c == nil || c.other != mGoToFile {
		t.Fatalf("conflict %+v", c)
	}
}
