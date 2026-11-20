package app

import (
	"testing"

	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/config"
)

// Density and text size switch live from Settings: the next frame carries
// the design with the chosen spacing and sizes or type, and both are
// saved. Regular for both leaves the frame on the default design.
func TestDensityAndTextSizeSwitchLive(t *testing.T) {
	path := freshSettings(t)
	d, _ := editing(t, "long.txt")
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
	nth(t, d, "Large", 0)
	th = d.Frame().Theme
	def := theme.Default()
	if th == nil || th.Type.Body.Size <= def.Type.Body.Size || th.Type.Code.Size <= def.Type.Code.Size || th.Size != compact.Size {
		t.Fatalf("after Large: type %+v sizes %+v", th.Type.Body, th.Size)
	}
	nth(t, d, "Regular", 0) // density
	nth(t, d, "Regular", 1) // text size
	if th := d.Frame().Theme; th != nil {
		t.Fatalf("back to regular: %+v", th.Size)
	}
	if c, _ := config.Load(path); c.Appearance != (config.Appearance{}) {
		t.Fatalf("regular saved as %+v, want the defaults left out", c.Appearance)
	}
}

// Unknown values in the file read as regular.
func TestUnknownDensityIsRegular(t *testing.T) {
	a := config.Appearance{Density: "huge", TextSize: "tiny"}
	if themeFor(a) != nil {
		t.Fatal("unknown values changed the design")
	}
}
