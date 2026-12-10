package app

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/syntax"
)

// Indent guides: a thin vertical line at each indent level of the leading
// whitespace of code, the one of the block the caret is in drawn a step
// stronger. They are cells of the code's own text (renderStyled puts the
// glyph where a space or a tab's first cell was), so the caret, clicks and
// selections need nothing: the text never holds them.

// guideGlyph is the guide: a hairline at its cell's left edge.
const guideGlyph = "▏"

// guideReach is how many lines past the view the blank lines' neighbours
// are looked for.
const guideReach = 200

// guide is a guide at display column col of a line; strong for the caret's
// block.
type guide struct {
	col    int
	strong bool
}

// guideStylesOf are the guide colors of a palette: the divider's hairline,
// and a step toward the muted text for the caret's block.
func guideStylesOf(p *theme.Palette) (quiet, strong color.Color) {
	return p.Divider, theme.Mix(p.Divider, p.TextMuted, 0.65)
}

// guidesOn reports whether view v draws indent guides: the setting, a
// code language (Markdown shown live and plain text have none), no soft
// wrap, and not a large file.
func (v paneView) guidesOn() bool {
	s, f := v.state, v.file
	return !s.settings.cfg.Editor.NoIndentGuides && f.ready() && !f.light() && !v.live() && !v.softWrap() &&
		syntax.IndentFor(f.lang).Opens != ""
}

// indentGuides are the guides of each line in lines (those in view): a
// line has one per level of its indentation, a blank line the fewest its
// neighbours have so a block's guides run unbroken through it.
func (v paneView) indentGuides(lines []int) map[int][]guide {
	if !v.guidesOn() || len(lines) == 0 {
		return nil
	}
	s, d := v.state, v.file.doc
	tabs := s.tabStops()
	unit := indentWidth(fileIndentUnit(d.Text(), s.indentUnits()), tabs)
	if unit <= 0 {
		return nil
	}
	level := func(i int) (n int, blank bool) {
		line := d.Line(i)
		if strings.TrimSpace(line) == "" {
			return 0, true
		}
		return tabs.DisplayCol(line, editor.IndentEnd(line)) / unit, false
	}
	// A blank line's level is the least of the nearest code lines'.
	around := func(i, step int) int {
		for k := 0; k < guideReach; k++ {
			i += step
			if i < 0 || i >= d.Lines() {
				return 0
			}
			if n, blank := level(i); !blank {
				return n
			}
		}
		return 0
	}
	levels := make(map[int]int, len(lines))
	for _, i := range lines {
		n, blank := level(i)
		if blank {
			n = min(around(i, -1), around(i, 1))
		}
		levels[i] = n
	}
	// The caret's block: its line's last guide, over the lines in view that
	// stay as deep as it.
	active, lo, hi := -1, 0, -1
	cursor := d.Cursor().Line
	if n, ok := levels[cursor]; ok && n > 0 {
		active, lo, hi = n-1, cursor, cursor
		for k := indexOfLine(lines, cursor) - 1; k >= 0 && levels[lines[k]] >= n; k-- {
			lo = lines[k]
		}
		for k := indexOfLine(lines, cursor) + 1; k < len(lines) && levels[lines[k]] >= n; k++ {
			hi = lines[k]
		}
	}
	out := make(map[int][]guide, len(lines))
	for _, i := range lines {
		for k := 0; k < levels[i]; k++ {
			out[i] = append(out[i], guide{col: k * unit, strong: k == active && i >= lo && i <= hi})
		}
	}
	return out
}

func indexOfLine(lines []int, line int) int {
	for k, i := range lines {
		if i == line {
			return k
		}
	}
	return -1
}

// indentWidth is the display columns one level of unit takes.
func indentWidth(unit string, tabs editor.Tabs) int {
	if strings.HasPrefix(unit, "\t") {
		return tabs.Width()
	}
	return len(unit)
}

// guideOf is the guide at display column col of guides, if any.
func guideOf(guides []guide, col int) (guide, bool) {
	for _, g := range guides {
		if g.col == col {
			return g, true
		}
	}
	return guide{}, false
}

// blankGuides is the text of a line with nothing on it but its guides: its
// cells up to the last, each a guide or a blank in the line's own fill.
func blankGuides(guides []guide, st codeStyle) string {
	last := guides[len(guides)-1].col
	var b strings.Builder
	for col := 0; col <= last; col++ {
		if g, ok := guideOf(guides, col); ok {
			b.WriteString(st.guideStyle(g, lipgloss.Style{}).Render(guideGlyph))
		} else {
			b.WriteString(" ")
		}
	}
	return b.String()
}

// guideStyle is base with the guide's color as its foreground.
func (st codeStyle) guideStyle(g guide, base lipgloss.Style) lipgloss.Style {
	c := st.guide
	if g.strong {
		c = st.guideOn
	}
	if st.line != nil && !filled(base) {
		base = base.Background(st.line)
	}
	return base.Foreground(c)
}
