package app

import (
	"fmt"
	"slices"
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
	gutter lipgloss.Style
	kinds  map[syntax.Kind]lipgloss.Style
}

func fg(hex string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(hex)) }

var (
	darkCode = codePalette{
		gutter: fg("#5c6370"),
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
		gutter: fg("#a0a4ab"),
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
var selectionStyles = map[bool]lipgloss.Style{
	true:  lipgloss.NewStyle().Background(lipgloss.Color("#2c3f5a")),
	false: lipgloss.NewStyle().Background(lipgloss.Color("#cfe0f7")),
}

// lineSel is the selected part of one line: bytes [from, to), and eol when
// the line break after it is selected too.
type lineSel struct {
	on       bool
	from, to int
	eol      bool
}

func (s *State) lineSelection(i int) lineSel {
	from, to, ok := s.file.doc.Selection()
	if !ok || i < from.Line || i > to.Line {
		return lineSel{}
	}
	ls := lineSel{on: true, to: len(s.file.doc.Line(i)), eol: i < to.Line}
	if i == from.Line {
		ls.from = from.Col
	}
	if i == to.Line {
		ls.to = to.Col
	}
	return ls
}

// codeLines renders the visible slice: a right-aligned gutter, then each
// line colored by its spans, with the selection's background. Code is a
// Text node — a monospace cell grid in every host (Labels use the UI font).
func (s *State) codeLines(a flatte.Appearance) string {
	rows := s.editorRows
	if rows <= 0 {
		rows = maxRenderedLines
	}
	pal := paletteFor(a)
	sel := selectionStyles[a.Dark()]
	f := s.file
	end := min(f.scroll+rows, f.doc.Lines())
	gutterW := gutterWidth(f.doc.Lines()) - 4
	out := make([]string, 0, max(end-f.scroll, 0))
	for i := f.scroll; i < end; i++ {
		var spans []syntax.Span
		if i < len(f.spans) {
			spans = f.spans[i]
		}
		out = append(out, pal.gutter.Render(fmt.Sprintf(" %*d   ", gutterW, i+1))+
			renderLine(f.doc.Line(i), spans, pal.kinds, s.lineSelection(i), sel))
	}
	return strings.Join(out, "\n")
}

// renderLine expands tabs (by editor.Advance, so text and caret agree),
// styles each span, and puts the selection background under the selected
// bytes — plus one cell after the line when its break is selected. Spans
// are byte ranges of the raw line, sorted and non-overlapping; malformed
// spans, and kinds the palette lacks, render plain.
func renderLine(line string, spans []syntax.Span, styles map[syntax.Kind]lipgloss.Style, sel lineSel, selStyle lipgloss.Style) string {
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
	if sel.on {
		sel.from, sel.to = min(max(sel.from, 0), len(line)), min(max(sel.to, 0), len(line))
		cuts = append(cuts, sel.from, sel.to)
	}
	slices.Sort(cuts)
	cuts = slices.Compact(cuts)

	var b strings.Builder
	col, si := 0, 0
	for i := 0; i+1 < len(cuts); i++ {
		a, z := cuts[i], cuts[i+1]
		var seg strings.Builder
		for state, rest := -1, line[a:z]; rest != ""; {
			var g string
			g, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
			next := editor.Advance(col, g)
			if g == "\t" {
				g = strings.Repeat(" ", next-col)
			}
			seg.WriteString(g)
			col = next
		}
		for si < len(valid) && valid[si].End <= a {
			si++
		}
		st, styled := lipgloss.Style{}, false
		if si < len(valid) && valid[si].Start <= a {
			st, styled = styles[valid[si].Kind]
		}
		if sel.on && a >= sel.from && z <= sel.to {
			st, styled = st.Background(selStyle.GetBackground()), true
		}
		if styled {
			b.WriteString(st.Render(seg.String()))
		} else {
			b.WriteString(seg.String())
		}
	}
	if sel.on && sel.eol {
		b.WriteString(selStyle.Render(" "))
	}
	return b.String()
}
