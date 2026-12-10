package extension

import (
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"

	"github.com/lunguini/flatte/theme"
)

// Theme is a color theme an importer converted: its label, whether it is
// a dark one, and the colors it chose by Flatte scheme role (the
// theme.SchemeColors field names, "#rrggbb"). Problems are the contrast
// pairs the scheme's conform step could not lift to Flatte's floors, as
// theme.Problem says them; Notes what was skipped.
type Theme struct {
	Label    string            `json:"label"`
	Dark     bool              `json:"dark"`
	Colors   map[string]string `json:"colors"`
	Problems []string          `json:"problems,omitempty"`
}

// schemeRoles are theme.SchemeColors' fields by name: the one table a
// Theme's colors are written and read through.
var schemeRoles = []struct {
	name string
	of   func(*theme.SchemeColors) *color.NRGBA
}{
	{"Canvas", func(c *theme.SchemeColors) *color.NRGBA { return &c.Canvas }},
	{"Chrome", func(c *theme.SchemeColors) *color.NRGBA { return &c.Chrome }},
	{"Content", func(c *theme.SchemeColors) *color.NRGBA { return &c.Content }},
	{"Field", func(c *theme.SchemeColors) *color.NRGBA { return &c.Field }},
	{"Raised", func(c *theme.SchemeColors) *color.NRGBA { return &c.Raised }},
	{"Text", func(c *theme.SchemeColors) *color.NRGBA { return &c.Text }},
	{"TextSecondary", func(c *theme.SchemeColors) *color.NRGBA { return &c.TextSecondary }},
	{"TextMuted", func(c *theme.SchemeColors) *color.NRGBA { return &c.TextMuted }},
	{"Accent", func(c *theme.SchemeColors) *color.NRGBA { return &c.Accent }},
	{"Info", func(c *theme.SchemeColors) *color.NRGBA { return &c.Info }},
	{"Success", func(c *theme.SchemeColors) *color.NRGBA { return &c.Success }},
	{"Warning", func(c *theme.SchemeColors) *color.NRGBA { return &c.Warning }},
	{"Danger", func(c *theme.SchemeColors) *color.NRGBA { return &c.Danger }},
	{"Keyword", func(c *theme.SchemeColors) *color.NRGBA { return &c.Keyword }},
	{"Type", func(c *theme.SchemeColors) *color.NRGBA { return &c.Type }},
	{"Function", func(c *theme.SchemeColors) *color.NRGBA { return &c.Function }},
	{"String", func(c *theme.SchemeColors) *color.NRGBA { return &c.String }},
	{"Number", func(c *theme.SchemeColors) *color.NRGBA { return &c.Number }},
	{"Constant", func(c *theme.SchemeColors) *color.NRGBA { return &c.Constant }},
	{"Comment", func(c *theme.SchemeColors) *color.NRGBA { return &c.Comment }},
	{"Operator", func(c *theme.SchemeColors) *color.NRGBA { return &c.Operator }},
	{"Tag", func(c *theme.SchemeColors) *color.NRGBA { return &c.Tag }},
	{"Attribute", func(c *theme.SchemeColors) *color.NRGBA { return &c.Attribute }},
}

// Scheme is t's colors as a Flatte scheme's one appearance.
func (t Theme) Scheme() theme.SchemeColors {
	var c theme.SchemeColors
	for _, r := range schemeRoles {
		if v, ok := parseColor(t.Colors[r.name]); ok {
			*r.of(&c) = v
		}
	}
	return c
}

// Flatte is t as a Flatte theme: its one palette in both appearances (a
// theme is drawn as its author made it whatever the system's), derived
// and conformed to the contrast floors as a scheme of that appearance.
func (t Theme) Flatte() theme.Theme {
	c := t.Scheme()
	if t.Dark {
		th := theme.Scheme{Dark: c}.Theme()
		th.Light = th.Dark
		return th
	}
	th := theme.Scheme{Light: c}.Theme()
	th.Dark = th.Light
	return th
}

// found is what an importer read of a theme, by scheme role, before the
// roles it left out are filled in (finish).
type found map[string]color.NRGBA

