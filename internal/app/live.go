package app

import (
	"context"
	"image/color"
	"math"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/livemd"
	"github.com/lunguini/penne/internal/markdown"
	"github.com/lunguini/penne/internal/syntax"
)

// A Markdown tab edits live: the file shows as it renders, its markers
// hidden off the caret's line (internal/livemd), and mMarkdownPreview (⇧⌘V)
// or the tab strip's button shows the plain source. The file stays the
// source of truth: every caret, selection and edit is on the source bytes.
const (
	idMarkdownToggle = "md.toggle"
	actFollowLink    = "md.follow"
	// markdownSyncLimit bounds parsing on the event loop; a larger file
	// parses off it and shows its last decoration, spliced by its edits,
	// meanwhile.
	markdownSyncLimit = 8 << 10
)

// liveDoc is a file's Markdown as a live editor shows it: the decoration
// parsed from the text at version parsed, kept aligned with the text at
// version by Splice until the next parse lands. pending: a parse runs.
type liveDoc struct {
	version, parsed uint64
	doc             *livemd.Doc
	pending         bool
	pics            livePictures // doc's pictures, resolved once per parse
}

// liveable reports whether the pane's shown tab is a Markdown file ready to
// show; live, whether it is shown live.
func (v paneView) liveable() bool {
	t := v.pane.shownTab()
	return t.terminal == nil && isMarkdown(t.path) && v.file.ready()
}

func (v paneView) live() bool { return v.liveable() && v.pane.shownTab().live }

func (s *State) liveShown() bool { return s.paneView(s.pane).live() }

// canLive reports whether the current tab can be shown live.
func (s *State) canLive() bool { return s.paneView(s.pane).liveable() }

// decoration is f's live decoration aligned with its text (nil: none).
func (f *openFile) decoration() *livemd.Doc {
	if d := f.live; d != nil && d.doc != nil && d.version == f.doc.Version() {
		return d.doc
	}
	return nil
}

// toggleMarkdown turns the current tab between live and its plain source.
func (s *State) toggleMarkdown() {
	if !s.canLive() {
		return
	}
	t := s.activePane().shownTabRef()
	t.live = !t.live
	s.focus.Select(int(PaneEditor))
}

// markdownDefaultChanged shows every open Markdown tab as the "Open
// Markdown as source" setting now says: changing it switches the tabs
// already open, not only those opened after.
func (s *State) markdownDefaultChanged() {
	live := !s.settings.cfg.Editor.MarkdownSource
	for i := range s.panes {
		for k := range s.panes[i].tabs {
			if t := &s.panes[i].tabs[k]; t.terminal == nil && isMarkdown(t.path) {
				t.live = live
			}
		}
	}
}

// ShowLive shows the current tab live or as source before a snapshot's
// first frame, which has no loop to parse on.
func (s *State) ShowLive(live bool) {
	if !s.canLive() {
		return
	}
	s.activePane().shownTabRef().live = live
	s.syncMarkdown(flatte.Effects[State]{}, true)
}

// CaretForSnapshot puts the caret at the start of line (0-based) of the
// open file, for the offscreen snapshot command: a live view reveals that
// line's markers. The view stays at the top (the snapshot has no layout
// yet to scroll by).
func (s *State) CaretForSnapshot(line int) {
	if f := s.currentFile(); f.ready() {
		f.doc.SetCursor(buffer.Pos{Line: min(max(line, 0), f.doc.Lines()-1)}, false)
	}
}

// AppearanceForSnapshot sets the appearance the offscreen snapshot draws
// in, which no window reports to it (diagrams take their colours from it).
func (s *State) AppearanceForSnapshot(dark bool) {
	if dark {
		s.setAppearance(flatte.AppearanceDark)
	} else {
		s.setAppearance(flatte.AppearanceLight)
	}
}

// SoftWrapForSnapshot turns soft wrap on for the offscreen snapshot.
func (s *State) SoftWrapForSnapshot() {
	s.settings.cfg.Editor.SoftWrap = true
	s.wrapChanged()
}

