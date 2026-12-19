package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

// wheelAt is a notch of the wheel down at (x, y).
func wheelAt(d *flatest.Driver[State], x, y int) {
	d.Send(flatte.MouseEvent{X: x, Y: y, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	d.Settle()
}

// A press anywhere on the Settings page gives it the keyboard, as a press
// in a file's text does: after the files pane had it, a switch flipped on
// the page leaves the page focused (its groups drawn active), and the keys
// move through its groups.
func TestAPressOnSettingsFocusesThePage(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "editor")
	s := d.State()
	for _, target := range []string{setPrefix + keySpacesForTab, setPrefix + "row:" + keySpacesForTab, idSettingsContent} {
		s.focus.Select(int(PaneTree))
		clickID(t, d, target)
		if s.focused() != PaneEditor {
			t.Fatalf("a press on %q left the focus on %v", target, s.focused())
		}
	}
	d.Send(key(flatte.KeyDown))
	d.Settle()
	if s.settings.shownGroup() != "files" {
		t.Fatalf("↓ after a press on the page shows %q", s.settings.shownGroup())
	}
}

// Settings in a pane that is not the active one: a press on any of its
// controls makes its pane the active one and does what it does there, as
// a press in another pane's text does; the wheel scrolls the page where it
// is, as it scrolls another pane's text.
func TestSettingsInAnotherPaneTakeThePress(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.splitEditor(dropRight)
	d.Send(cmdKey(','))
	d.Resize(settingsW, settingsH)
	d.Settle()
	s.showGroup("appearance", flatte.Effects[State]{})
	d.Settle()
	settingsPane := s.pane

	clickID(t, d, paneTarget(s, 0, idEditorBody)) // the file's pane
	if s.pane == settingsPane || s.settingsShown() {
		t.Fatal("a press in the file's text did not make its pane active")
	}
	clickID(t, d, setPrefix+keyTranslucency)
	if s.pane != settingsPane || !s.settingsShown() || s.settings.cfg.Appearance.Translucency == "" || s.focused() != PaneEditor {
		t.Fatalf("the slider's press: pane %d (want %d), level %q, focus %v", s.pane, settingsPane, s.settings.cfg.Appearance.Translucency, s.focused())
	}
	clickID(t, d, setGroupPrefix+"files")
	if s.settings.shownGroup() != "files" {
		t.Fatalf("the groups: %q", s.settings.shownGroup())
	}

	clickID(t, d, paneTarget(s, 0, idEditorBody))
	s.showGroup("terminal", flatte.Effects[State]{})
	d.Resize(settingsW, 30) // shorter than the group
	d.Settle()
	r := onScreen(d)[idSettingsView]
	wheelAt(d, r.X+r.W/2, r.Y+r.H/2)
	if s.settings.scroll.at == 0 {
		t.Fatal("the wheel over Settings in another pane did not scroll it")
	}
}

// The wheel over the Shortcuts' list scrolls the page: the list is the
// page's own, not a scroll area of its own.
func TestTheWheelOverTheShortcutsScrollsThePage(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "keyboard")
	d.Resize(settingsW, 30)
	d.Settle()
	s := d.State()
	view := onScreen(d)[idSettingsView]
	for id, r := range onScreen(d) {
		if !strings.HasPrefix(id, keyShortcutGroup) || r.Y < view.Y || r.Y >= view.Y+view.H {
			continue
		}
		wheelAt(d, r.X+2, r.Y)
		if s.settings.scroll.at == 0 {
			t.Fatalf("the wheel over %q did not scroll the page", id)
		}
		return
	}
	t.Fatalf("no menu row of the shortcuts in view:\n%s", frameText(d.Frame()))
}

func TestSettingsChoiceInInactivePane(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.splitEditor(dropRight)
	d.Send(cmdKey(','))
	d.Resize(220, settingsH)
	d.Settle()
	s.showGroup("appearance", flatte.Effects[State]{})
	d.Settle()
	settingsPane := s.pane
	clickID(t, d, paneTarget(s, 0, idEditorBody))
	clickID(t, d, setPrefix+keyTheme)
	if s.pane != settingsPane || !s.settings.themeChoice.IsOpen() {
		t.Fatalf("theme press: pane %d, want %d (open=%v)", s.pane, settingsPane, s.settings.themeChoice.IsOpen())
	}
	d.Send(key(flatte.KeyEscape))
	clickID(t, d, paneTarget(s, 0, idEditorBody))
	clickID(t, d, setPrefix+keyMode+":1")
	if s.pane != settingsPane || s.settings.cfg.Appearance.Mode != "light" {
		t.Fatalf("mode press: pane %d, want %d (mode=%q)", s.pane, settingsPane, s.settings.cfg.Appearance.Mode)
	}
}
