package app

import (
	"context"
	"fmt"
	"image/color"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/codestyle"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/workspace"
)

const idFindWinPreview = "findwin.preview"

// findPreview is the Find window's preview: the picked hit's file with the
// hit's line in the middle until it is scrolled, or the picked file from
// its start. The file is read and chunked for highlighting off the loop
// (an open one's text is there at once); until then the lines that came
// with the hit show, in their place.
type findPreview struct {
	file    previewFile
	note    string // in place of lines: loading, or why there are none
	loading bool
	whole   bool // text is the file
	text    buffer.Text
	colors  *syntax.Colors
	color   bool // a highlighting pass runs

	style codestyle.Style // what the project says of the file; the last one's until it is read

	hit   previewHit
	near  []string // the lines around the hit, the first at line first
	first int
	spans [][]syntax.Span

	scroll glide
	moved  bool // scrolled by hand: the hit no longer keeps it
}

// previewFile is a file as it was: an open one at a version, or one on
// disk as a search read it.
type previewFile struct {
	path    string
	version uint64 // an open file's, plus one
	stamp   workspace.FileStamp
}

// previewHit is the match shown, on line (-1: none) with text, and where a
// line too long for the preview starts: at byte lead, column leadCol. end
// is the match's end column.
type previewHit struct {
	match        editor.Match
	line         int
	text         string
	lead         int
	leadCol, end int
}

// at reports whether p is h.
func (p previewHit) at(h search.Hit) bool {
	return p.line == h.Match.From.Line && p.match.From == h.Match.From && p.match.To == h.Match.To && p.text == h.Text
}

// previewLead is how much of a long line shows before its match, in
// characters.
const previewLead = 12

// previewTabs is the tab stops of the file previewed.
func (s *State) previewTabs() editor.Tabs {
	p := &s.findWin.preview
	return s.tabsAt(p.file.path, p.style)
}

func (s *State) previewHitOf(h search.Hit) previewHit {
	tabs := s.previewTabs()
	from := h.Match.From.Col
	lead := from
	for range previewLead {
		_, n := utf8.DecodeLastRuneInString(h.Text[:lead])
		lead -= n
	}
	leadCol := tabs.DisplayCol(h.Text, lead)
	return previewHit{match: h.Match, line: h.Match.From.Line, text: h.Text, lead: lead, leadCol: leadCol,
		end: leadCol + tabs.DisplayCol(h.Text[lead:], h.Match.To.Col-lead)}
}

// line is line i of the file, as far as it is known.
func (p *findPreview) line(i int) (string, bool) {
	switch {
	case p.whole:
		return p.text.Line(i), i < p.text.Lines()
	case i >= p.first && i-p.first < len(p.near):
		return p.near[i-p.first], true
	}
	return "", false
}

// spansOf is line i's highlighting: the file's, else the hit's own lines'.
func (p *findPreview) spansOf(i int) []syntax.Span {
	if p.whole && p.colors != nil {
		if spans := p.colors.Line(i); spans != nil {
			return spans
		}
	}
	if k := i - p.first; k >= 0 && k < len(p.spans) {
		return p.spans[k]
	}
	return nil
}

// lines is how many lines there are to show, up to the last one known.
func (p *findPreview) lines() int {
	if p.whole {
		return p.text.Lines()
	}
	return p.first + len(p.near)
}

// at is the first line shown in a preview visible lines tall.
func (p *findPreview) at(visible float64) float64 {
	at := p.scroll.at
	if !p.moved && p.hit.line >= 0 {
		at = float64(p.hit.line) - math.Floor((visible-1)/2)
	}
	return clampScrollOffset(at, float64(p.lines())-visible)
}

// scrollFindPreview scrolls the preview by lines.
func (s *State) scrollFindPreview(by float64, fx flatte.Effects[State]) {
	p := &s.findWin.preview
	visible := s.findShapeNow().lines
	p.scroll.at, p.moved = clampScrollOffset(p.at(visible)+by, float64(p.lines())-visible), true
	s.colorizeFindPreview(fx)
}

// previewFileOf is path as it is now: open, or on disk with stamp.
func (s *State) previewFileOf(path string, stamp workspace.FileStamp) previewFile {
	if open, ok := s.files[path]; ok && open.ready() {
		return previewFile{path: path, version: open.doc.Version() + 1}
	}
	return previewFile{path: path, stamp: stamp}
}

