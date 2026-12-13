package app

import (
	"strconv"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/vcs"
)

// The branch popover's rows are a menu's at every density, roomier than
// the Files tree's, and a pointer anywhere on a row (its top and bottom
// edges too) lands on that row, not its neighbour.
func TestBranchPopoverRowsFollowTheDensitysMenuMetrics(t *testing.T) {
	t.Parallel()
	for _, density := range []string{config.DensityCompact, "", config.DensityComfortable} {
		s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
		s.settings.cfg.Appearance.Density = density
		s.branches.info = vcs.BranchState{Top: s.root, Branch: "feature/islands",
			Local: []vcs.Branch{{Name: "feature/islands", Current: true}, {Name: "main"}, {Name: "fix/split-drag"}}}
		s.branches.open, s.branches.sub = true, -1
		design := themeFor(s.settings.cfg.Appearance)
		sizes := theme.Default().Size
		if design != nil {
			sizes = design.Size
		}
		m := windowMetrics
		m.Sizes = sizes
		sc := layout.LayoutScene(View(s, flatte.RenderContext{Width: 140, Height: 40, Graphical: true}).Root, 140*m.Column, 40*m.Line, m)
		for i := range 3 {
			id := branchRowPrefix + strconv.Itoa(i)
			r, ok := sc.Rects[id]
			if !ok || r.H != sizes.MenuRow || r.H <= sizes.Row {
				t.Fatalf("density %q: row %d %+v, want %v tall (a tree row %v)", density, i, r, sizes.MenuRow, sizes.Row)
			}
			for _, y := range []float64{r.Y + 0.5, r.Y + r.H/2, r.Y + r.H - 0.5} {
				if got, _ := sc.HitTest(r.X+r.W/2, y); got != id {
					t.Errorf("density %q: pointer at %v on row %d hits %q", density, y, i, got)
				}
			}
		}
	}
}

// The title bar is a fixed strip (TitleBarPoints, where AppKit centers the
// window buttons): at every density its controls (the workspace and branch
// buttons, the search field) sit in it with at least 5 points above and
// below, the density's control height where that fits.
func TestTitleBarControlsFitTheStripAtEveryDensity(t *testing.T) {
	t.Parallel()
	for _, density := range []string{config.DensityCompact, "", config.DensityComfortable} {
		s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
		s.settings.cfg.Appearance.Density = density
		s.branches.info = vcs.BranchState{Top: s.root, Branch: "main", Local: []vcs.Branch{{Name: "main", Current: true}}}
		sizes := theme.Default().Size
		if design := themeFor(s.settings.cfg.Appearance); design != nil {
			sizes = design.Size
		}
		m := windowMetrics
		m.Sizes = sizes
		sc := layout.LayoutScene(View(s, flatte.RenderContext{Width: 140, Height: 40, Graphical: true}).Root, 140*m.Column, 40*m.Line, m)
		want := min(sizes.Control, TitleBarPoints-10)
		for _, id := range []string{idSpaceButton, idBranchButton, idGoToFile} {
			r, ok := sc.Rects[id]
			if !ok || r.H != want || r.Y < 5 || r.Y+r.H > TitleBarPoints-5 {
				t.Errorf("density %q: %s %+v, want %v tall inside the %vpt strip with 5pt around it", density, id, r, want, TitleBarPoints)
			}
		}
	}
}
