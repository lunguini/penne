package app

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/config"
)

// glassRect is the Translucency slider on screen.
func glassSliderRect(t *testing.T, d *flatest.Driver[State]) (x0, x1, y int) {
	t.Helper()
	r, ok := onScreen(d)[setPrefix+keyTranslucency]
	if !ok || r.W == 0 {
		t.Fatalf("no slider on screen:\n%s", frameText(d.Frame()))
	}
	if hit := hitAt(d, r.X, r.Y); hit != setPrefix+keyTranslucency {
		t.Fatalf("a press on the slider hits %q", hit)
	}
	return r.X, r.X + r.W - 1, r.Y
}

// pressGlassAt presses the slider at fraction fx of its track, from the
// pointer's arrival to the release.
func pressGlassAt(t *testing.T, d *flatest.Driver[State], fx float64) {
	t.Helper()
	x0, x1, y := glassSliderRect(t, d)
	x := x0 + int(fx*float64(x1-x0)+0.5)
	d.Send(flatte.MouseEvent{X: x, Y: y, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
}

func openAppearance(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	if !d.State().settingsShown() {
		d.Send(cmdKey(','))
		d.Resize(120, 50)
	}
	d.Settle()
	d.State().showGroup("appearance", flatte.Effects[State]{})
	d.Settle()
}

// The Translucency slider: a press sets the level under the pointer and
// saves it, the window following; a drag shows each level it passes
// before the release saves the last; ← and → step it, kept within Off and
// Strong; Esc or a press elsewhere takes the keyboard back.
func TestTranslucencySliderLive(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	d, _ := editing(t, "long.txt", settingsAt(path))
	s := d.State()
	if d.Frame().TranslucencyLevel() != 0 {
		t.Fatal("translucent by default")
	}
	openAppearance(t, d)
	if !strings.Contains(frameText(d.Frame()), "Off") {
		t.Fatalf("the level's name does not show:\n%s", frameText(d.Frame()))
	}

	pressGlassAt(t, d, 1)
	if c, err := loadSettingsForTest(path); err != nil || c.Appearance.Translucency != config.TranslucencyStrong {
		t.Fatalf("saved %+v %v", c.Appearance, err)
	}
	if got := d.Frame().TranslucencyLevel(); got != 1 {
		t.Fatalf("the frame's level %v, want 1", got)
	}
	if !strings.Contains(frameText(d.Frame()), "Strong") {
		t.Fatal("the name does not say Strong")
	}

	// A drag from Off: the window shows Subtle mid-way, before the release.
	x0, x1, y := glassSliderRect(t, d)
	d.Send(flatte.MouseEvent{X: x0, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if got := d.Frame().TranslucencyLevel(); got != 0 {
		t.Fatalf("pressed at Off, the frame is at %v", got)
	}
	d.Send(flatte.MouseEvent{X: (x0 + x1 + 1) / 2, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Settle()
	if got := d.Frame().TranslucencyLevel(); got != 0.5 || !strings.Contains(frameText(d.Frame()), "Subtle") {
		t.Fatalf("mid-drag the frame is at %v", got)
	}
	if c, _ := loadSettingsForTest(path); c.Appearance.Translucency != config.TranslucencyStrong {
		t.Fatalf("saved before the release: %+v", c.Appearance)
	}
	d.Send(flatte.MouseEvent{X: x1 + 30, Y: y + 5, Button: flatte.MouseLeft, Action: flatte.MouseMotion}) // off the slider, still held
	d.Settle()
	if got := s.settings.cfg.Appearance.Translucency; got != config.TranslucencyStrong {
		t.Fatalf("dragged past the end: %q", got)
	}
	d.Send(flatte.MouseEvent{X: x0 + 4, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{X: x0 + 4, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
	if c, _ := loadSettingsForTest(path); c.Appearance.Translucency != config.TranslucencyFaint {
		t.Fatalf("the release saved %+v", c.Appearance)
	}
	d.Send(flatte.MouseEvent{X: x1, Y: y, Action: flatte.MouseMotion}) // no longer held
	d.Settle()
	if got := s.settings.cfg.Appearance.Translucency; got != config.TranslucencyFaint {
		t.Fatalf("moved after the release: %q", got)
	}

	// The keyboard, after the press gave it to the slider.
	for _, step := range []struct {
		k    flatte.Key
		want string
	}{{flatte.KeyRight, config.TranslucencySubtle}, {flatte.KeyRight, config.TranslucencyMedium}, {flatte.KeyLeft, config.TranslucencySubtle},
		{flatte.KeyLeft, config.TranslucencyFaint}, {flatte.KeyLeft, ""}, {flatte.KeyLeft, ""}} {
		d.Send(key(step.k))
		d.Settle()
		if c, _ := loadSettingsForTest(path); c.Appearance.Translucency != step.want {
			t.Fatalf("after %v: saved %q, want %q", step.k, c.Appearance.Translucency, step.want)
		}
	}
	if d.Frame().TranslucencyLevel() != 0 {
		t.Fatal("Off is not opaque")
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(key(flatte.KeyRight))
	d.Settle()
	if s.settings.cfg.Appearance.Translucency != "" {
		t.Fatal("→ stepped the slider after Esc")
	}
	pressGlassAt(t, d, 0.75)
	if s.settings.cfg.Appearance.Translucency != config.TranslucencyMedium {
		t.Fatalf("a press at three quarters: %q", s.settings.cfg.Appearance.Translucency)
	}
	nth(t, d, "Density", 0) // a press elsewhere on the page
	d.Send(key(flatte.KeyRight))
	d.Settle()
	if s.settings.cfg.Appearance.Translucency != config.TranslucencyMedium {
		t.Fatal("→ stepped the slider after a press elsewhere")
	}
}

// A file with the old switch on opens at Strong; the next change writes
// the level in its place, and a reset removes both.
func TestTranslucentSwitchMigratesToStrong(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	writeSettings(t, path, "{\"appearance\": {\"translucent\": true}}\n")
	d, _ := editing(t, "long.txt", settingsAt(path))
	if got := d.Frame().TranslucencyLevel(); got != 1 {
		t.Fatalf("the old switch: level %v, want 1", got)
	}
	openAppearance(t, d)
	if !strings.Contains(frameText(d.Frame()), "Strong") {
		t.Fatalf("the slider does not show Strong:\n%s", frameText(d.Frame()))
	}
	pressGlassAt(t, d, 0.75)
	got := readFile(t, "", path)
	if strings.Contains(got, "translucent\"") || !strings.Contains(got, "\"translucency\": \"medium\"") {
		t.Fatalf("file:\n%s", got)
	}
	s := d.State()
	clickID(t, d, setPrefix+keyTranslucency+resetSuffix)
	if a := s.settings.cfg.Appearance; a.Translucent || a.Translucency != "" || d.Frame().TranslucencyLevel() != 0 {
		t.Fatalf("after the reset: %+v", a)
	}
}

// The setting is found by the words people use for it.
func TestTranslucencySettingSearch(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	for _, q := range []string{"translucent", "transparency", "blur", "glass", "translucency"} {
		var found bool
		for _, def := range s.settingDefinitions() {
			found = found || def.key == keyTranslucency && def.matches(q)
		}
		if !found {
			t.Errorf("%q does not find Translucency", q)
		}
	}
}

// Off is opaque and the stops climb evenly to Strong, Flatte's most
// see-through readable tint; a value only the file has reads as Off.
func TestGlassAmounts(t *testing.T) {
	for _, tc := range []struct {
		a    config.Appearance
		want float64
	}{
		{config.Appearance{}, 0}, {config.Appearance{Translucency: config.TranslucencyFaint}, 0.25},
		{config.Appearance{Translucency: config.TranslucencySubtle}, 0.5}, {config.Appearance{Translucency: config.TranslucencyMedium}, 0.75},
		{config.Appearance{Translucency: config.TranslucencyStrong}, flatte.DefaultTranslucency}, {config.Appearance{Translucent: true}, 1},
		{config.Appearance{Translucency: "frosted"}, 0},
	} {
		if got := glassAmount(tc.a); got != tc.want {
			t.Errorf("%+v: %v, want %v", tc.a, got, tc.want)
		}
	}
}

// The Translucency row reads at a glance: the slider is as wide as its
// stops need, and the level's name stands on the same line just right of
// it, changing as the level does.
func TestTranslucencyRowShowsItsLevel(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt", settingsAt(freshSettings(t)))
	openAppearance(t, d)
	x0, x1, y := glassSliderRect(t, d)
	if w := x1 - x0 + 1; w != glassSliderCols {
		t.Errorf("slider %d columns wide, want %d", w, glassSliderCols)
	}
	for _, step := range []struct {
		fx   float64
		name string
	}{{0, "Off"}, {0.25, "Faint"}, {0.5, "Subtle"}, {0.75, "Medium"}, {1, "Strong"}} {
		pressGlassAt(t, d, step.fx)
		lines := strings.Split(frameText(d.Frame()), "\n")
		if y >= len(lines) {
			t.Fatalf("slider row %d of %d lines", y, len(lines))
		}
		i := strings.Index(lines[y], step.name)
		if col := utf8.RuneCountInString(lines[y][:max(i, 0)]); i < 0 || col <= x1 || col > x1+3 {
			t.Errorf("level %q at column %d of %q, want just right of the slider (column %d)", step.name, col, lines[y], x1)
		}
	}
}