// followFindPreview points the preview at what is picked: a hit in its
// file, or a file.
func (s *State) followFindPreview(fx flatte.Effects[State]) {
	fw := &s.findWin
	p := &fw.preview
	if fw.files {
		if fw.cursor < 0 || fw.cursor >= len(fw.names) {
			*p = findPreview{hit: previewHit{line: -1}}
			return
		}
		f := fw.names[fw.cursor]
		file := s.previewFileOf(treePath(f.File), workspace.FileStamp{})
		if p.file == file && p.hit.line < 0 {
			return
		}
		*p = findPreview{file: file, style: p.style, hit: previewHit{line: -1}}
		s.readFindPreview(f.Path, fx)
		return
	}
	sr := &fw.search
	i := sr.hitAt(sr.sel)
	if i < 0 {
		*p = findPreview{hit: previewHit{line: -1}}
		return
	}
	row, top := sr.rows[i], sr.rows[max(sr.fileRowOf(i), 0)]
	file, h := s.previewFileOf(row.path, top.stamp), row.hit
	if p.file == file && p.hit.at(h) {
		return
	}
	if p.file != file || !p.whole && !p.loading {
		*p = findPreview{file: file, style: p.style}
	}
	p.hit, p.scroll, p.moved = s.previewHitOf(h), glide{}, false
	if p.whole && p.shows(p.text) {
		s.colorizeFindPreview(fx)
		return
	}
	p.whole = false
	p.first, p.near = h.Match.From.Line-len(h.Before), slices.Concat(h.Before, []string{h.Text}, h.After)
	p.spans = nil
	if len(h.Text) <= largeLineChars {
		if r, ok := syntax.Highlight(row.path, p.near); ok {
			p.spans = r.Lines
		}
	}
	if !p.loading {
		s.readFindPreview(top.disk, fx)
	}
}

// shows reports whether text has the hit where the search found it: a file
// changed since shows the lines that came with the hit instead.
func (p *findPreview) shows(text buffer.Text) bool {
	return p.hit.line < 0 || p.hit.line < text.Lines() && text.Line(p.hit.line) == p.hit.text
}

// readFindPreview reads the preview's file, an open one's text or the disk's.
func (s *State) readFindPreview(disk string, fx flatte.Effects[State]) {
	p := &s.findWin.preview
	file := p.file
	lang, _ := s.languageFor(file.path)
	var open *buffer.Text
	if file.version > 0 {
		t := s.files[file.path].doc.Text()
		open = &t
		if p.shows(t) {
			p.text, p.whole = t, true
		}
	} else if p.hit.line < 0 {
		p.note = "Loading…"
	}
	p.loading = true
	type read struct {
		text   buffer.Text
		colors *syntax.Colors
		style  codestyle.Style
		note   string
	}
	flatte.Latest(fx, "findwin.preview",
		func(ctx context.Context) (r read, _ error) {
			r.style = codestyle.NewReader().For(disk)
			if open != nil {
				r.text = *open
			} else {
				if fi, err := os.Stat(disk); err == nil && fi.Size() > search.MaxFileBytes {
					r.note = "Too large to preview"
					return r, nil
				}
				f, err := workspace.ReadPath(disk)
				if err != nil { // binary, gone, unreadable
					return r, err
				}
				r.text = buffer.New(f.Lines)
			}
			if ctx.Err() == nil && !largeText(r.text) {
				r.colors = colorsFor(file.path, r.text, lang)
			}
			return r, nil
		},
		func(s *State, r read, err error) {
			p := &s.findWin.preview
			if p.file != file {
				return
			}
			if err != nil {
				r.note = "No preview"
			}
			p.loading, p.note = false, r.note
			if p.style != r.style {
				p.style = r.style
				if h := p.hit; h.line >= 0 {
					p.hit = s.previewHitOf(search.Hit{Match: h.match, Text: h.text})
				}
			}
			if r.note != "" || !p.shows(r.text) {
				p.whole = false
				return
			}
			p.text, p.colors, p.whole = r.text, r.colors, true
			s.colorizeFindPreview(fx)
		})
}

