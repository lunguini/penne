package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// The lines Find in Files finds are code: in the editor's font and colors, in
// the window and in the pane, the match still marked, and the picked row
// plain on its fill. Scrolling colors what comes into view.
func TestFoundLinesAreCode(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	for i := range 120 {
		fmt.Fprintf(&b, "const needle%d = 'text' // words\n", i)
	}
	d := launch(t, restoreRoot(t, map[string]string{"a.ts": b.String()}))
	d.Resize(160, 45)
	s := d.State()
	s.openFindFor(false, "needle", "", firstFx(s))
	d.Settle()
	kinds := codePaletteOf(darkPalette()).kinds
	hits := func(sr *searchState, from, to int) {
		t.Helper()
		n := 0
		for i := from; i < to && i < len(sr.rows); i++ {
			row := sr.rows[i]
			if row.kind != searchHit {
				continue
			}
			n++
			text, a, z := row.hit.Preview(200)
			runs := s.hitRuns(sr, i, text, a, z, kinds)
			colored, joined := false, ""
			for _, r := range runs {
				joined += r.Text
				if r.Style.Role != layout.TextCode {
					t.Fatalf("row %d: %q is not in the code font", i, r.Text)
				}
				colored = colored || strings.HasPrefix(r.Text, "const") && r.Style.Fg != nil
				if r.Text == "needle" && r.Style.Color != layout.ColorAccent {
					t.Fatalf("row %d: the match is not marked", i)
				}
			}
			if joined != text {
				t.Fatalf("row %d reads %q, not %q", i, joined, text)
			}
			if colored == (i == sr.sel) {
				t.Fatalf("row %d (picked %d) colored: %v", i, sr.sel, colored)
			}
		}
		if n == 0 {
			t.Fatal("no hits")
		}
	}
	d.Settle()
	fw := &s.findWin
	hits(&fw.search, 0, 6)
	for range 100 {
		d.Send(key(flatte.KeyDown))
	}
	d.Settle()
	hits(&fw.search, 98, 101)
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper}) // Open in Pane
	d.Settle()
	hits(&s.search, max(s.search.sel-3, 0), s.search.sel+1)
}
