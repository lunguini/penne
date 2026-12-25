package app

import (
	"image/color"
	"slices"
	"sort"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"charm.land/lipgloss/v2"
	"github.com/rivo/uniseg"

	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/livemd"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/syntax"
)

type codePalette struct {
	gutter, gutterCur lipgloss.Style // line numbers; the cursor's line's
	kinds             map[syntax.Kind]lipgloss.Style
}

// codePaletteOf maps each syntax kind onto the theme's syntax colors and
// text roles. A kind with no style here is drawn in the text color.
func codePaletteOf(p *theme.Palette) codePalette {
	sy := p.Syntax
	return codePalette{
		gutter: fg(p.TextMuted), gutterCur: fg(p.TextSecondary),
		kinds: map[syntax.Kind]lipgloss.Style{
			syntax.KindKeyword:       fg(sy.Keyword),
			syntax.KindControl:       fg(sy.Control),
			syntax.KindLabel:         fg(sy.Label),
			syntax.KindType:          fg(sy.Type),
			syntax.KindTypeParameter: fg(sy.TypeParameter),
			syntax.KindFunction:      fg(sy.Func),
			syntax.KindMethod:        fg(sy.Method),
			syntax.KindVariable:      fg(sy.Variable),
			syntax.KindParameter:     fg(sy.Parameter),
			syntax.KindProperty:      fg(sy.Property),
			syntax.KindBuiltin:       fg(sy.Builtin),
			syntax.KindConstant:      fg(sy.Constant),
			syntax.KindNumber:        fg(sy.Number),
			syntax.KindString:        fg(sy.String),
			syntax.KindEscape:        fg(sy.Escape),
			syntax.KindFormatVerb:    fg(sy.FormatVerb),
			syntax.KindComment:       fg(sy.Comment).Italic(true),
			syntax.KindDocComment:    fg(sy.DocComment).Italic(true),
			syntax.KindTodo:          fg(sy.Todo).Italic(true),
			syntax.KindOperator:      fg(sy.Operator),
			syntax.KindPunctuation:   fg(sy.Punctuation),
			syntax.KindTag:           fg(sy.Tag),
			syntax.KindAttribute:     fg(sy.Attribute),
			syntax.KindStructTag:     fg(sy.StructTag),
			syntax.KindPreprocessor:  fg(sy.Preprocessor),
			syntax.KindAnnotation:    fg(sy.Annotation),
			syntax.KindHeading:       fg(sy.Heading).Bold(true),
			syntax.KindLink:          fg(sy.Link).Underline(true),
			syntax.KindNamespace:     fg(sy.Namespace),
		},
	}
}

// lineSel is what the selections cover on one line: byte ranges, whether a
// line break after the line is selected, and the byte columns of cursors
// other than the primary (drawn as cells where there is one hardware caret).
type lineSel struct {
	ranges [][2]int
	eol    bool
	carets []int
	marks  [][2]int    // find matches and a snippet's other stops, highlighted under the selection
	names  []namePlace // uses of the name at the caret (namemarks.go)
	under  []underline // a diagnostic's bytes, underlined in its severity's color
	guides []guide     // indent guides in the leading whitespace (indentguides.go)
}

// underline is a diagnostic's bytes on one line.
type underline struct {
	from, to int
	severity lsp.Severity
}

// partSlack is how many columns past the pane's edge are drawn of a line
// shown in part: the pane may be wider in this frame than in the last.
const partSlack = 256

// linePart is the part of line i to draw, bytes from to to, the first at
// display column col: the columns in view of a long line, else all of it.
func (v paneView) linePart(i int) (from, to, col int) {
	d := v.file.doc
	if v.softWrap() || !v.shownAsSource(i) {
		return 0, len(d.Line(i)), 0
	}
	return d.Part(i, v.pane.left, v.textCols()+partSlack)
}