// markdownItem is the View menu's live toggle, ticked while the tab is live.
func (s *State) markdownItem() flatte.MenuItem {
	item := s.commandItem(mMarkdownPreview)
	item.Checked = s.liveShown()
	item.Disabled = !s.canLive()
	return item
}

// markdownToggle is the tab strip's button between live and source.
func (v paneView) markdownToggle() layout.Node {
	a := kit.Action{ID: v.id(idMarkdownToggle), Icon: layout.IconNone, Glyph: "M↓", Tooltip: v.state.tip("Show Live", mMarkdownPreview)}
	if v.live() {
		a.Color, a.Tooltip = layout.ColorAccent, v.state.tip("Show Source", mMarkdownPreview)
	}
	return a.Layout()
}

// liveToggle handles the tab strip's live/source button of any pane.
func (s *State) liveToggle(m flatte.MouseEvent) bool {
	if m.Action != flatte.MousePress {
		return false
	}
	if _, base, _ := paneOf(m.Target); base != idMarkdownToggle {
		return false
	}
	s.toggleMarkdown()
	return true
}

// syncMarkdown keeps every live tab's decoration current. A file within
// markdownSyncLimit parses on the loop before the frame; a larger one
// parses off it (flatte.Latest) and shows its last decoration meanwhile.
// Eager is the snapshot path, which has no loop to receive a result.
func (s *State) syncMarkdown(fx flatte.Effects[State], eager bool) {
	keep := map[string]bool{}
	diagrams := map[diagramKey]bool{}
	var ink *diagramInk // the theme's, once a live tab needs it
	for i := range s.panes {
		v := s.paneView(i)
		if !v.live() {
			v.collapseDrawn() // none
			continue
		}
		f := v.file.openFile
		s.parseLive(f, fx, eager)
		// A window shows the pictures under their lines (a terminal, their
		// captions): from the last decoration while a parse runs.
		if f.live == nil || f.live.doc == nil {
			continue
		}
		pics := s.livePictures(f)
		for _, p := range pics {
			keep[p.key] = true
		}
		if s.line > 0 || eager {
			s.syncMarkdownImages(pics, fx, eager)
		}
		if ink == nil {
			c := s.diagramInk()
			ink = &c
		}
		s.syncDiagrams(v, *ink, diagrams, fx, s.line > 0 || eager, eager)
	}
	for key := range s.mdImages {
		if !keep[key] {
			delete(s.mdImages, key)
		}
	}
	for key := range s.diagrams {
		if !diagrams[key] {
			delete(s.diagrams, key)
		}
	}
	s.syncCollapsed()
}

// parseLive keeps f's decoration current: a file within markdownSyncLimit
// parses on the loop, a larger one off it (eager: on it, for a snapshot).
func (s *State) parseLive(f *openFile, fx flatte.Effects[State], eager bool) {
	version := f.doc.Version()
	d := f.live
	if d != nil && d.parsed == version && (!eager || !d.pending) {
		return
	}
	text := f.doc.Text().String()
	if eager || len(text) <= markdownSyncLimit {
		flatte.Cancel(fx, "markdown.parse:"+f.path)
		f.live = &liveDoc{version: version, parsed: version, doc: livemd.New(text, markdown.Parse(text))}
		return
	}
	if d == nil {
		f.live = &liveDoc{pending: true}
	}
	f.live.pending = true
	captured := text
	flatte.Latest(fx, "markdown.parse:"+f.path,
		func(ctx context.Context) (*livemd.Doc, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return livemd.New(captured, markdown.Parse(captured)), nil
		},
		func(s *State, doc *livemd.Doc, err error) { s.acceptMarkdownParse(f, version, doc, err) })
}

// acceptMarkdownParse takes a parse for the version it was made from; one
// for text edited since waits for the next, the edited lines showing as
// written meanwhile.
func (s *State) acceptMarkdownParse(f *openFile, version uint64, doc *livemd.Doc, err error) {
	if s.files[f.path] != f || f.live == nil {
		return
	}
	f.live.pending = false
	if err != nil || f.doc.Version() != version {
		return
	}
	f.live.doc, f.live.version, f.live.parsed = doc, version, version
	s.followParsed(f)
}

