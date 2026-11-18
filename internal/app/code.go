package app

import (
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"image/color"
	"slices"
	"sort"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/rivo/uniseg"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/syntax"
)

// codePalette colors code by syntax kind for one appearance. The palettes
// are deliberately quiet: keywords, strings, comments, and literals carry
// color; identifiers stay plain text so structure reads before decoration.
type codePalette struct {
	gutter, gutterCur lipgloss.Style // line numbers; the cursor's line's
	kinds             map[syntax.Kind]lipgloss.Style
}

func fg(hex string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(hex)) }

var (
	darkCode = codePalette{
		gutter: fg("#5c6370"), gutterCur: fg("#c8ccd4"),
		kinds: map[syntax.Kind]lipgloss.Style{
			syntax.KindKeyword:     fg("#c59cf0"),
			syntax.KindString:      fg("#9fd39a"),
			syntax.KindEscape:      fg("#f0b27a"),
			syntax.KindComment:     fg("#7a808a").Italic(true),
			syntax.KindNumber:      fg("#f0b27a"),
			syntax.KindConstant:    fg("#f0b27a"),
			syntax.KindType:        fg("#79c0f2"),
			syntax.KindFunction:    fg("#e8c97e"),
			syntax.KindBuiltin:     fg("#79c0f2"),
			syntax.KindProperty:    fg("#c8ccd4"),
			syntax.KindOperator:    fg("#9aa1ab"),
			syntax.KindPunctuation: fg("#8b929c"),
			syntax.KindTag:         fg("#f2958c"),
			syntax.KindAttribute:   fg("#e8c97e"),
			syntax.KindHeading:     fg("#79c0f2").Bold(true),
			syntax.KindLink:        fg("#79c0f2").Underline(true),
		},
	}
	lightCode = codePalette{
		gutter: fg("#a0a4ab"), gutterCur: fg("#3b3f45"),
		kinds: map[syntax.Kind]lipgloss.Style{
			syntax.KindKeyword:     fg("#8133d6"),
			syntax.KindString:      fg("#2c7a33"),
			syntax.KindEscape:      fg("#b35400"),
			syntax.KindComment:     fg("#848a93").Italic(true),
			syntax.KindNumber:      fg("#b35400"),
			syntax.KindConstant:    fg("#b35400"),
			syntax.KindType:        fg("#0b62a8"),
			syntax.KindFunction:    fg("#7a5b12"),
			syntax.KindBuiltin:     fg("#0b62a8"),
			syntax.KindProperty:    fg("#3b3f45"),
			syntax.KindOperator:    fg("#5f6670"),
			syntax.KindPunctuation: fg("#6b717a"),
			syntax.KindTag:         fg("#c0352b"),
			syntax.KindAttribute:   fg("#7a5b12"),
			syntax.KindHeading:     fg("#0b62a8").Bold(true),
			syntax.KindLink:        fg("#0b62a8").Underline(true),
		},
	}
)

func paletteFor(a flatte.Appearance) codePalette {
	if a.Dark() {
		return darkCode
	}
	return lightCode
}

// selectionStyles are the selection backgrounds: a muted accent that keeps
// syntax colors readable on top of it.
// matchStyles are find-match backgrounds: a warm tint that reads under
// syntax colors and stays distinct from the selection.
var matchStyles = map[bool]lipgloss.Style{
	true:  lipgloss.NewStyle().Background(lipgloss.Color("#4a4226")),
	false: lipgloss.NewStyle().Background(lipgloss.Color("#fbe9a8")),
}

var selectionStyles = map[bool]lipgloss.Style{
	true:  lipgloss.NewStyle().Background(lipgloss.Color("#2c3f5a")),
	false: lipgloss.NewStyle().Background(lipgloss.Color("#cfe0f7")),
}

// lineSel is what the selections cover on one line: byte ranges, whether a
// line break after the line is selected, and the byte columns of cursors
// other than the primary (drawn as cells where there is one hardware caret).
type lineSel struct {
	ranges [][2]int
	eol    bool
	carets []int
	marks  [][2]int // find matches, highlighted under the selection
}

