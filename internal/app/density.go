package app

import (
	"math"
	"strconv"
	"strings"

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

// themeOptions are Flatte's built-in themes as Theme choices, in their
// order; Flatte's own saves nothing. settingsState.themeChoices adds the
// packs' themes.
var themeOptions = func() []appearanceOption {
	var out []appearanceOption
	for _, n := range theme.Builtin() {
		v := n.Name
		if v == "flatte" {
			v = ""
		}
		out = append(out, appearanceOption{strings.ToUpper(n.Name[:1]) + n.Name[1:], v})
	}
	return out
}()

// themeKey is a theme name as the settings may hold it ("Nord ", "flatte")
// as themeOptions has it ("nord", "").
func themeKey(name string) string {
	k := strings.ToLower(strings.TrimSpace(name))
	if t, ok := theme.ByName(k); ok && t == theme.Default() {
		return ""
	}
	return k
}

// baseTheme is the built-in theme a names, with Penne's shipped fonts;
// the default for "" and a name Flatte does not know.
func baseTheme(a config.Appearance) (theme.Theme, bool) {
	th, ok := theme.ByName(a.Theme)
	if !ok || strings.TrimSpace(a.Theme) == "" || th == theme.Default() {
		return defaultTheme, false
	}
	return withShippedFonts(th), true
}

// themeFor is the design for a: the chosen theme with the density's
// spacing and sizes, the interface type scaled so body text is the chosen
// size, code at its own size, and the chosen fonts; nil when all are the
// defaults (the frame keeps the default design). Built-in themes only:
// settingsState.themeFor knows the packs' too.
func themeFor(a config.Appearance) *theme.Theme {
	base, themed := baseTheme(a)
	return designFor(a, base, themed)
}

// designFor is themeFor's design over base, the theme a names (themed:
// one other than the default).
func designFor(a config.Appearance, base theme.Theme, themed bool) *theme.Theme {
	var d theme.Density
	switch a.Density {
	case config.DensityCompact:
		d = theme.Compact
	case config.DensityComfortable:
		d = theme.Comfortable
	}
	ui, code := 1.0, 1.0
	if pt := a.TextPoints(); pt > 0 {
		ui = pt / defaultTextPoints()
	}
	if pt := a.CodePoints(); pt > 0 {
		code = pt / defaultCodePoints()
	}
	font, mono := strings.TrimSpace(a.Font), strings.TrimSpace(a.CodeFont)
	if d == theme.Regular && ui == 1 && code == 1 && font == "" && mono == "" && !themed {
		return nil
	}
	th := base.With(theme.Seeds{Density: d})
	for _, spec := range []*theme.TextSpec{&th.Type.PageTitle, &th.Type.Title, &th.Type.Body, &th.Type.Meta, &th.Type.Caption} {
		scaleSpec(spec, ui)
	}
	scaleSpec(&th.Type.Code, code)
	if font != "" {
		th.Font = font
	}
	if mono != "" {
		th.MonoFont = mono
	}
	return &th
}

func scaleSpec(spec *theme.TextSpec, k float64) {
	if k != 1 {
		spec.Size = halfPoints(spec.Size * k)
		spec.Line = halfPoints(spec.Line * k)
	}
}

// defaultTextPoints and defaultCodePoints are the design's body and code
// sizes, what "default" means.
func defaultTextPoints() float64 { return defaultTheme.Type.Body.Size }
func defaultCodePoints() float64 { return defaultTheme.Type.Code.Size }

// textSize is one of the two sizes Settings sets: the interface's or the
// code's.
type textSize struct {
	shown func(config.Appearance) float64 // what the page shows
	set   func(*config.Appearance, float64)
}

var (
	uiSize = textSize{
		shown: func(a config.Appearance) float64 { return orDefault(a.TextPoints(), defaultTextPoints()) },
		set: func(a *config.Appearance, pt float64) {
			// The old presets sized code too: keep code where it was.
			if a.TextSize != "" && a.CodeFontSize == 0 {
				a.CodeFontSize = a.CodePoints()
			}
			a.TextSize, a.FontSize = "", clampPoints(pt, defaultTextPoints())
		},
	}
	codeSize = textSize{
		shown: func(a config.Appearance) float64 { return orDefault(a.CodePoints(), defaultCodePoints()) },
		set: func(a *config.Appearance, pt float64) {
			a.CodeFontSize = clampPoints(pt, defaultCodePoints())
			if a.TextSize != "" && a.FontSize == 0 {
				a.FontSize = a.TextPoints()
				a.TextSize = ""
			}
		},
	}
)

func orDefault(pt, def float64) float64 {
	if pt > 0 {
		return pt
	}
	return def
}

// clampPoints is pt within range, half-point rounded; 0 (save nothing) for
// the default.
func clampPoints(pt, def float64) float64 {
	pt = min(max(halfPoints(pt), config.MinFontSize), config.MaxFontSize)
	if pt == def {
		return 0
	}
	return pt
}

// halfPoints rounds to the nearest half point.
func halfPoints(v float64) float64 { return math.Round(v*2) / 2 }

// formatPoints writes pt without a needless ".0" (13, 13.5).
func formatPoints(pt float64) string { return strconv.FormatFloat(pt, 'f', -1, 64) }