// followParsed scrolls the current pane sideways to its caret again when
// f's parse lands off the loop: an edited line shows as written until
// then, its hidden markers counted.
func (s *State) followParsed(f *openFile) {
	if s.currentFile().openFile == f && s.liveShown() {
		s.followColumn()
	}
}

// parseSmall brings the decoration of a file within markdownSyncLimit up
// to its text now, before the frame's sync, so what is measured for the
// caret is what will show.
func (s *State) parseSmall(f *openFile) {
	// Within the limit with its line endings, as parseLive counts it (two
	// bytes each at most): a larger file parses off the loop, and here is
	// no loop to send its parse back.
	if t := f.doc.Text(); f.live != nil && f.live.parsed == f.doc.Version() || t.Len()+2*(t.Lines()-1) > markdownSyncLimit {
		return
	}
	s.parseLive(f, flatte.Effects[State]{}, false)
}

// spliceLive keeps f's decoration aligned with an edit until its parse.
func spliceLive(f *openFile, e editor.Edit) {
	if f.live == nil || f.live.doc == nil {
		return
	}
	f.live.doc.Splice(e.From, e.To, e.Lines)
	f.live.version = f.doc.Version()
}

// carets is a view's reveal rule: the primary caret's line shows every
// marker, and another line the markers a span an extra cursor touches.
func carets(doc *editor.View) livemd.Carets {
	c := livemd.Carets{Extra: map[int][]int{}}
	sels, primary := doc.Sels()
	for i, sel := range sels {
		if i == primary {
			c.Line, c.Col = sel.Cursor.Line, sel.Cursor.Col
			continue
		}
		c.Extra[sel.Cursor.Line] = append(c.Extra[sel.Cursor.Line], sel.Cursor.Col)
	}
	return c
}

// Task boxes and quote bars are drawn as glyphs; a bullet as •; a number
// and an image stay as written.
const (
	pictureMark = "▣ "
	taskOpen    = "☐"
	taskDone    = "☑"
	quoteBar    = "│"
	bulletGlyph = "•"
)

// glyph is what a hidden marker of line l, whose source is src, shows as:
// nothing for the syntax around text (emphasis, links, code spans, fences,
// a heading's #), a bullet, a task box or a quote bar otherwise, and a
// line that is only a picture its caption.
func glyph(l livemd.Line, src string) func(livemd.Mark) string {
	return func(m livemd.Mark) string {
		switch m.Kind {
		case markdown.MarkBullet:
			if m.End-m.Start == 1 {
				return bulletGlyph
			}
			return src[m.Start:m.End] // a number stays as written
		case markdown.MarkQuote:
			return quoteBar
		case markdown.MarkTask:
			if strings.EqualFold(src[m.Start:m.End], "[x]") {
				return taskDone
			}
			return taskOpen
		case markdown.MarkFence:
			return fenceLanguage(src[m.Start:m.End])
		case markdown.MarkImage:
			if l.Src == "" {
				return src[m.Start:m.End] // a picture within text: as written
			}
			return pictureCaption(l)
		}
		return ""
	}
}

// fenceLanguage is what a hidden fence line shows: an opening fence's
// language (bash for ```bash), nothing for a closing one.
func fenceLanguage(fence string) string {
	lang, _, _ := strings.Cut(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(fence), "`~")), " ")
	return lang
}