// lineSelections maps each visible line to its lineSel. Selections are in
// text order, so one pass covers them all.
func (s *State) lineSelections(first, end int, withCarets bool) map[int]lineSel {
	out := map[int]lineSel{}
	if s.find.open && s.find.key.path == s.file.path {
		ms := s.find.matches
		lo := sort.Search(len(ms), func(i int) bool { return ms[i].From.Line >= first })
		for _, m := range ms[lo:] {
			if m.From.Line >= end {
				break
			}
			ls := out[m.From.Line]
			ls.marks = append(ls.marks, [2]int{m.From.Col, m.To.Col})
			out[m.From.Line] = ls
		}
	}
	sels, primary := s.file.doc.Sels()
	for k, sel := range sels {
		if withCarets && k != primary && sel.Cursor.Line >= first && sel.Cursor.Line < end {
			ls := out[sel.Cursor.Line]
			ls.carets = append(ls.carets, sel.Cursor.Col)
			out[sel.Cursor.Line] = ls
		}
		if sel.Empty() {
			continue
		}
		from, to := sel.Range()
		for i := max(from.Line, first); i <= to.Line && i < end; i++ {
			ls := out[i]
			r := [2]int{0, len(s.file.doc.Line(i))}
			if i == from.Line {
				r[0] = from.Col
			}
			if i == to.Line {
				r[1] = to.Col
			}
			ls.ranges = append(ls.ranges, r)
			ls.eol = ls.eol || i < to.Line
			out[i] = ls
		}
	}
	return out
}

// codeStyle is how code is drawn for one appearance.
type codeStyle struct {
	kinds     map[syntax.Kind]lipgloss.Style
	selection lipgloss.Style
	match     lipgloss.Style // a find match's background
	caret     lipgloss.Style // a secondary cursor's cell, where carets are cells
	line      color.Color    // the cursor's line's background (nil: not this line)
}

// currentLine is the cursor's line's background: barely off the editor's,
// so it marks the line without competing with selections and matches.
var currentLine = map[bool]color.Color{
	true:  lipgloss.Color("#22252b"),
	false: lipgloss.Color("#f3f5f8"),
}

// codeLines renders the visible slice: a right-aligned gutter, then each
// line colored by its spans, with the selections' background. Secondary
// cursors are drawn as cells when withCarets (a terminal has one hardware
// caret); a window draws them as bars instead (see codeCarets). Code is a
// Text node — a monospace cell grid in every host (Labels use the UI font).
func (s *State) codeLines(a flatte.Appearance, withCarets bool) string {
	rows := s.editorRows
	if rows <= 0 {
		rows = maxRenderedLines
	}
	if s.file.frac > 0 {
		rows++ // the line the view is part way into at the bottom
	}
	pal := paletteFor(a)
	st := codeStyle{kinds: pal.kinds, selection: selectionStyles[a.Dark()], match: matchStyles[a.Dark()], caret: lipgloss.NewStyle().Reverse(true)}
	f := s.file
	end := min(f.scroll+rows, f.doc.Lines())
	sels := s.lineSelections(f.scroll, end, withCarets)
	gutterW := gutterWidth(f.doc.Lines()) - 4
	cursorLine := f.doc.Cursor().Line
	out := make([]string, 0, max(end-f.scroll, 0))
	for i := f.scroll; i < end; i++ {
		var spans []syntax.Span
		if f.colors != nil {
			spans = f.colors.Line(i)
		}
		gst, lst := pal.gutter, st
		if i == cursorLine {
			gst = pal.gutterCur
			if !f.doc.Multi() {
				lst.line = currentLine[a.Dark()]
			}
		}
		out = append(out, gst.Render(fmt.Sprintf(" %*d   ", gutterW, i+1))+fillLine(
			renderLine(f.doc.Line(i), spans, sels[i], lst), lst.line, s.editorBody.W-gutterW-4))
	}
	return strings.Join(out, "\n")
}

