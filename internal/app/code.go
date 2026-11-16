package app

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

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

// codeLines renders the visible slice: a right-aligned gutter, then each
// line colored by its spans. Code is a Text node — a monospace cell grid in
// every host (Labels use the UI font).
func (s *State) codeLines(a flatte.Appearance) string {
	rows := s.editorRows
	if rows <= 0 {
		rows = maxRenderedLines
	}
	pal := paletteFor(a)
	f := s.file
	end := min(f.scroll+rows, f.doc.Lines())
	gutterW := gutterWidth(f.doc.Lines()) - 4
	out := make([]string, 0, max(end-f.scroll, 0))
	for i := f.scroll; i < end; i++ {
		var spans []syntax.Span
		if i < len(f.spans) {
			spans = f.spans[i]
		}
		out = append(out, pal.gutter.Render(fmt.Sprintf(" %*d   ", gutterW, i+1))+renderLine(f.doc.Line(i), spans, pal.kinds))
	}
	return strings.Join(out, "\n")
}

// renderLine expands tabs to tabWidth stops (counting display cells, so
// wide characters keep later tabs aligned) and styles each span. Spans are
// byte ranges of the raw line, sorted and non-overlapping; bytes outside
// spans, or with a kind the palette lacks, render plain.
func renderLine(line string, spans []syntax.Span, styles map[syntax.Kind]lipgloss.Style) string {
	var b strings.Builder
	col := 0
	plain := func(seg string) string {
		var p strings.Builder
		for _, r := range seg {
			if r == '\t' {
				n := editor.TabWidth - col%editor.TabWidth
				p.WriteString(strings.Repeat(" ", n))
				col += n
				continue
			}
			p.WriteRune(r)
			col += ansi.StringWidth(string(r))
		}
		return p.String()
	}
	pos := 0
	for _, sp := range spans {
		if sp.Start < pos || sp.End > len(line) || sp.Start >= sp.End {
			continue // defensive: malformed spans render plain
		}
		b.WriteString(plain(line[pos:sp.Start]))
		seg := plain(line[sp.Start:sp.End])
		if st, ok := styles[sp.Kind]; ok {
			seg = st.Render(seg)
		}
		b.WriteString(seg)
		pos = sp.End
	}
	b.WriteString(plain(line[pos:]))
	return b.String()
}