// display is line i of v's file as shown, with the current cursors' reveal;
// without a decoration, the source.
func (v paneView) display(i int) livemd.Display {
	src := v.file.doc.Line(i)
	d := v.file.decoration()
	if !v.live() { // the file's decoration outlives this pane's live view (another pane, or the tab again)
		d = nil
	}
	if d == nil || i < 0 || i >= len(d.Lines) {
		if ins := v.inserts(i); len(ins) > 0 { // inlay hints (inlay.go)
			return livemd.Inserted(src, ins)
		}
		return livemd.Plain(src)
	}
	c := carets(v.file.doc)
	if h := v.state.hoverCode; h.file == v.file.openFile && v.index == v.state.pane { // the pointer over a link shows it as written
		c.Hovering, c.Hover = true, [2]int{h.pos.Line, h.pos.Col}
	}
	if v.tableFirstLine(i) { // its table is drawn under it
		return livemd.Plain("")
	}
	reveal := c.Revealer(d)
	return d.Display(i, src, func(m livemd.Mark) bool { return reveal(i, m) }, glyph(d.Lines[i], src))
}

// line is line i's live description (zero when none).
func (v paneView) line(i int) livemd.Line {
	if d := v.file.decoration(); d != nil && i >= 0 && i < len(d.Lines) {
		return d.Lines[i]
	}
	return livemd.Line{}
}

// lineText is line i as the view shows it: its source, or live with its
// markers hidden, or with its inlay hints. toDisp maps a source byte of
// the line to its display byte; toSrc maps a display byte back.
func (v paneView) lineText(i int) string {
	if !v.shownAsSource(i) {
		return v.display(i).Text
	}
	return v.file.doc.Line(i)
}

func (v paneView) toDisp(i, src int) int {
	if !v.shownAsSource(i) {
		return v.display(i).Disp(src)
	}
	return src
}

func (v paneView) toSrc(i, disp int) int {
	if !v.shownAsSource(i) {
		return v.display(i).Src(disp)
	}
	return disp
}

// shownAsSource reports line i shown byte for byte as its source: not
// live, and without inlay hints.
func (v paneView) shownAsSource(i int) bool { return !v.live() && !v.hinted(i) }

// livePalette is how a live Markdown line is drawn for one appearance.
type livePalette struct {
	runs  map[runKey]lipgloss.Style
	marks map[markdown.MarkKind]lipgloss.Style
	done  lipgloss.Style // a ticked task's text
	code  color.Color    // a code line's fill
}

// runKey is a run's style bits and whether it is a link.
type runKey struct {
	st   markdown.Style
	link bool
}

func livePaletteOf(p *theme.Palette) livePalette {
	return livePalette{
		runs:  map[runKey]lipgloss.Style{},
		marks: map[markdown.MarkKind]lipgloss.Style{markdown.MarkBullet: fg(p.TextMuted), markdown.MarkTask: fg(p.Accent), markdown.MarkQuote: fg(p.Accent), markdown.MarkFence: fg(p.TextMuted)},
		done:  fg(p.TextMuted).Strikethrough(true),
		code:  markdown.CodeFill(p),
	}
}

// run is how a styled run is drawn, in a heading of its level (0: none).
func (lp *livePalette) run(st markdown.Style, link bool, level int) lipgloss.Style {
	k := runKey{st, link}
	s, ok := lp.runs[k]
	if !ok {
		s = lipgloss.NewStyle()
		if st&markdown.Bold != 0 {
			s = s.Bold(true)
		}
		if st&markdown.Italic != 0 {
			s = s.Italic(true)
		}
		if st&markdown.Strike != 0 {
			s = s.Strikethrough(true)
		}
		if st&markdown.Mono != 0 {
			s = s.Background(lp.code)
		}
		if st&markdown.Subtle != 0 {
			s = s.Faint(true)
		}
		if link {
			s = s.Underline(true)
		}
		lp.runs[k] = s
	}
	if level > 0 { // the text's own color: its size and weight set it apart
		s = lipgloss.NewStyle().Bold(true)
		if link {
			s = s.Underline(true)
		}
	}
	return s
}

// headingScales is a heading line's zoom in a window, by level.
var headingScales = [7]float64{1, 1.6, 1.4, 1.2, 1, 1, 1}

// lineScale is line i's zoom in a window (layout.Text.Scale): a live
// heading's by its level, else 1. A terminal ignores it.
func (v paneView) lineScale(i int) float64 {
	l := v.line(i)
	if l.Level > 0 && v.live() {
		return headingScales[l.Level]
	}
	if _, ok := v.hiddenFence(i); ok {
		return fenceScale
	}
	return 1
}