// set records c for role unless one is already there (importers try their
// sources in order, the best first).
func (f found) set(role string, c color.NRGBA, ok bool) {
	if _, have := f[role]; !have && ok {
		f[role] = c
	}
}

// finish is the theme the colors make: the surfaces and text shades the
// source left out derived from the editor's ground and text, translucent
// colors flattened onto that ground, dark told by the ground when the
// source did not say, and the pairs the conform step still leaves below
// the floors noted.
func (f found) finish(label string, dark *bool) (Theme, error) {
	content, ok := f["Content"]
	if !ok {
		return Theme{}, fmt.Errorf("theme %q has no editor background", label)
	}
	content.A = 0xff
	f["Content"] = content
	isDark := luminance(content) < 0.4
	if dark != nil {
		isDark = *dark
	}
	ink := theme.Hex("#ffffff")
	if !isDark {
		ink = theme.Hex("#000000")
	}
	if _, ok := f["Text"]; !ok {
		f["Text"] = theme.Mix(content, ink, 0.85)
	}
	text := theme.Over(f["Text"], content)
	// The ground steps darker than the editor in both appearances, as
	// Flatte's own does; text shades step toward the ground.
	f.set("Chrome", theme.Mix(content, theme.Hex("#000000"), 0.08), true)
	f.set("Canvas", f["Chrome"], true)
	f.set("Field", content, true)
	f.set("Raised", content, true)
	f.set("TextSecondary", theme.Mix(text, content, 0.25), true)
	f.set("TextMuted", theme.Mix(text, content, 0.45), true)
	f.set("Accent", f["Function"], f["Function"] != (color.NRGBA{}))
	f.set("Accent", theme.Hex("#3574f0"), true)
	f.set("Success", theme.Hex("#3f9142"), true)
	f.set("Warning", theme.Hex("#b07d12"), true)
	f.set("Danger", theme.Hex("#d1453b"), true)
	t := Theme{Label: label, Dark: isDark, Colors: map[string]string{}}
	for _, r := range schemeRoles {
		c, ok := f[r.name]
		if !ok {
			continue
		}
		if c.A < 0xff { // a wash over the ground, as the source draws it
			c = theme.Over(c, content)
		}
		t.Colors[r.name] = hexOf(c)
	}
	for _, p := range t.Flatte().Check() {
		if p.Appearance == "dark" { // the one palette, checked once
			t.Problems = append(t.Problems, p.String())
		}
	}
	return t, nil
}

// parseColor reads a color as themes write it: "#rgb", "#rgba",
// "#rrggbb", "#rrggbbaa", with or without the "#"; ok is false for
// anything else (a named color, a reference).
func parseColor(s string) (color.NRGBA, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	switch len(s) {
	case 3, 4:
		var b strings.Builder
		for i := range len(s) {
			b.WriteByte(s[i])
			b.WriteByte(s[i])
		}
		s = b.String()
	}
	if len(s) == 6 {
		s += "ff"
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if len(s) != 8 || err != nil {
		return color.NRGBA{}, false
	}
	return color.NRGBA{uint8(v >> 24), uint8(v >> 16), uint8(v >> 8), uint8(v)}, true
}

// hexOf is c as "#rrggbb" (opaque) or "#rrggbbaa".
func hexOf(c color.NRGBA) string {
	if c.A == 0xff {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)
}

// luminance is c's relative luminance, 0 (black) to 1 (white).
func luminance(c color.NRGBA) float64 {
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

// chroma is how colorful c is, 0 (grey) to 1.
func chroma(c color.NRGBA) float64 {
	hi := max(c.R, c.G, c.B)
	lo := min(c.R, c.G, c.B)
	return float64(hi-lo) / 255
}

// firstColorful is the first of cs with a color in it and some hue (a
// grey button background makes a poor accent), else the first with a
// color at all.
func firstColorful(cs ...string) (color.NRGBA, bool) {
	var first *color.NRGBA
	for _, s := range cs {
		c, ok := parseColor(s)
		if !ok {
			continue
		}
		if chroma(c) >= 0.15 {
			return c, true
		}
		if first == nil {
			first = &c
		}
	}
	if first != nil {
		return *first, true
	}
	return color.NRGBA{}, false
}
