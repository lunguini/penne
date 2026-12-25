package app

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/syntax"
)

// textCols are the cells of text a row shows after its marks and numbers:
// a side's in a half cw wide, a unified row's in w. The scroll bar's extent
// counts the same (diffExtent).
func sideTextCols(cw, gw int) int   { return cw - (gw + 3) }
func unifiedTextCols(w, gw int) int { return w - (2*gw + 5) }

// diffRows draws a diff view's rows, one line of text each: w cells wide,
// line numbers gw digits.
type diffRows struct {
	s        *State
	dv       *diffView
	p        *theme.Palette
	pal      codePalette
	dc       diffColors
	w, gw    int
	accepted [2]map[int]bool // an agent review's accepted lines, left and right (agentreview.go)
	fresh    [2]map[int]bool // where each change new since the last look begins (reviewnew.go)
	needles  map[int]string  // the right side's lines with something to look at (reviewneedles.go)
	current  [2]lineRun      // the current change's lines (diffstep.go)
}

// note is a note row (at index at of the rows), underlined while hovered
// when it jumps somewhere.
func (d diffRows) note(r diff.Row, at int) string {
	label := r.Text
	if r.HasJump {
		label = "↗ " + label
	}
	style := lipgloss.NewStyle().Foreground(d.dc.foldText)
	if d.dv.noteHovered && d.dv.hoverNote == at && r.HasJump {
		style = style.Foreground(d.p.Info).Underline(true)
	}
	return fillLine(style.Render("  "+label), nil, d.w)
}

// fold is a folded run of unchanged (or formatting-only) lines, or the
// changes outside the part shown.
func (d diffRows) fold(r diff.Row) string {
	label := r.Text
	if r.Outside {
		label = "  " + label
	}
	if r.Kind == diff.Fold {
		label = fmt.Sprintf("  ⋯  %d unchanged %s", r.N, pluralWord(r.N, "line", "lines"))
	}
	return fillLine(lipgloss.NewStyle().Background(d.dc.fold).Foreground(d.dc.foldText).Render(label), d.dc.fold, d.w)
}

// sideBySide is a row as its two sides, each on its change's background.
func (d diffRows) sideBySide(r diff.Row) string {
	lbg, rbg := d.dc.sides(r)
	half := (d.w - 1) / 2
	return d.cell(false, r.A, half, lbg) + " " + d.cell(true, r.B, d.w-half-1, rbg)
}

// sides is a side-by-side row's backgrounds, left and right (nil: none).
func (dc diffColors) sides(r diff.Row) (left, right color.Color) {
	switch r.Kind {
	case diff.Removed:
		left = dc.del
	case diff.Added:
		right = dc.add
	case diff.Changed:
		left, right = dc.del, dc.add
	}
	switch r.Tone {
	case diff.ToneQuiet:
		if left != nil {
			left = dc.delQuiet
		}
		if right != nil {
			right = dc.addQuiet
		}
	case diff.ToneMoved:
		if left != nil {
			left = dc.moved
		}
		if right != nil {
			right = dc.moved
		}
	}
	return left, right
}

// cell is one side's line i in cw cells: its number, then its text, on bg.
func (d diffRows) cell(right bool, i, cw int, bg color.Color) string {
	if i < 0 {
		return lipgloss.NewStyle().Background(d.dc.empty).Render(strings.Repeat(" ", cw))
	}
	num := d.pickMark(right, i, bg) + d.gutter(bg).Render(fmt.Sprintf("%*d", d.gw, i+1)) + d.remarkMark(d.dv.remarked(right, i), d.needleAt(right, i), bg) + d.gutter(bg).Render(" ")
	return fitCells(num+d.text(right, i, sideTextCols(cw, d.gw), bg), bg, cw)
}

