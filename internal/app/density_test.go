package app

import (
	"testing"

	"github.com/lunguini/flatte"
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

	// + makes the text a point larger, in every style.
	def := theme.Default()
	nth(t, d, "[ + ]", 0)
	th = d.Frame().Theme
	if th == nil || th.Type.Body.Size != def.Type.Body.Size+1 || th.Type.Code.Size <= def.Type.Code.Size || th.Size != compact.Size {
		t.Fatalf("after +: body %+v code %+v", th.Type.Body, th.Type.Code)
	}
	// Any size can be typed (Enter takes it).
	s.settings.field = keyTextSize
	s.settings.size.SelectAll()
	typeText(d, "17.5")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if th := d.Frame().Theme; th == nil || th.Type.Body.Size != 17.5 {
		t.Fatalf("typed 17.5: %+v", th)
	}
	if c, _ := config.Load(path); c.Appearance.FontSize != 17.5 {
		t.Fatalf("saved %+v", c.Appearance)
	}
	if s.settings.size.Value != "17.5" {
		t.Errorf("field shows %q", s.settings.size.Value)
	}

	// Back to the defaults: nothing saved, the default design.
	nth(t, d, "Regular", 0)
	s.settings.field = keyTextSize
	s.settings.size.SelectAll()
	typeText(d, "13")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if th := d.Frame().Theme; th != nil {
		t.Fatalf("back to the defaults: %+v", th.Type.Body)
	}
	if c, _ := config.Load(path); c.Appearance != (config.Appearance{}) {
		t.Fatalf("defaults saved as %+v, want them left out", c.Appearance)
	}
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
	setTextPoints(&a, 99)
	if a.FontSize != config.MaxFontSize {
		t.Errorf("set 99: %v", a.FontSize)
	}
}