// colorizeFindPreview highlights the lines around those the preview shows,
// off the loop.
func (s *State) colorizeFindPreview(fx flatte.Effects[State]) {
	p := &s.findWin.preview
	if !p.whole || p.colors == nil || p.color {
		return
	}
	visible := s.findShapeNow().lines
	near := int(p.at(visible) + visible/2)
	p.colors.Forget(near)
	jobs := p.colors.Want(near, passLines)
	if len(jobs) == 0 {
		return
	}
	p.color = true
	path, colors := p.file.path, p.colors
	flatte.Go(fx, "findwin.highlight",
		func(context.Context) (map[uint64][][]syntax.Span, error) {
			return syntax.RunJobsForLanguage(path, colors.Language(), jobs, nil), nil
		},
		func(s *State, res map[uint64][][]syntax.Span, _ error) {
			if p := &s.findWin.preview; p.colors == colors {
				p.color = false
				colors.Apply(jobs, res)
				s.colorizeFindPreview(fx)
			}
		})
}

// findPreviewNode is the preview: the lines in view with their numbers,
// highlighted, the hit's line and match marked; a note when there are none.
func (s *State) findPreviewNode(sh findShape, pal *theme.Palette) layout.Node {
	p := &s.findWin.preview
	base := layout.NodeBase{ID: idFindWinPreview, W: layout.Grow(1), H: layout.Grow(1), NoPadding: true}
	total := p.lines()
	if p.note != "" && total == 0 {
		return layout.Col{NodeBase: base, Children: []layout.Node{layout.Label{NodeBase: layout.NodeBase{PadLeft: 1, PadRight: 1, PadTop: 1}, Text: p.note, Style: subtle, Truncate: true}}}
	}
	code := codePaletteOf(pal)
	st := codeStyle{kinds: code.kinds, match: bg(pal.Match), tabs: s.previewTabs()}
	at := p.at(sh.lines)
	first := int(at)
	end := min(first+int(math.Ceil(sh.lines))+1, total)
	digits := max(len(strconv.Itoa(total)), 3)
	width := max(sh.cols-digits-2, 1)
	out := make([]string, 0, max(end-first, 0))
	for i := first; i < end; i++ {
		line, known := p.line(i)
		if !known {
			out = append(out, "")
			continue
		}
		gutter, number := code.gutter, fmt.Sprintf("%*d  ", digits, i+1)
		if i != p.hit.line {
			out = append(out, gutter.Render(number)+s.previewLine(line, p.spansOf(i), 0, 0, width, lineSel{}, st))
			continue
		}
		lst := st
		lst.line = s.currentLine(pal)
		marks := lineSel{marks: [][2]int{{p.hit.match.From.Col, p.hit.match.To.Col}}}
		from, col, cut := 0, 0, ""
		if p.hit.end > width && p.hit.lead > 0 { // a long line, from its match
			from, col, cut = p.hit.lead, p.hit.leadCol, "…"
		}
		text := cutMark(code.gutter, lst.line).Render(cut) + s.previewLine(line, p.spansOf(i), from, col, width, marks, lst)
		out = append(out, code.gutterCur.Render(number)+fillLine(text, lst.line, width))
	}
	inset := layout.Col{NodeBase: layout.NodeBase{H: layout.MenuInsetSize(), NoPadding: true}} // level with the first result
	view := layout.NodeBase{ID: idFindWinPreview + ".view", W: layout.Grow(1), H: layout.Grow(1), NoPadding: true}
	return layout.Col{NodeBase: base, Children: []layout.Node{inset, s.scrolled(layout.Scroll{NodeBase: view, Child: layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), NoPadding: true}, Children: []layout.Node{
		s.listSpacer(first, 1),
		layout.Text{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1}, String: strings.Join(out, "\n")},
		s.listSpacer(max(total-end, 0), 1),
	}}}, glide{at: at})}}
}

// cutMark is style on a line's background.
func cutMark(style lipgloss.Style, line color.Color) lipgloss.Style {
	if line == nil {
		return style
	}
	return style.Background(line)
}

// previewLine is what shows of line in width columns from byte from, at
// display column col: a line's length costs nothing.
func (s *State) previewLine(line string, spans []syntax.Span, from, col, width int, sel lineSel, st codeStyle) string {
	to := from + st.tabs.ColAt(line[from:], width)
	lo, _ := slices.BinarySearchFunc(spans, from, func(sp syntax.Span, at int) int { return sp.End - at })
	hi, _ := slices.BinarySearchFunc(spans, to, func(sp syntax.Span, at int) int { return sp.Start - at })
	return renderRange(line, from, to, col, spans[lo:max(hi, lo)], sel, st)
}