// unified is a row in one column: both line numbers, the sign, the line.
func (d diffRows) unified(r diff.Row) string {
	bg, sign, i, right := d.dc.unified(r)
	gst := d.gutter(bg)
	num := func(k int) string {
		if k < 0 {
			return strings.Repeat(" ", d.gw)
		}
		return fmt.Sprintf("%*d", d.gw, k+1)
	}
	mark := gst.Render(" ")
	switch {
	case r.Kind == diff.Removed || r.Kind == diff.Added:
		mark = d.pickMark(right, i, bg)
	case d.dv.chose(true, r.B):
		mark = d.pickMark(true, r.B, bg)
	}
	lead := mark + gst.Render(num(r.A)+" "+num(r.B)) + d.remarkMark(d.dv.remarked(false, r.A) || d.dv.remarked(true, r.B), d.needleAt(true, r.B), bg) + sign + gst.Render(" ")
	return fitCells(lead+d.text(right, i, unifiedTextCols(d.w, d.gw), bg), bg, d.w)
}

// unified is a unified row's background and sign (rendered), and the line
// it shows: line i of the right side (the work) or the left (the base).
func (dc diffColors) unified(r diff.Row) (bg color.Color, sign string, i int, right bool) {
	sign, i = " ", r.A
	var signStyle lipgloss.Style
	switch r.Kind {
	case diff.Removed:
		bg, sign, signStyle = dc.del, "−", dc.delSign
	case diff.Added:
		bg, sign, signStyle, i, right = dc.add, "+", dc.addSign, r.B, true
	}
	switch r.Tone {
	case diff.ToneQuiet:
		if right {
			bg = dc.addQuiet
		} else {
			bg = dc.delQuiet
		}
	case diff.ToneMoved:
		bg = dc.moved
	}
	if sign != " " {
		sign = signStyle.Background(bg).Render(sign)
	}
	return bg, sign, i, right
}

// pickMark is the cell before a line's number: a bar on a changed line
// picked to stage, unstage or review (stagediff.go), a check on one a
// review accepted, a diamond where a new change begins,
// else a space.
func (d diffRows) pickMark(right bool, i int, bg color.Color) string {
	side := 0
	if right {
		side = 1
	}
	picked := d.dv.picked(right, i) || d.dv.chose(right, i)
	if !picked && d.accepted[side][i] {
		return d.gutter(bg).Foreground(d.p.Success).Render("✓")
	}
	if !picked && d.current[side].has(i) { // stepped to, with other lines picked by hand
		return d.gutter(bg).Foreground(d.p.Info).Render("▏")
	}
	if !picked && d.fresh[side][i] {
		return d.gutter(bg).Foreground(d.p.Info).Render(newMark)
	}
	if !picked {
		return d.gutter(bg).Render(" ")
	}
	st := lipgloss.NewStyle().Foreground(d.p.Info).Bold(true)
	if bg != nil {
		st = st.Background(bg)
	}
	return st.Render("▌")
}

// remarkMark is the cell after a line's number: a mark on one with something
// to look at, else a dot on a commented one, whose comment is under it.
func (d diffRows) remarkMark(on bool, find string, bg color.Color) string {
	switch find {
	case "":
	case needleGlyph:
		return d.gutter(bg).Foreground(d.p.Warning).Bold(true).Render(find)
	default:
		return d.gutter(bg).Foreground(d.p.TextSecondary).Bold(true).Render(find)
	}
	if !on {
		return d.gutter(bg).Render(" ")
	}
	return d.gutter(bg).Foreground(d.p.Info).Render("•")
}

// needleAt is the mark of what there is to look at on a side's line i.
func (d diffRows) needleAt(right bool, i int) string {
	if !right {
		return ""
	}
	return d.needles[i]
}