// fenceScale is a hidden fence line's zoom: its language label in a
// smaller face, and a closing fence a thinner end to its block;
// fenceRoom is the room under a label, in lines, before the code.
const (
	fenceScale = 0.8
	fenceRoom  = 0.3
)

// hiddenFence is the label line i shows when it is a fence the caret is
// off (its language, "" for a closing fence), in a live view.
func (v paneView) hiddenFence(i int) (string, bool) {
	l := v.line(i)
	if !l.Code || !v.live() || v.file.doc.Cursor().Line == i {
		return "", false
	}
	for _, m := range l.Marks {
		if m.Kind == markdown.MarkFence {
			src := v.file.doc.Line(i)
			return fenceLanguage(src[m.Start:min(m.End, len(src))]), true
		}
	}
	return "", false
}

// fenceLabel reports whether line i shows a fence's language label.
func (v paneView) fenceLabel(i int) bool {
	lang, ok := v.hiddenFence(i)
	return ok && lang != ""
}

// fenceLabelRoom is the room under line i, in lines, around a fence's
// language label: under the label, and under the line before it (which
// its block's band rises into), so the label sits centred in its strip.
func (v paneView) fenceLabelRoom(i int) float64 {
	room := 0.0
	if v.fenceLabel(i) {
		room += fenceRoom
	}
	if next := v.nextLine(i + 1); next < v.file.doc.Lines() && v.fenceLabel(next) {
		room += fenceRoom
	}
	return room
}

// rowLines is the line each row in view shows, top first (a wrapped line
// once per row), as codeLines and wrappedLines lay them out.
func (v paneView) rowLines() []int {
	f := v.file
	n := max(v.rows, 1) + 1 // and the row the view may be part way into
	if !v.softWrap() {
		return v.visibleLines(f.scroll, n)
	}
	out := make([]int, 0, n)
	for r, i := v.top(), 0; i < n; i++ {
		out = append(out, r.line)
		next, moved := v.step(r, 1)
		if moved == 0 {
			break
		}
		r = next
	}
	return out
}

// codeCell is the code view's cell under m, origin being the view's top
// left in the frame. In a window a live view's headings are taller rows
// whose columns past the gutter are as wide as their zoom (lineScale), so
// the pointer maps through them; on a prose row (proseLine) it is the
// column boundary nearest the pointer.
func (s *State) codeCell(m flatte.MouseEvent, origin layout.Rect) (x, y int) {
	px, py := m.Point()
	x, y = m.X-origin.X, s.codeY(py-float64(origin.Y))
	v := s.paneView(s.pane)
	if !m.HasPrecise || !v.live() || y < 0 {
		return x, y
	}
	lines := v.rowLines()
	y, _, _ = v.rowUnder(lines, py-float64(origin.Y)+v.pane.frac)
	if y < len(lines) { // a click on a picture is on its line
		g, scale := float64(s.gutterCols(v.file.doc.Lines())), v.lineScale(lines[y])
		switch at := px - float64(origin.X); {
		case at < g:
		case v.proseLine(lines[y]) && v.softWrap(): // the nearest of its measured columns
			r, _ := v.step(v.top(), y)
			if c, ok := v.proseCell(r, at-g); ok {
				x = int(g) + c
			}
		case scale != 1:
			x = int(math.Floor(g + (at-g)/scale))
		}
	}
	return x, y
}

// rowUnder is the row of the rows in view (lines, as rowLines) at yf
// points-as-lines from the view's top, at their real heights, whether yf
// is in the room under it (a picture), and if so how far into it, in
// lines; len(lines) below the rows.
func (v paneView) rowUnder(lines []int, yf float64) (row int, inRoom bool, into float64) {
	top := 0.0
	for row, line := range lines {
		own := v.lineScale(line)
		if h := own + v.roomUnder(lines, row); yf < top+h {
			return row, yf >= top+own, yf - top - own
		}
		top += own + v.roomUnder(lines, row)
	}
	return len(lines), false, 0
}

