package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/theme"
)

// Neon is a Settings ▸ Theme choice: chosen by clicks, the frame and the
// terminals take its colors, and it is saved. Kept serial: the terminal
// test host shares one cell palette.
func TestNeonFromSettings(t *testing.T) {
	path := freshSettings(t)
	d, _ := editing(t, "long.txt", settingsAt(path))
	d.Send(cmdKey(','))
	d.Resize(120, 60)
	nth(t, d, "Flatte ▾", 0)
	nth(t, d, "Neon", 0)
	d.Settle()
	want, _ := theme.ByName("neon")
	th := d.Frame().Theme
	if th == nil || th.Dark.Content != want.Dark.Content || th.Dark.Glow != want.Dark.Glow || th.Light.AccentEnd != want.Light.AccentEnd {
		t.Fatal("the frame is not in Neon")
	}
	if got := d.State().terms.palette.ANSI; got != want.Palette(d.State().appearance.Dark()).ANSI {
		t.Error("terminals are not in Neon's colors")
	}
	if c, err := loadSettingsForTest(path); err != nil || c.Appearance.Theme != "neon" {
		t.Fatalf("saved %+v %v", c.Appearance, err)
	}
}

// The launcher switches themes: "theme" lists them all under Themes, the
// current one marked; typing a name and Enter applies and saves it, and
// the Settings dropdown follows. Kept serial: the terminal test host
// shares one cell palette.
func TestLauncherSwitchesTheme(t *testing.T) {
	path := freshSettings(t)
	d, _ := editing(t, "long.txt", settingsAt(path))
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "theme")
	d.Settle()
	var themes []quickEntry
	for _, e := range s.quick.entries {
		if e.group == "Themes" {
			themes = append(themes, e)
		}
	}
	if len(themes) != len(theme.Builtin()) {
		t.Fatalf("\"theme\" lists %d themes, want %d: %v", len(themes), len(theme.Builtin()), quickGroups(s))
	}
	if !strings.Contains(frameText(d.Frame()), "Current theme") {
		t.Errorf("the current theme is not marked:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(cmdKey('p'))
	typeText(d, "neon")
	d.Settle()
	if len(s.quick.entries) == 0 || s.quick.entries[s.quick.cursor].label != "Neon" {
		t.Fatalf("\"neon\" picks %+v", s.quick.entries)
	}
	if !strings.Contains(frameText(d.Frame()), "↩ switch theme") {
		t.Errorf("no hint:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	want, _ := theme.ByName("neon")
	if th := d.Frame().Theme; s.quick.open || th == nil || th.Dark.Content != want.Dark.Content {
		t.Fatal("Enter did not switch to Neon")
	}
	if c, _ := loadSettingsForTest(path); c.Appearance.Theme != "neon" {
		t.Fatalf("saved %q", c.Appearance.Theme)
	}
	if got := s.settings.themeChoice.Value(); got != "Neon" {
		t.Errorf("the Settings dropdown shows %q", got)
	}
	// Flatte's own switches back and saves nothing.
	d.Send(cmdKey('p'))
	typeText(d, "flatte theme")
	d.Settle()
	if e := s.quick.entries; len(e) == 0 || e[s.quick.cursor].label != "Flatte" {
		t.Fatalf("\"flatte theme\" picks %+v", e)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if th := d.Frame().Theme; th != nil {
		t.Fatal("Flatte's own left a theme on the frame")
	}
	if c, _ := loadSettingsForTest(path); c.Appearance.Theme != "" {
		t.Fatalf("Flatte's own saved %q", c.Appearance.Theme)
	}
}

// Cyberpunk is a Theme choice as Flatte ships it.
func TestCyberpunkIsAThemeChoice(t *testing.T) {
	t.Parallel()
	var st settingsState
	if !slices.Contains(st.themeChoices(), appearanceOption{"Cyberpunk", "cyberpunk"}) {
		t.Fatalf("choices %v", st.themeChoices())
	}
}