// lineSelections maps each visible line to its lineSel. Selections are in
// text order, so one pass covers them all.
func (v paneView) lineSelections(first, end int, withCarets bool) map[int]lineSel {
	s := v.state
	out := map[int]lineSel{}
	if v.index == s.pane && s.find.open && s.find.key.path == v.file.path {
		ms := s.find.matches
		lo := sort.Search(len(ms), func(i int) bool { return ms[i].From.Line >= first })
		line, from, to := -1, 0, 0
		for k := lo; k < len(ms) && ms[k].From.Line < end; k++ {
			m := ms[k]
			if m.From.Line != line {
				line = m.From.Line
				from, to, _ = v.linePart(line)
			}
			if m.To.Col < from { // a long line's matches out of view are not gone through
				k += sort.Search(len(ms)-k, func(j int) bool { m := ms[k+j]; return m.From.Line > line || m.To.Col >= from }) - 1
				continue
			}
			if m.From.Col > to {
				k += sort.Search(len(ms)-k, func(j int) bool { return ms[k+j].From.Line > line }) - 1
				continue
			}
			ls := out[m.From.Line]
			ls.marks = append(ls.marks, [2]int{m.From.Col, m.To.Col})
			out[m.From.Line] = ls
		}
	}
	for _, m := range s.snippetPlaces(v) {
		if m.From.Line >= first && m.From.Line < end {
			ls := out[m.From.Line]
			ls.marks = append(ls.marks, [2]int{m.From.Col, m.To.Col})
			out[m.From.Line] = ls
		}
	}
	v.markNames(first, end, out)
	for _, item := range v.file.diagnostics.items {
		if item.line >= first && item.line < end && item.from < item.to {
			ls := out[item.line]
			ls.under = append(ls.under, underline{item.from, item.to, item.severity})
			out[item.line] = ls
		}
	}
	sels, primary := v.file.doc.Sels()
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
			r := [2]int{0, len(v.file.doc.Line(i))}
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

func (s *State) lineSelections(first, end int, withCarets bool) map[int]lineSel {
	return s.paneView(s.pane).lineSelections(first, end, withCarets)
}

// codeStyle is how code is drawn for one appearance.
type codeStyle struct {
	kinds     map[syntax.Kind]lipgloss.Style
	selection lipgloss.Style
	match     lipgloss.Style // a find match's background
	name      lipgloss.Style // a use of the name at the caret, and one that gives it a value
	nameSet   lipgloss.Style
	caret     lipgloss.Style               // a secondary cursor's cell, where carets are cells
	line      color.Color                  // the cursor's line's background (nil: not this line)
	under     map[lsp.Severity]color.Color // a diagnostic's underline color, by severity
	base      *lipgloss.Style              // under every plain segment (a struck-through done task)
	tabs      editor.Tabs                  // the tab stops (zero: the default)
	ground    color.NRGBA                  // what is behind the code
	ring      lipgloss.Style               // a swatch of a color too close to that
	inlay     lipgloss.Style               // an inlay hint's pill (inlay.go)
	guide     color.Color                  // an indent guide, and the caret's block's
	guideOn   color.Color
}

// codeStyleOf is how the code view draws a line: the palette's kinds, the
// selection, find matches and secondary carets, diagnostics' underlines,
// the tab stops and inlay hints.
func (v paneView) codeStyleOf(p *theme.Palette, pal codePalette) codeStyle {
	read, write := v.state.nameStyles(p)
	return codeStyle{kinds: pal.kinds, ground: v.state.codeGround(p), ring: fg(p.TextMuted), name: read, nameSet: write, selection: bg(p.TextSelection), match: bg(p.Match), caret: lipgloss.NewStyle().Reverse(true), under: underlinesOf(p), tabs: v.file.doc.Tabs(), inlay: v.state.inlayPill(p)}
}

// underlinesOf is the underline colors of each diagnostic severity, from
// the one severity table.
func underlinesOf(p *theme.Palette) map[lsp.Severity]color.Color {
	out := make(map[lsp.Severity]color.Color, len(severities))
	for _, row := range severities {
		out[row.severity] = severityInk(p, row.severity)
	}
	return out
}

// diagnosticMark is the gutter's mark: a dot in the severity's color, as
// the header's dirty marker is a dot in its own.
func diagnosticMark(lsp.Severity) string { return "●" }

// diagnosticStyle is the lipgloss style of a gutter mark.
func diagnosticStyle(p *theme.Palette, severity lsp.Severity) lipgloss.Style {
	return fg(severityInk(p, severity))
}

// codeLines renders the visible slice: a right-aligned gutter, then each
// line as the view shows it (a live Markdown line with its markers hidden)
// colored by its runs, with the selections' background. Secondary cursors
// are drawn as cells when withCarets (a terminal has one hardware caret);
// a window draws them as bars instead (see codeCarets). Code is a Text
// node — a monospace cell grid in every host (Labels use the UI font).
// The scales are each row's zoom in a window (nil when every row is one).
func (v paneView) codeLines(p *theme.Palette, withCarets bool) (string, []float64, []layout.ProseLine) {
	s, f := v.state, v.file
	if v.softWrap() {
		return v.wrappedLines(p, withCarets)
	}
	rows := v.rows
	if rows <= 0 {
		rows = maxRenderedLines
	}
	if v.pane.frac > 0 {
		rows++ // the line the view is part way into at the bottom
	}
	pal := codePaletteOf(p)
	lp := livePaletteOf(p)
	st := v.codeStyleOf(p, pal)
	lines := v.visibleLines(f.scroll, rows)
	if v.tall() { // as many as fill the view at their heights
		lines = v.rowLines()
	}
	if len(lines) == 0 {
		return "", nil, nil
	}
	st.guide, st.guideOn = guideStylesOf(p)
	sels := v.lineSelections(lines[0], lines[len(lines)-1]+1, withCarets)
	guides := v.indentGuides(lines)
	cols := s.gutterCols(f.doc.Lines())
	cursorLine := f.doc.Cursor().Line
	muted := lipgloss.NewStyle().Foreground(p.TextMuted)
	out := make([]string, 0, len(lines))
	var scales []float64
	for _, i := range lines {
		from, to, col := v.linePart(i)
		n := len(f.doc.Line(i))
		var spans []syntax.Span
		if n <= largeLineChars { // past that, plain
			if f.colors != nil {
				spans = f.colors.Line(i)
			}
			spans = v.file.tokens.over(spans, i) // the server's kinds win where it has them
		}
		gst, lst := pal.gutter, st
		if i == cursorLine {
			gst = pal.gutterCur
			if !f.doc.Multi() {
				lst.line = s.currentLine(p)
			}
		}
		lst = v.liveStyle(i, lst, &lp)
		sel := sels[i]
		sel.guides = guides[i]
		var text string
		if blank := len(sel.guides) > 0 && strings.TrimSpace(f.doc.Line(i)) == "" && len(sel.ranges) == 0 && len(sel.carets) == 0 && !sel.eol; blank {
			text = shiftCells(blankGuides(sel.guides, lst), f.left)
		} else {
			if !v.shownAsSource(i) {
				to = -1 // all of the line as shown
			}
			text = shiftCells(v.content(i, livemd.Display{}, from, to, col, spans, sel, lst, &lp), f.left-col)
		}
		if to < 0 || to == n { // the line's end is drawn
			if _, folded := f.doc.FoldAt(i); folded {
				text += muted.Render(v.foldMark(i))
			}
			text += v.lineBlameHint(i, p)
		}
		if scale := v.lineScale(i); scale != 1 {
			for len(scales) < len(out) {
				scales = append(scales, 1)
			}
			scales = append(scales, scale)
		}
		out = append(out, v.gutter(gst, cols, i, p)+fillLine(text, lst.line, v.body.W-cols))
	}
	return strings.Join(out, "\n"), scales, nil
}

func (s *State) codeLines(p *theme.Palette, withCarets bool) string {
	text, _, _ := s.paneView(s.pane).codeLines(p, withCarets)
	return text
}

// renderLine expands tabs (by editor.Advance, so text and caret agree),
// styles each span, puts the selection background under selected bytes —
// plus one cell after the line when its break is selected — and draws
// secondary carets as styled cells (a caret at the line end as a styled
// space). Spans are byte ranges of the raw line, sorted and
// non-overlapping; malformed spans, and kinds the palette lacks, render
// plain.
func renderLine(line string, spans []syntax.Span, sel lineSel, st codeStyle) string {
	return renderRange(line, 0, len(line), 0, spans, sel, st)
}

// renderRange renders bytes from to to of line as renderLine does, the
// first at display column col (a wrapped row). What follows the line (a
// caret at its end, its selected break) is drawn only when to is its end.
func renderRange(line string, from, to, col int, spans []syntax.Span, sel lineSel, st codeStyle) string {
	runs := make([]styRun, 0, len(spans))
	pos := 0
	for _, sp := range spans {
		if sp.Start < pos || sp.End > len(line) || sp.Start >= sp.End {
			continue // malformed: an unsorted or overlapping span renders plain
		}
		pos = sp.End
		style, styled := st.kinds[sp.Kind]
		runs = append(runs, styRun{sp.Start, sp.End, style, styled})
	}
	return renderStyled(line, from, to, col, runs, sel, st)
}

// styRun is a byte range of a line with its style resolved: what
// renderStyled draws. Syntax spans take theirs from the code palette; a
// live Markdown line's runs (bold, a link) bring their own.
type styRun struct {
	start, end int
	style      lipgloss.Style
	styled     bool
}

// renderStyled is renderRange over styled runs: cuts at every run, selection,
// find match and caret; a run's style on its bytes; the selection background
// under selected bytes (over the run's colors), one cell after the line
// when its break is selected; secondary carets as styled cells.
func renderStyled(line string, from, to, col int, runs []styRun, sel lineSel, st codeStyle) string {
	// A range made for another form of the line (its live display, rows
	// wrapped before an edit) is cut to the line rather than crash the
	// frame: the rows are wrong for a frame, not fatal.
	to = min(max(to, 0), len(line))
	from = min(max(from, 0), to)
	cuts := []int{from, to}
	clamp := func(x int) int { return min(max(x, from), to) }
	valid := runs[:0:0]
	for _, r := range runs {
		if r.end <= from || r.start >= to {
			continue
		}
		valid = append(valid, r)
		cuts = append(cuts, clamp(r.start), clamp(r.end))
	}
	for _, r := range sel.ranges {
		cuts = append(cuts, clamp(r[0]), clamp(r[1]))
	}
	for _, r := range sel.marks {
		cuts = append(cuts, clamp(r[0]), clamp(r[1]))
	}
	for _, r := range sel.names {
		cuts = append(cuts, clamp(r.from), clamp(r.to))
	}
	for _, r := range sel.under {
		cuts = append(cuts, clamp(r.from), clamp(r.to))
	}
	last := to == len(line)
	carets := map[int]bool{}
	for _, c := range sel.carets {
		c = min(max(c, 0), len(line))
		if c < from || c > to || c == to && !last {
			continue // another row's
		}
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

	indent := 0 // the bytes of leading whitespace that may hold a guide
	if len(sel.guides) > 0 {
		indent = editor.IndentEnd(line)
	}
	var b strings.Builder
	si := 0
	for i := 0; i+1 < len(cuts); i++ {
		a, z := cuts[i], cuts[i+1]
		for si < len(valid) && valid[si].end <= a {
			si++
		}
		style, styled := lipgloss.Style{}, false
		if st.base != nil {
			style, styled = *st.base, true
		}
		if si < len(valid) && valid[si].start <= a {
			style, styled = valid[si].style, valid[si].styled
		}
		switch {
		case in(sel.ranges, a, z):
			style, styled = style.Background(st.selection.GetBackground()), true
		case in(sel.marks, a, z):
			style, styled = style.Background(st.match.GetBackground()), true
		case nameOn(sel.names, a, z) != nil:
			fill := st.name
			if nameOn(sel.names, a, z).write {
				fill = st.nameSet
			}
			style, styled = style.Background(fill.GetBackground()), true
		case st.line != nil && !filled(style): // a run's own fill (an inlay hint's pill) shows on the caret's line too
			style, styled = style.Background(st.line), true
		}
		if severity, ok := underAt(sel.under, a, z); ok {
			// A diagnostic: a curly underline in its severity's color, under
			// the code's own color (the native window draws underlines in
			// the text's color; see the Flatte gap in the report).
			style, styled = style.UnderlineStyle(lipgloss.UnderlineCurly).UnderlineColor(st.under[severity]), true
		}
		// A secondary caret sits on the segment's first grapheme (carets are
		// cuts); the rest of the segment is one styled run.
		var head, run strings.Builder
		flush := func() {
			if run.Len() > 0 {
				if styled {
					b.WriteString(style.Render(run.String()))
				} else {
					b.WriteString(run.String())
				}
				run.Reset()
			}
		}
		for state, rest, at := -1, line[a:z], a; rest != ""; {
			var g string
			g, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
			next := st.tabs.Advance(col, g)
			at += len(g)
			if g == "\t" {
				g = strings.Repeat(" ", next-col)
			}
			atCaret := carets[a] && head.Len() == 0 && run.Len() == 0
			if gd, ok := guideOf(sel.guides, col); ok && at <= indent && g[0] == ' ' && !atCaret {
				flush() // a space of the indentation that holds a guide
				b.WriteString(st.guideStyle(gd, style).Render(guideGlyph))
				g = g[1:]
			}
			if atCaret {
				head.WriteString(g)
			} else {
				run.WriteString(g)
			}
			col = next
		}
		if head.Len() > 0 {
			b.WriteString(st.caret.Render(head.String()))
		}
		flush()
	}
	switch {
	case !last:
	case carets[len(line)]:
		b.WriteString(st.caret.Render(" "))
	case sel.eol:
		b.WriteString(st.selection.Render(" "))
	}
	return b.String()
}

// filled reports a style with a background of its own.
func filled(s lipgloss.Style) bool {
	_, none := s.GetBackground().(lipgloss.NoColor)
	return !none
}

// nameOn is the use that bytes [a, z) lie in (nil: none).
func nameOn(names []namePlace, a, z int) *namePlace {
	for i, p := range names {
		if a >= p.from && z <= p.to {
			return &names[i]
		}
	}
	return nil
}

// underAt is the diagnostic whose bytes [a, z) lie in, when the line has
// one (cuts include every diagnostic's ends, so a segment is within one or
// none). Segments touch at most one; the first wins.
func underAt(under []underline, a, z int) (lsp.Severity, bool) {
	for _, r := range under {
		if a >= r.from && z <= r.to && z > a {
			return r.severity, true
		}
	}
	return 0, false
}

// gutter is line i's gutter with its diagnostic mark, its fold chevron and
// its change marker, when it has them.
func (v paneView) gutter(st lipgloss.Style, cols, i int, p *theme.Palette) string {
	bookmark, change := v.state.bookmarkGlyph(v.file.path, i), v.changeMark(i, true, p)
	if severity, ok := v.file.diagnostics.mark(i); ok && !v.bulbOn(i) {
		return v.state.gutterText(st, cols, i, diagnosticMark(severity), diagnosticStyle(p, severity), v.chevronText(i, st, p), bookmark, fg(p.Accent), change)
	}
	return v.state.gutterText(st, cols, i, "", lipgloss.Style{}, v.chevronText(i, st, p), bookmark, fg(p.Accent), change)
}

// bulbOn reports the gutter's light bulb on line i, which takes the place
// of the line's problem mark.
func (v paneView) bulbOn(i int) bool {
	return v.index == v.state.pane && i == v.file.doc.Cursor().Line && v.state.quickFixBulb()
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

// currentLine is the caret line's background. The dark palette's is chosen
// for an opaque editor: on a translucent one, lighter for what shows
// through, it would sink below the editor, so it is lighter by as much as
// the blur shows (a step at the strongest level).
func (s *State) currentLine(p *theme.Palette) color.Color {
	if s.settings.cfg.Editor.NoLineHighlight {
		return nil
	}
	dark := theme.Contrast(p.Text, color.NRGBA{A: 0xff}) > theme.Contrast(p.Text, color.NRGBA{0xff, 0xff, 0xff, 0xff})
	if g := glassAmount(s.settings.cfg.Appearance); dark && g > 0 {
		return theme.Mix(p.CurrentLine, p.Text, 0.05*g)
	}
	return p.CurrentLine
}