// clickDiagram takes a press on a block drawn in place of its collapsed
// source: the caret goes into it (a table's, onto the row pressed), and
// its source shows again.
func (s *State) clickDiagram(m flatte.MouseEvent) bool {
	v := s.paneView(s.pane)
	if !m.HasPrecise || !v.live() {
		return false
	}
	_, py := m.Point()
	lines := v.rowLines()
	row, room, into := v.rowUnder(lines, py-float64(m.TargetRect.Y)+v.pane.frac)
	if !room {
		return false
	}
	c, ok := v.collapsedAfter(lines[row])
	if !ok {
		return false
	}
	at := buffer.Pos{Line: c.Start}
	if b := v.line(c.End).Table; b != nil {
		at.Line = v.tableLineAt(b, into)
	}
	v.file.doc.SetCursor(at, false)
	s.ensureVisible()
	return true
}

// roomUnder is the room under row k of the rows in view (lines, as
// rowLines), in lines: its line's picture under the line's last row.
func (v paneView) roomUnder(lines []int, k int) float64 {
	if k+1 < len(lines) && lines[k+1] == lines[k] {
		return 0
	}
	return v.pictureRoom(lines[k])
}

// liveRuns is line i's styled runs over its display dl: Markdown styles and
// links, code highlighting, and the glyphs standing for markers.
func (v paneView) liveRuns(i int, dl livemd.Display, lp *livePalette, st codeStyle) []styRun {
	l := v.line(i)
	var runs []styRun
	for _, r := range l.Runs {
		a, z := dl.Disp(r.Start), dl.Disp(r.End)
		if a < z {
			s := lp.run(r.Style, r.Link >= 0, l.Level)
			runs = append(runs, styRun{a, z, done(s, l), true})
		}
	}
	for _, sp := range l.Spans {
		a, z := dl.Disp(sp.Start), dl.Disp(sp.End)
		if a < z {
			s, styled := st.kinds[sp.Kind]
			runs = append(runs, styRun{a, z, s, styled})
		}
	}
	for _, m := range dl.Marks { // a ticked task's bullet and box are not struck through
		s, styled := lp.marks[m.Kind]
		runs = append(runs, styRun{m.From, m.To, s, styled})
	}
	slices.SortStableFunc(runs, func(a, b styRun) int { return a.start - b.start })
	return runs
}

// done strikes a ticked task's run through, faint.
func done(s lipgloss.Style, l livemd.Line) lipgloss.Style {
	if l.Task && l.Done {
		return s.Faint(true).Strikethrough(true)
	}
	return s
}

// mapSelection puts a line's selection, find matches, extra carets and
// diagnostics in display bytes: a range starting inside a hidden marker starts at the
// marker's glyph, one ending inside it ends after the glyph.
func mapSelection(sel lineSel, dl livemd.Display) lineSel {
	for k, r := range sel.ranges {
		sel.ranges[k] = [2]int{dl.Disp(r[0]), dl.DispEnd(r[1])}
	}
	for k, r := range sel.marks {
		sel.marks[k] = [2]int{dl.Disp(r[0]), dl.DispEnd(r[1])}
	}
	for k, c := range sel.carets {
		sel.carets[k] = dl.Disp(c)
	}
	for k, u := range sel.under {
		sel.under[k].from, sel.under[k].to = dl.Disp(u.from), dl.DispEnd(u.to)
	}
	return sel
}

