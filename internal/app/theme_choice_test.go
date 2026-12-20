package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/config"
)

// A theme chosen in Settings colors the whole frame, terminals included,
// and is saved by name; Flatte's own saves nothing and leaves the frame on
// the default design. Kept serial: the terminal test host shares one cell
// palette.
func TestThemeSwitchesLive(t *testing.T) {
	path := freshSettings(t)
	d, _ := editing(t, "long.txt", settingsAt(path))
	d.Send(cmdKey(','))
	d.Resize(120, 60)
	s := d.State()
	if th := d.Frame().Theme; th != nil {
		t.Fatal("a theme by default")
	}
	nth(t, d, "Flatte ▾", 0)
	if c := &s.settings.themeChoice; !c.IsOpen() || c.Highlighted() != 0 {
		t.Fatalf("theme dropdown: open %v at %d", c.IsOpen(), c.Highlighted())
	}
	nth(t, d, "Gruvbox", 0)
	want, _ := theme.ByName("gruvbox")
	th := d.Frame().Theme
	if th == nil || th.Light.Content != want.Light.Content || th.Dark.Syntax != want.Dark.Syntax {
		t.Fatal("the frame is not in Gruvbox")
	}
	if th.MonoFont != defaultTheme.MonoFont {
		t.Error("a theme dropped Penne's shipped code font")
	}
	if c, err := loadSettingsForTest(path); err != nil || c.Appearance.Theme != "gruvbox" {
		t.Fatalf("saved %+v %v", c.Appearance, err)
	}
	if got := d.State().terms.palette; got != *want.Palette(d.State().appearance.Dark()) {
		t.Error("terminals were not repainted in the theme")
	}
	// Density rides on the theme.
	nth(t, d, "Compact", 0)
	if th := d.Frame().Theme; th == nil || th.Dark.Content != want.Dark.Content || th.Size != theme.Default().With(theme.Seeds{Density: theme.Compact}).Size {
		t.Fatal("density did not apply over the theme")
	}
	nth(t, d, "Regular", 0)
	// Flatte's own goes back to no theme and saves nothing; the keyboard
	// chooses too.
	nth(t, d, "Gruvbox ▾", 0)
	d.Send(flatte.KeyEvent{Key: flatte.KeyUp}) // the popup opens on Gruvbox, two below Flatte
	d.Send(flatte.KeyEvent{Key: flatte.KeyUp})
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter})
	d.Settle() // the save runs off the loop
	if th := d.Frame().Theme; th != nil {
		t.Fatal("Flatte's own left a theme on the frame")
	}
	if c, _ := loadSettingsForTest(path); c.Appearance.Theme != "" {
		t.Fatalf("Flatte's own saved %q", c.Appearance.Theme)
	}
	if got := d.State().terms.palette; got != *defaultTheme.Palette(d.State().appearance.Dark()) {
		t.Error("terminals kept the old theme")
	}
}

// A settings file's theme is read case-blind; an unknown name is Flatte's
// own (no theme on the frame, the dropdown on Flatte).
func TestThemeFromSettingsFile(t *testing.T) {
	t.Parallel()
	if th := themeFor(config.Appearance{Theme: " Solarized "}); th == nil {
		t.Fatal("a named theme gave no design")
	} else if want, _ := theme.ByName("solarized"); th.Light.Canvas != want.Light.Canvas {
		t.Fatal("not Solarized")
	}
	if th := themeFor(config.Appearance{Theme: "no-such-theme"}); th != nil {
		t.Fatal("an unknown theme gave a design")
	}
	s := testState(t, t.TempDir())
	s.settings.cfg.Appearance.Theme = "no-such-theme"
	s.syncThemeChoice()
	if got := s.settings.themeChoice.Value(); got != "Flatte" {
		t.Fatalf("unknown theme shows %q", got)
	}
	s.settings.cfg.Appearance.Theme = "Catppuccin"
	s.syncThemeChoice()
	if got := s.settings.themeChoice.Value(); got != "Catppuccin" {
		t.Fatalf("Catppuccin shows %q", got)
	}
}

// The options are Flatte's built-ins, Flatte's own first and saved as "".
func TestThemeOptions(t *testing.T) {
	t.Parallel()
	if len(themeOptions) != len(theme.Builtin()) || themeOptions[0] != (appearanceOption{"Flatte", ""}) {
		t.Fatalf("options %+v", themeOptions)
	}
}

