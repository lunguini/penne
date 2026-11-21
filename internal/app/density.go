package app

import (
	"math"
	"strconv"

	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/config"
)

// appearanceOption is one choice of a Settings segmented control: its
// label and the value saved.
type appearanceOption struct{ label, value string }

// The Density choices, in order; Regular is the middle one and saves
// nothing.
var densityOptions = []appearanceOption{
	{"Compact", config.DensityCompact}, {"Regular", ""}, {"Comfortable", config.DensityComfortable},
}

// themeFor is the design for a's density and text size: Flatte's default
// with the density's spacing and sizes and every type style scaled so body
// text is the chosen size; nil when both are the default (the frame keeps
// the default design).
func themeFor(a config.Appearance) *theme.Theme {
	var d theme.Density
	switch a.Density {
	case config.DensityCompact:
		d = theme.Compact
	case config.DensityComfortable:
		d = theme.Comfortable
	}
	scale := 1.0
	if pt := a.TextPoints(); pt > 0 {
		scale = pt / defaultTextPoints()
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

// defaultTextPoints is the design's body text size, what "default" means.
func defaultTextPoints() float64 { return defaultTheme.Type.Body.Size }

// textPointsShown is a's text size in points as the page shows it.
func textPointsShown(a config.Appearance) float64 {
	if pt := a.TextPoints(); pt > 0 {
		return pt
	}
	return defaultTextPoints()
}

// setTextPoints makes pt (clamped) the text size, saving nothing for the
// design's own size.
func setTextPoints(a *config.Appearance, pt float64) {
	pt = min(max(halfPoints(pt), config.MinFontSize), config.MaxFontSize)
	a.TextSize = ""
	a.FontSize = pt
	if pt == defaultTextPoints() {
		a.FontSize = 0
	}
}

// halfPoints rounds to the nearest half point.
func halfPoints(v float64) float64 { return math.Round(v*2) / 2 }

// formatPoints writes pt without a needless ".0" (13, 13.5).
func formatPoints(pt float64) string { return strconv.FormatFloat(pt, 'f', -1, 64) }