// content renders bytes [from, to) of line i as the view shows them — the
// source, or a live line's display dl (zero: found again) — the first at
// display column col, with the line's selection. lst.line is the line's
// fill; a code line's when none, and a ticked task's text is struck through.
func (v paneView) content(i int, dl livemd.Display, from, to, col int, spans []syntax.Span, sel lineSel, lst codeStyle, lp *livePalette) string {
	if v.shownAsSource(i) {
		line := v.file.doc.Line(i)
		if to < 0 {
			to = len(line)
		}
		return renderRange(line, from, to, col, spans, sel, lst)
	}
	if !v.live() { // inlay hints in the code
		if dl.ToSrc == nil {
			dl = v.display(i)
		}
		if to < 0 {
			to = len(dl.Text)
		}
		return renderStyled(dl.Text, from, to, col, v.hintedRuns(dl, hintSpans(spans, lst), lst.inlay), mapSelection(sel, dl), lst)
	}
	if dl.ToSrc == nil {
		dl = v.display(i)
	}
	if to < 0 {
		to = len(dl.Text)
	}
	lst = v.liveStyle(i, lst, lp)
	return renderStyled(dl.Text, from, to, col, v.liveRuns(i, dl, lp, lst), mapSelection(sel, dl), lst)
}

// codeBandPad is how far a code block's band reaches left of its text, in
// points: the text's inset in it.
const codeBandPad = 10

// codeBands are the rounded boxes behind the code blocks in view, in a
// window: one per run of code rows, running out of the grid where the
// block goes on past the view, so only its own ends are rounded.
func (v paneView) codeBands(p *theme.Palette) []layout.Band {
	if !v.tall() {
		return nil
	}
	rows := v.rowLines()
	code := func(line int) bool { return line >= 0 && line < v.file.doc.Lines() && v.line(line).Code }
	fill := livePaletteOf(p).code
	col := v.state.gutterCols(v.file.doc.Lines())
	var out []layout.Band
	for k := 0; k < len(rows); {
		if !code(rows[k]) {
			k++
			continue
		}
		from := k
		for k < len(rows) && code(rows[k]) {
			k++
		}
		b := layout.Band{From: from, To: k, Col: col, Pad: codeBandPad, Fill: fill}
		if from > 0 && v.fenceLabel(rows[from]) && !v.hasBelow(rows[from-1]) { // into the room left above its label
			b.Rise = fenceRoom * v.state.line
		}
		if from == 0 && code(v.prevLine(rows[0]-1)) {
			b.From = -1
		}
		if k == len(rows) && code(v.nextLine(rows[k-1]+1)) {
			b.To = k + 1
		}
		out = append(out, b)
	}
	return out
}

// liveStyle is st for line i of a live view: a code line filled (unless
// st already fills it, as the caret's line), a ticked task's text struck
// through. The caller fills the rest of the row with st.line.
func (v paneView) liveStyle(i int, st codeStyle, lp *livePalette) codeStyle {
	if !v.live() {
		return st
	}
	l := v.line(i)
	if st.line == nil && l.Code && !v.tall() { // a window draws the block as one band (codeBands)
		st.line = lp.code
	}
	if l.Task && l.Done {
		st.base = &lp.done
	}
	return st
}

// linkAt is the link destination under p, when p is in a linked run.
func (v paneView) linkAt(p buffer.Pos) (string, bool) {
	d := v.file.decoration()
	if d == nil || p.Line < 0 || p.Line >= len(d.Lines) {
		return "", false
	}
	for _, r := range d.Lines[p.Line].Runs {
		if p.Col >= r.Start && p.Col < r.End && r.Link >= 0 && r.Link < len(d.Targets) {
			return d.Targets[r.Link], true
		}
	}
	return "", false
}

// taskBox reports whether p is on line i's task box: a click anywhere on
// its glyph lands within the box's bytes.
func (v paneView) taskBox(i int, p buffer.Pos) bool {
	l := v.line(i)
	return l.Task && p.Col >= l.Box[0] && p.Col <= l.Box[1]
}

// toggleTask flips the task box on line i of f: [ ] and [x] trade places
// as one undoable edit, the cursor after it.
func (s *State) toggleTask(view *editor.View, i int, fx flatte.Effects[State]) {
	f := s.currentFile().openFile
	l := s.paneView(s.pane).line(i)
	if !l.Task || l.Box[1] <= l.Box[0] || l.Box[1] > len(view.Line(i)) {
		return
	}
	box := strings.ToLower(view.Line(i)[l.Box[0]:l.Box[1]])
	to := "[x]"
	if box == "[x]" {
		to = "[ ]"
	}
	view.Checkpoint()
	view.SetCursor(buffer.Pos{Line: i, Col: l.Box[0]}, false)
	view.SetCursor(buffer.Pos{Line: i, Col: l.Box[1]}, true)
	e := view.Insert(to)
	view.Checkpoint()
	s.afterFileEdit(f, e, fx)
}

