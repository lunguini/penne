package app

import (
	"math"

	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/config"
)

// appearanceOption is one choice of a Settings segmented control: its
// label and the value saved.
type appearanceOption struct{ label, value string }

// The Density and Text size choices, in order; Regular is the middle one
// and saves nothing.
var (
	densityOptions = []appearanceOption{
		{"Compact", config.DensityCompact}, {"Regular", ""}, {"Comfortable", config.DensityComfortable},
	}
	textSizeOptions = []appearanceOption{
		{"Small", config.TextSmall}, {"Regular", ""}, {"Large", config.TextLarge},
	}
)

// Text size scales of the type, in points per point.
const (
	textSmallScale = 0.9
	textLargeScale = 1.15
)

// themeFor is the design for a's density and text size: Flatte's default
// with the density's spacing and sizes and the type scaled; nil when both
// are regular (the frame keeps the default design).
func themeFor(a config.Appearance) *theme.Theme {
	var d theme.Density
	switch a.Density {
	case config.DensityCompact:
		d = theme.Compact
	case config.DensityComfortable:
		d = theme.Comfortable
	}
	scale := 1.0
	switch a.TextSize {
	case config.TextSmall:
		scale = textSmallScale
	case config.TextLarge:
		scale = textLargeScale
	}
	if d == theme.Regular && scale == 1 {
		return nil
	}
	th := defaultTheme.With(theme.Seeds{Density: d})
	if scale != 1 {
		for _, spec := range []*theme.TextSpec{&th.Type.PageTitle, &th.Type.Title, &th.Type.Body, &th.Type.Meta, &th.Type.Caption, &th.Type.Code} {
			spec.Size = halfPoints(spec.Size * scale)
			spec.Line = halfPoints(spec.Line * scale)
		}
	}
	return &th
}

// halfPoints rounds to the nearest half point.
func halfPoints(v float64) float64 { return math.Round(v*2) / 2 }