// remark is a line of a comment, on its lines' side.
func (d diffRows) remark(r diff.Row, side bool) string {
	m := d.dv.remarks[r.Mark]
	bg, bar := theme.Mix(d.p.Content, d.p.Info, 0.10), "▎"
	if d.dv.remark == m.id {
		bg = theme.Mix(d.p.Content, d.p.Info, 0.22)
	}
	st := lipgloss.NewStyle().Background(bg)
	text, state := r.Text, ""
	if label := m.label(); r.N == 0 && strings.HasPrefix(text, label) {
		state, text = label, text[len(label):]
	}
	lead := st.Render("  ")
	if m.open && r.N == 0 {
		lead = st.Foreground(d.p.TextSecondary).Render("✓ ")
	}
	line := lead + st.Foreground(d.p.Info).Render(bar+" ") + st.Foreground(d.p.TextSecondary).Render(state) + st.Foreground(d.p.Text).Render(text)
	half := (d.w - 1) / 2
	switch {
	case !side:
		return fitCells(line, bg, d.w)
	case r.JumpB:
		return strings.Repeat(" ", half+1) + fitCells(line, bg, d.w-half-1)
	}
	return fitCells(line, bg, half) + strings.Repeat(" ", d.w-half)
}

// gutter is the line numbers' style on bg.
func (d diffRows) gutter(bg color.Color) lipgloss.Style {
	if bg != nil {
		return d.pal.gutter.Background(bg)
	}
	return d.pal.gutter
}

// text is side right's line i in cols cells, highlighted, its changed words
// marked on a changed line (one with a bg), scrolled left: of a long line,
// what is in view (part).
func (d diffRows) text(right bool, i, cols int, bg color.Color) string {
	text, spans := d.line(right, i)
	var sel lineSel
	if bg != nil {
		sel.marks = d.marks(right, i)
	}
	word := d.dc.delWord
	if right {
		word = d.dc.addWord
	}
	style := codeStyle{kinds: d.pal.kinds, line: bg, match: lipgloss.NewStyle().Background(word), tabs: d.s.diffTabs(d.dv)}
	from, to, col := d.part(right, i, text, cols)
	return shiftCells(renderRange(text, from, to, col, spans, sel, style), d.dv.left-col)
}

// part is the part of side right's line i, whose text is line, to draw in
// cols cells: the columns in view of a long line, else all of it.
func (d diffRows) part(right bool, i int, line string, cols int) (from, to, col int) {
	side := 0
	if right {
		side = 1
	}
	return d.dv.cols[side].Part(d.s.diffTabs(d.dv), i, line, d.dv.left, cols+partSlack)
}

// line is side right's line i and its highlighting (none while unknown,
// or stale for the work's open document; none past largeLineChars, as the
// editor draws a line that long).
func (d diffRows) line(right bool, i int) (string, []syntax.Span) {
	dv := d.dv
	lines, c := dv.base.Lines, dv.colors[0]
	if right {
		lines, c = dv.work, dv.colors[1]
		if dv.from != nil {
			c = nil
			if dv.from.doc.Version() == dv.ver {
				c = dv.from.colors
			}
		}
	}
	if c == nil || len(lines[i]) > largeLineChars {
		return lines[i], nil
	}
	return lines[i], c.Line(i)
}

// marks are side right's line i's changed words, against the line it
// pairs with. A line with no counterpart is wholly new or gone: its own
// band says so, and marking its every word would say nothing.
func (d diffRows) marks(right bool, i int) [][2]int {
	dv := d.dv
	if i < 0 {
		return nil
	}
	var paired bool
	if right {
		_, paired = dv.rpairs[i]
	} else {
		_, paired = dv.pairs[i]
	}
	if !paired {
		return nil
	}
	if d.s.semanticActive(dv) {
		side, lines := 0, dv.base.Lines
		if right {
			side, lines = 1, dv.work
		}
		return semanticLineMarks(dv.semantic, side, lines, i)
	}
	if right {
		if a, ok := dv.rpairs[i]; ok {
			_, rb, _ := diff.Words(dv.base.Lines[a], dv.work[i])
			return rb
		}
		return nil
	}
	if b, ok := dv.pairs[i]; ok {
		ra, _, _ := diff.Words(dv.base.Lines[i], dv.work[b])
		return ra
	}
	return nil
}
