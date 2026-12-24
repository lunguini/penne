package app

import (
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/livemd"
	"github.com/lunguini/penne/internal/syntax"
)

// Sticky scroll: while code is scrolled, the header lines of the functions
// and types around its top row stay pinned over it (up to a few, outermost
// first), so where you are in a long definition is always in view. A press
// on one goes to it.

const stickyPrefix = "sticky:" // + a header's line (0-based)

// stickyScopes are the definitions pinned over v's code view: those whose
// header scrolled above the first row left uncovered, outermost first, as
// indexes of the file's scopes. The pinned rows cover rows themselves, so
// a definition that begins under them needs a header too: the count is
// found by looking below the rows it covers until no more are found.
func (v paneView) stickyScopes() []int {
	f := v.file
	most := v.state.settings.cfg.Editor.StickyLines()
	if most == 0 || f == nil || !f.ready() || f.light() || v.live() || !f.structure.loaded {
		return nil
	}
	x := f.structure.scopes
	around := func(n int) (chain []int) {
		for _, i := range x.at(v.lineBelowTop(n), true) {
			if scopeKind(x.syms[i].Kind) {
				chain = append(chain, i)
			}
		}
		return chain
	}
	pins := around(0)
	for range most {
		n := min(len(pins), most)
		if n == 0 {
			break
		}
		next := around(n)
		if len(next) < n {
			break // the definitions end under the headers: they stay till then
		}
		grew := len(next) > n
		pins = next
		if !grew {
			break
		}
	}
	return pins[:min(len(pins), most)]
}

// lineBelowTop is the line n rows below the view's top (a fold's hidden
// lines and a wrapped line's rows counted as the view shows them).
func (v paneView) lineBelowTop(n int) int {
	if v.softWrap() {
		r, _ := v.step(v.top(), n)
		return r.line
	}
	return v.advance(v.snapLine(v.pane.scroll), n)
}

// keepBelowSticky scrolls the view up until the caret's line is below the
// pinned headers, which cover the rows at its top: revealing the caret
// must not leave it under them. Each move changes what is pinned, so it
// tries again, a few times.
func (v paneView) keepBelowSticky() {
	f := v.file
	for range config.StickyMax + 1 {
		n := len(v.stickyScopes())
		if n == 0 {
			return
		}
		caret := f.doc.Cursor()
		var y int
		if v.softWrap() {
			y = v.rowsBetween(v.top(), v.rowOf(caret), n)
		} else {
			y = v.visibleIndex(v.snapLine(f.scroll), caret.Line)
		}
		if y < 0 || y >= n {
			return
		}
		if v.softWrap() {
			r, _ := v.step(v.top(), y-n)
			v.setTop(r)
		} else {
			f.scroll = v.advance(f.scroll, y-n)
		}
		f.frac = 0
	}
}

// stickyNode is the pinned headers as an overlay over the code view's top,
// nil when none are pinned: each header drawn as the code draws it, with
// its line number, over the pane's own surface, and in a window a hairline
// under them.
func (v paneView) stickyNode(p *theme.Palette, g bool) layout.Node {
	scopes := v.stickyScopes()
	if len(scopes) == 0 {
		return nil
	}
	s, f := v.state, v.file
	pal, lp := codePaletteOf(p), livePaletteOf(p)
	st := s.codeStyleOf(p, pal)
	cols := s.gutterCols(f.doc.Lines())
	kids := make([]layout.Node, 0, len(scopes)+1)
	for _, i := range scopes {
		line := f.structure.scopes.syms[i].Line
		var spans []syntax.Span
		if f.colors != nil {
			spans = f.colors.Line(line)
		}
		spans = f.tokens.over(spans, line)
		text := shiftCells(v.content(line, livemd.Display{}, 0, -1, 0, spans, lineSel{}, st, &lp), f.left)
		row := s.gutterText(pal.gutter, cols, line, "", pal.gutter, "", "", pal.gutter, "") + text
		kids = append(kids, layout.Col{
			NodeBase: layout.NodeBase{ID: v.id(stickyPrefix + strconv.Itoa(line)), W: layout.Grow(1), H: layout.Fixed(1), Box: layout.Box{Interactive: g}},
			Children: []layout.Node{layout.Text{String: row}},
		})
	}
	if g {
		kids = append(kids, hrule(g))
	}
	// Opaque, or the code shows through: the pane's content surface.
	box := layout.Box{Fill: layout.FillContent}
	if !g {
		box = layout.Box{Background: p.Chrome}
	}
	return layout.Col{
		NodeBase: layout.NodeBase{ID: v.id(idSticky), Overlay: true, Anchor: v.id(idEditorBody), At: &layout.Point{}, W: layout.Grow(1), H: layout.Auto(), NoPadding: true, Box: box},
		Children: kids,
	}
}

const idSticky = "sticky"

// stickyMouse handles a pointer event on a pinned header: a press goes to
// the header; anything else (the wheel, another button) is the code's
// beneath it, so it is retargeted there.
func (s *State) stickyMouse(m *flatte.MouseEvent, fx flatte.Effects[State]) bool {
	rest, ok := strings.CutPrefix(m.Target, stickyPrefix)
	if !ok && m.Target != idSticky {
		return false
	}
	line, err := strconv.Atoi(rest)
	if m.Button != flatte.MouseLeft || m.Action != flatte.MousePress || !ok || err != nil {
		m.Target = idEditorBody
		return false
	}
	s.focus.Select(int(PaneEditor))
	f := s.currentFile()
	for _, sym := range f.structure.symbols {
		if sym.Line == line && scopeKind(sym.Kind) {
			s.openAt(place{path: f.path, line: line + 1, col: sym.Col + 1}, fx)
			break
		}
	}
	return true
}
