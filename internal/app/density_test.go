package app

import (
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/config"
)

// Density and text size switch live from Settings: the next frame carries
// the design with the chosen spacing and sizes or type, and both are
// saved. The defaults leave the frame on the default design.
func TestDensityAndTextSizeSwitchLive(t *testing.T) {
	path := freshSettings(t)
	d, _ := editing(t, "long.txt")
	s := d.State()
	if th := d.Frame().Theme; th != nil {
		t.Fatalf("a theme by default: %+v", th.Size)
	}
	d.Send(cmdKey(','))
	d.Resize(120, 60)
	nth(t, d, "Compact", 0)
	compact := theme.Default().With(theme.Seeds{Density: theme.Compact})
	th := d.Frame().Theme
	if th == nil || th.Size != compact.Size || th.Space != compact.Space {
		t.Fatalf("after Compact: %+v", th)
	}
	if c, err := config.Load(path); err != nil || c.Appearance.Density != config.DensityCompact {
		t.Fatalf("saved %+v %v", c.Appearance, err)
	}

	// The interface's + makes interface text a point larger; code stays.
	def := theme.Default()
	nth(t, d, "[ + ]", 0)
	th = d.Frame().Theme
	if th == nil || th.Type.Body.Size != def.Type.Body.Size+1 || th.Type.Code != def.Type.Code || th.Size != compact.Size {
		t.Fatalf("after interface +: body %+v code %+v", th.Type.Body, th.Type.Code)
	}
	// Code takes any size typed, apart from the interface.
	typeInto(d, keyCodeSize, "10.5")
	th = d.Frame().Theme
	if th == nil || th.Type.Code.Size != 10.5 || th.Type.Body.Size != def.Type.Body.Size+1 {
		t.Fatalf("code 10.5: body %+v code %+v", th.Type.Body, th.Type.Code)
	}
	if c, _ := config.Load(path); c.Appearance.CodeFontSize != 10.5 || c.Appearance.FontSize != def.Type.Body.Size+1 {
		t.Fatalf("saved %+v", c.Appearance)
	}
	if s.settings.codeSize.Value != "10.5" {
		t.Errorf("code field shows %q", s.settings.codeSize.Value)
	}
	// Fonts, each its own.
	typeInto(d, keyCodeFont, "JetBrains Mono")
	if th := d.Frame().Theme; th == nil || th.MonoFont != "JetBrains Mono" || th.Font != "" {
		t.Fatalf("code font: %+v", th)
	}

	// Back to the defaults: nothing saved, the default design.
	nth(t, d, "Regular", 0)
	typeInto(d, keyTextSize, "13")
	typeInto(d, keyCodeSize, "13")
	typeInto(d, keyCodeFont, "")
	if th := d.Frame().Theme; th != nil {
		t.Fatalf("back to the defaults: %+v", th.Type.Body)
	}
	if c, _ := config.Load(path); c.Appearance != (config.Appearance{}) {
		t.Fatalf("defaults saved as %+v, want them left out", c.Appearance)
	}
}

// typeInto replaces a Settings field's text and presses Enter.
func typeInto(d *flatest.Driver[State], key, text string) {
	s := d.State()
	s.settings.field = key
	s.settings.fieldOf(key).SelectAll()
	if text == "" {
		d.Send(flatte.KeyEvent{Key: flatte.KeyBackspace})
	} else {
		typeText(d, text)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter})
	d.Settle()
}

// Sizes stay in range; unknown values and the old presets read sensibly.
func TestTextSizeBounds(t *testing.T) {
	for _, tc := range []struct {
		a    config.Appearance
		want float64 // body size, 0: the default design
	}{
		{config.Appearance{Density: "huge", TextSize: "tiny"}, 0},
		{config.Appearance{FontSize: 40}, config.MaxFontSize},
		{config.Appearance{FontSize: 3}, config.MinFontSize},
		{config.Appearance{TextSize: config.TextLarge}, 15},
		{config.Appearance{TextSize: config.TextSmall}, 12},
		{config.Appearance{FontSize: 16, TextSize: config.TextSmall}, 16},
		{config.Appearance{CodeFontSize: 18}, 13}, // code alone: the interface keeps 13
	} {
		th := themeFor(tc.a)
		switch {
		case tc.want == 0 && th != nil:
			t.Errorf("%+v changed the design", tc.a)
		case tc.want != 0 && (th == nil || th.Type.Body.Size != tc.want):
			t.Errorf("%+v: %v, want body %v", tc.a, th, tc.want)
		}
	}
	var a config.Appearance
	uiSize.set(&a, 99)
	if a.FontSize != config.MaxFontSize {
		t.Errorf("set 99: %v", a.FontSize)
	}
	// The old Large preset sized code too; setting the interface size keeps
	// code where the preset had it.
	a = config.Appearance{TextSize: config.TextLarge}
	uiSize.set(&a, 14)
	if th := themeFor(a); th == nil || th.Type.Body.Size != 14 || th.Type.Code.Size != 15 {
		t.Errorf("from Large, interface 14: %+v", a)
	}
}