// rowHeight is line's height in the code view, in lines: in a window a
// live heading's zoom and the picture under it; one line otherwise.
func (v paneView) rowHeight(line int) float64 {
	if v.state.line <= 0 || !v.live() {
		return 1
	}
	return v.lineScale(line) + v.pictureRoom(line)
}

// ownHeight is line's own row in the view, without the picture under it:
// what must be in view for its caret to be.
func (v paneView) ownHeight(line int) float64 {
	if v.state.line <= 0 || !v.live() {
		return 1
	}
	return v.lineScale(line)
}

// fitsFrom reports whether line's row is within rows lines of view from
// top (the lines between take their real heights).
func (v paneView) fitsFrom(top, line, rows int) bool {
	if line < top {
		return false
	}
	h := 0.0
	for l := v.nextLine(top); l < line && l < v.file.doc.Lines(); l = v.nextLine(l + 1) {
		h += v.rowHeight(l)
		if h > float64(rows) {
			return false
		}
	}
	return h+v.ownHeight(line) <= float64(rows)+1e-9
}

// topShowing is the top from which line's row sits at the bottom of rows
// lines of view, as many lines above it as fit; withRoom counts the picture
// under it too (the view's end).
func (v paneView) topShowing(line, rows int, withRoom bool) int {
	h := v.ownHeight(line)
	if withRoom {
		h = v.rowHeight(line)
	}
	top := line
	for {
		prev := v.prevLine(top - 1)
		if prev < 0 {
			return top
		}
		h += v.rowHeight(prev)
		if h > float64(rows)+1e-9 {
			return top
		}
		top = prev
	}
}

// linesFitting is how many lines from top fit in rows lines of view (one
// at least): a page.
func (v paneView) linesFitting(top, rows int) int {
	n, h := 0, 0.0
	for l := v.nextLine(top); l < v.file.doc.Lines(); l = v.nextLine(l + 1) {
		h += v.rowHeight(l)
		if h > float64(rows)+1e-9 {
			break
		}
		n++
	}
	return max(n, 1)
}

// tall reports whether the view's rows can be taller than a line: a live
// view in a window.
func (v paneView) tall() bool { return v.state.line > 0 && v.live() }

// wrapRowHeight is wrapped row r's height in lines: its line's zoom, and
// with room the picture under the line's last row.
func (v paneView) wrapRowHeight(r vrow, withRoom bool) float64 {
	h := v.ownHeight(r.line)
	if withRoom {
		if rows, _ := v.lineRows(r.line); r.sub == len(rows)-1 {
			h += v.pictureRoom(r.line)
		}
	}
	return h
}

// wrapFits reports whether row r is within rows lines of view from row
// top, the rows between at their real heights.
func (v paneView) wrapFits(top, r vrow, rows int) bool {
	if r.before(top) {
		return false
	}
	h := 0.0
	for at := top; at.before(r); {
		h += v.wrapRowHeight(at, true)
		if h > float64(rows) {
			return false
		}
		next, moved := v.step(at, 1)
		if moved == 0 {
			break
		}
		at = next
	}
	return h+v.wrapRowHeight(r, false) <= float64(rows)+1e-9
}

// wrapTopShowing is the row from which r sits at the bottom of rows lines
// of view; withRoom counts the picture under it too (the view's end).
func (v paneView) wrapTopShowing(r vrow, rows int, withRoom bool) vrow {
	h, top := v.wrapRowHeight(r, withRoom), r
	for {
		prev, moved := v.step(top, -1)
		if moved == 0 {
			return top
		}
		h += v.wrapRowHeight(prev, true)
		if h > float64(rows)+1e-9 {
			return top
		}
		top = prev
	}
}
