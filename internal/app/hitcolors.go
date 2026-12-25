package app

import (
	"context"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/syntax"
)

// hitColors are the colors of the lines Find in Files found, for the rows in
// view: each line highlighted by itself, off the loop, as a usage's is
// (lineSpans), and kept.
type hitColors struct {
	lines map[hitLine][]syntax.Span
	busy  bool // some are being highlighted
}

// hitLine is a line found: its text, and the file, which says its language.
type hitLine struct{ path, text string }

// maxHitColors is how many lines' colors are kept.
const maxHitColors = 2000

func (r searchRow) line() hitLine { return hitLine{r.path, r.hit.Text} }

// colorHits highlights the found lines that came into view, in the Find window
// and the pane.
func (s *State) colorHits(fx flatte.Effects[State]) {
	c := &s.hitColors
	if c.busy {
		return // the rest once these land
	}
	var want []hitLine
	add := func(sr *searchState, row int) {
		if r := sr.rows[row]; r.kind == searchHit && len(r.hit.Text) <= usageColored {
			if _, ok := c.lines[r.line()]; !ok {
				want = append(want, r.line())
			}
		}
	}
	if fw := &s.findWin; s.activeOverlay() == overlayFindWin && !fw.files {
		sh := s.findShapeNow()
		for i := max(fw.top-1, 0); i < min(fw.top+int(sh.rows)+2, len(fw.search.rows)); i++ {
			add(&fw.search, i)
		}
	}
	if sr := &s.search; s.toolOn(toolSearch) && len(sr.rows) > 0 {
		shown := sr.shown()
		first, end, _ := sr.lines.window(len(shown), sr.scroll.at)
		for _, i := range shown[first:end] {
			add(sr, i)
		}
	}
	if len(want) == 0 {
		return
	}
	c.busy = true
	flatte.Go(fx, "search.colors", func(context.Context) ([][]syntax.Span, error) {
		spans := make([][]syntax.Span, len(want))
		for i, l := range want {
			spans[i] = lineSpans(l.path, l.text)
		}
		return spans, nil
	}, func(s *State, spans [][]syntax.Span, _ error) {
		c := &s.hitColors
		c.busy = false
		if c.lines == nil || len(c.lines) > maxHitColors {
			c.lines = map[hitLine][]syntax.Span{}
		}
		for i, l := range want[:len(spans)] {
			c.lines[l] = spans[i]
		}
		s.colorHits(fx)
	})
}