// renderLine expands tabs (by editor.Advance, so text and caret agree),
// styles each span, puts the selection background under selected bytes —
// plus one cell after the line when its break is selected — and draws
// secondary carets as styled cells (a caret at the line end as a styled
// space). Spans are byte ranges of the raw line, sorted and
// non-overlapping; malformed spans, and kinds the palette lacks, render
// plain.
func renderLine(line string, spans []syntax.Span, sel lineSel, st codeStyle) string {
	cuts := []int{0, len(line)}
	valid := spans[:0:0]
	pos := 0
	for _, sp := range spans {
		if sp.Start < pos || sp.End > len(line) || sp.Start >= sp.End {
			continue
		}
		valid = append(valid, sp)
		cuts = append(cuts, sp.Start, sp.End)
		pos = sp.End
	}
	clamp := func(x int) int { return min(max(x, 0), len(line)) }
	for i, r := range sel.ranges {
		sel.ranges[i] = [2]int{clamp(r[0]), clamp(r[1])}
		cuts = append(cuts, sel.ranges[i][0], sel.ranges[i][1])
	}
	for i, r := range sel.marks {
		sel.marks[i] = [2]int{clamp(r[0]), clamp(r[1])}
		cuts = append(cuts, sel.marks[i][0], sel.marks[i][1])
	}
	carets := map[int]bool{}
	for _, c := range sel.carets {
		c = clamp(c)
		carets[c] = true
		cuts = append(cuts, c)
	}
	slices.Sort(cuts)
	cuts = slices.Compact(cuts)
	in := func(rs [][2]int, a, z int) bool {
		for _, r := range rs {
			if a >= r[0] && z <= r[1] {
				return true
			}
		}
		return false
	}

	var b strings.Builder
	col, si := 0, 0
	for i := 0; i+1 < len(cuts); i++ {
		a, z := cuts[i], cuts[i+1]
		for si < len(valid) && valid[si].End <= a {
			si++
		}
		style, styled := lipgloss.Style{}, false
		if si < len(valid) && valid[si].Start <= a {
			style, styled = st.kinds[valid[si].Kind]
		}
		switch {
		case in(sel.ranges, a, z):
			style, styled = style.Background(st.selection.GetBackground()), true
		case in(sel.marks, a, z):
			style, styled = style.Background(st.match.GetBackground()), true
		case st.line != nil:
			style, styled = style.Background(st.line), true
		}
		// A secondary caret sits on the segment's first grapheme (carets are
		// cuts); the rest of the segment is one styled run.
		var head, run strings.Builder
		for state, rest := -1, line[a:z]; rest != ""; {
			var g string
			g, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
			next := editor.Advance(col, g)
			if g == "\t" {
				g = strings.Repeat(" ", next-col)
			}
			if carets[a] && head.Len() == 0 && run.Len() == 0 {
				head.WriteString(g)
			} else {
				run.WriteString(g)
			}
			col = next
		}
		if head.Len() > 0 {
			b.WriteString(st.caret.Render(head.String()))
		}
		if run.Len() > 0 {
			if styled {
				b.WriteString(style.Render(run.String()))
			} else {
				b.WriteString(run.String())
			}
		}
	}
	switch {
	case carets[len(line)]:
		b.WriteString(st.caret.Render(" "))
	case sel.eol:
		b.WriteString(st.selection.Render(" "))
	}
	return b.String()
}

// fillLine pads a rendered line with bg to width cells (the current line's
// band across the view); without bg, or already that wide, it is unchanged.
func fillLine(rendered string, bg color.Color, width int) string {
	if bg == nil {
		return rendered
	}
	if pad := width - ansi.StringWidth(rendered); pad > 0 {
		rendered += lipgloss.NewStyle().Background(bg).Render(strings.Repeat(" ", pad))
	}
	return rendered
}