// A chosen theme's panes sit on its own content surface, in an opaque
// window; a translucent one keeps the shade (it darkens the blur), and so
// does Flatte's own theme (Penne's look). Every surface follows the fill:
// files, agents, the editor under its tabs, the rail's buttons.
func TestThemedPanesOnTheSchemesContent(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	if s.paneFill() != layout.FillShade {
		t.Fatal("Flatte's own panes are not shaded")
	}
	s.settings.cfg.Appearance.Theme = "gruvbox"
	if s.paneFill() != layout.FillContent || s.paneBox().Fill != layout.FillContent || s.underTabs().Fill != layout.FillContent {
		t.Fatal("a scheme's panes are not on its content")
	}
	if c := s.treePane(160, true).(layout.Col); c.Box.Fill != layout.FillContent {
		t.Errorf("files pane %+v", c.Box)
	}
	if b := s.railButton("x", layout.IconGear, "", true).(layout.Row); b.Box.Fill != layout.FillContent {
		t.Errorf("rail button %+v", b.Box)
	}
	s.settings.cfg.Appearance.Translucency = config.TranslucencyFaint
	if s.paneFill() != layout.FillShade {
		t.Fatal("a translucent window lost the shade")
	}
}

// The theme's dropdown searches: typing narrows it, Enter takes the one
// highlighted, and it is saved. Kept serial: the terminal test host shares
// one cell palette.
func TestThemeDropdownSearches(t *testing.T) {
	path := freshSettings(t)
	d, _ := editing(t, "long.txt", settingsAt(path))
	d.Send(cmdKey(','))
	d.Resize(120, 60)
	s := d.State()
	nth(t, d, "Flatte ▾", 0)
	typeText(d, "isl")
	if got := s.settings.themeChoice.Shown(); len(got) != 1 || themeOptions[got[0]].value != "islands" {
		t.Fatalf("searching isl shows %v:\n%s", got, frameText(d.Frame()))
	}
	if !strings.Contains(frameText(d.Frame()), "isl") {
		t.Errorf("the query is not drawn:\n%s", frameText(d.Frame()))
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter})
	d.Settle()
	if s.settings.themeChoice.IsOpen() || s.settings.cfg.Appearance.Theme != "islands" {
		t.Fatalf("Enter chose %q", s.settings.cfg.Appearance.Theme)
	}
	if c, _ := loadSettingsForTest(path); c.Appearance.Theme != "islands" {
		t.Fatalf("saved %q", c.Appearance.Theme)
	}
	// Escape closes without choosing, and a press elsewhere does too.
	nth(t, d, "Islands ▾", 0)
	typeText(d, "gru")
	d.Send(flatte.KeyEvent{Key: flatte.KeyEscape})
	if s.settings.themeChoice.IsOpen() || s.settings.cfg.Appearance.Theme != "islands" {
		t.Fatal("Escape chose or kept the dropdown open")
	}
	nth(t, d, "Islands ▾", 0)
	nth(t, d, "Search settings", 0)
	if s.settings.themeChoice.IsOpen() {
		t.Fatal("a press elsewhere left the dropdown open")
	}
}

// A keymap chosen from its dropdown is saved (it was applied but never
// written to the settings file).
func TestKeymapChoiceIsSaved(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	d, _ := editing(t, "long.txt", settingsAt(path))
	s := d.State()
	fx := flatte.Effects[State]{}
	s.openTab(settingsTab, true, fx)
	s.showGroup("keyboard", fx)
	d.Frame()
	s.dropdownEvent(flatte.MouseEvent{Target: setPrefix + keyKeymap, Button: flatte.MouseLeft, Action: flatte.MousePress}, fx)
	s.settings.keymap.MoveDown()
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter})
	d.Settle()
	want := s.settings.cfg.Keymap.Preset
	if want == "" {
		t.Fatal("no preset chosen")
	}
	if c, _ := loadSettingsForTest(path); c.Keymap.Preset != want {
		t.Fatalf("saved preset %q, chose %q", c.Keymap.Preset, want)
	}
}

func TestSelectionEdgePreference(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	d, _ := onSettings(t, "appearance", settingsAt(path))
	const id = setPrefix + keySelectionEdge
	st := &d.State().settings
	before := *st.frameTheme(true)
	if before.HideSelectionEdge {
		t.Fatal("hidden by default")
	}
	clickID(t, d, id)
	after := *st.frameTheme(true)
	if !after.HideSelectionEdge {
		t.Fatal("edge still on")
	}
	after.HideSelectionEdge = false
	if before != after {
		t.Fatal("switch changed other theme properties")
	}
	if !saved(t, path).Appearance.HideSelectionEdge {
		t.Fatal("preference not saved")
	}
	next, _ := onSettings(t, "appearance", settingsAt(path))
	if !next.State().settings.frameTheme(true).HideSelectionEdge {
		t.Fatal("edge returned after reload")
	}
	clickID(t, next, id+resetSuffix)
	if saved(t, path).Appearance.HideSelectionEdge || next.State().settings.frameTheme(true).HideSelectionEdge {
		t.Fatal("reset did not restore the edge")
	}
}

func TestDuetAliasKeepsDefaultChoice(t *testing.T) {
	if themeKey("Duet") != "" || themeKey("Blue") != "blue" {
		t.Fatal("theme chooser lost the default alias or the previous palette")
	}
}
