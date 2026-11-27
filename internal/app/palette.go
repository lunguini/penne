package app

import (
	"image/color"

	"github.com/lunguini/penne/internal/fonts"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/theme"
)

// defaultTheme is Flatte's design system, for hosts that report no theme
// of their own (an unthemed terminal).
var defaultTheme = withShippedFonts(theme.Default())

// withShippedFonts is th with Penne's own monospaced font (fonts.Mono) for
// code and terminals, which the window registers whether or not the Mac
// has it installed.
func withShippedFonts(th theme.Theme) theme.Theme {
	th.MonoFont = fonts.Mono
	return th
}

// palette is the design palette the view draws in: the host's (a window's
// theme, a themed terminal's), else the default theme in the host's
// appearance (dark when a terminal cannot tell).
func palette(ctx flatte.RenderContext) *theme.Palette {
	if ctx.Palette != nil {
		return ctx.Palette
	}
	return defaultTheme.Palette(ctx.Appearance.Dark())
}

// darkPalette and lightPalette are the default theme's, for tests and
// callers outside a frame.
func darkPalette() *theme.Palette  { return defaultTheme.Palette(true) }
func lightPalette() *theme.Palette { return defaultTheme.Palette(false) }

// fg is a cell style in a palette color.
func fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

// bg is a cell style on a palette color.
func bg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Background(c) }
