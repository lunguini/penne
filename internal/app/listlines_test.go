package app

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/vcs"
)

// longList is one of the lists that draw only the rows in view, and how a
// test gives it n rows.
type longList struct {
	view    string
	content string
	fill    func(n int)
	rowIDs  func() []string
	scroll  *glide
	lines   *listLines
	tool    string
}

// longLists are s's, by name. s has a Go file of 200 functions open.
func longLists(s *State) map[string]longList {
	ids := func(n int, prefix string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = prefix + strconv.Itoa(i)
		}
		return out
	}
	return map[string]longList{
		"Outline": {idOutlineView, idOutlineContent, func(n int) {
			s.outline.filter.SelectAll()
			s.outline.filter.InsertText(map[bool]string{true: "F00", false: "F"}[n < 20])
		}, func() (out []string) {
			for _, r := range s.shownOutlineRows() {
				out = append(out, outlineRowPrefix+r.key)
			}
			return out
		}, &s.outline.scroll, &s.outline.lines, toolOutline},
		"Find in Files": {idSearchView, idSearchContent, func(n int) {
			s.search.query.SelectAll()
			s.search.query.InsertText("x")
			s.search.rows = []searchRow{{kind: searchFile, label: "a.go", path: "a.go", count: n}}
			for i := range n {
				s.search.rows = append(s.search.rows, searchRow{kind: searchHit, digits: 3, hit: search.Hit{Match: editor.Match{From: buffer.Pos{Line: i}, To: buffer.Pos{Line: i, Col: 1}}, Text: "x"}})
			}
		}, func() []string { return ids(len(s.search.rows), searchRowPrefix) }, &s.search.scroll, &s.search.lines, toolSearch},
		"Commit": {idCommitView, idCommitContent, func(n int) {
			s.commit.noRepo, s.commit.loaded = false, true
			s.commit.rows = []commitRow{{area: vcs.Unstaged, header: true, count: n}}
			for i := range n {
				s.commit.rows = append(s.commit.rows, commitRow{area: vcs.Unstaged, entry: vcs.Entry{Path: fmt.Sprintf("f%d.go", i)}})
			}
		}, func() []string { return ids(len(s.commit.rows), commitRowPrefix) }, &s.commit.scroll, &s.commit.lines, toolCommit},
		"Git Log": {idLogView, idLogContent, func(n int) {
			l := &s.gitLog
			l.open, l.loading, l.err, l.more = true, false, nil, false
			l.commits, l.rows = nil, make([]vcs.GraphRow, n)
			for i := range n {
				l.commits = append(l.commits, vcs.LogCommit{CommitInfo: vcs.CommitInfo{Hash: strconv.Itoa(i), Summary: "commit"}})
			}
		}, func() []string { return ids(len(s.gitLog.commits), logRowPrefix) }, &s.gitLog.scroll, &s.gitLog.lines, ""},
		"Git Log's branches": {idLogTreeView, idLogTreeContent, func(n int) {
			s.gitLog.open, s.gitLog.tree.open = true, new(true) // kept where the messages would take its room
			info := vcs.BranchState{Top: "/r", Branch: "main"}
			for i := range n {
				info.Local = append(info.Local, vcs.Branch{Name: fmt.Sprintf("b%d", i)})
			}
			s.branches.info, s.branches.tree = info, buildRefTree(info)
		}, func() (out []string) {
			for _, r := range s.logTreeRows().rows {
				out = append(out, logRefPrefix+r.key)
			}
			return out
		}, &s.gitLog.tree.scroll, &s.gitLog.tree.lines, ""},
	}
}

// listFrame draws s twice in a frame cols by rows, as a window host does or
// a terminal's, and returns the last frame's rects.
func listFrame(s *State, window bool, cols, rows int) map[string]layout.PointRect {
	Handle(s, flatte.ResizeEvent{Width: cols, Height: rows}, flatte.Effects[State]{})
	if window {
		m := windowMetrics
		m.Sizes, m.ControlHeight = theme.Default().Size, theme.Default().Size.Control
		wl := flatte.LayoutEvent{Line: m.Line}
		windowFrame(s, wl, m, nil)
		return layout.LayoutScene(View(s, flatte.RenderContext{Width: cols, Height: rows, Graphical: true}).Root, float64(cols)*m.Column, float64(rows)*m.Line, m).Rects
	}
	out := map[string]layout.PointRect{}
	for range 3 {
		_, comp := flatte.ComposeFrame(View(s, flatte.RenderContext{Width: cols, Height: rows}), cols, rows)
		Handle(s, flatte.LayoutEvent{Frame: layout.Rect{W: cols, H: rows}, Rects: comp.Rects}, flatte.Effects[State]{})
		clear(out)
		for id, r := range comp.Rects {
			out[id] = layout.PointRect{X: float64(r.X), Y: float64(r.Y), W: float64(r.W), H: float64(r.H)}
		}
	}
	return out
}

// A list that goes short, long, short and long, scrolled to its end each
// time, and is resized, always draws rows to the bottom of its view.
func TestLongListsFillTheirView(t *testing.T) {
	t.Parallel()
	src := "package demo\n\n"
	for i := range 200 {
		src += fmt.Sprintf("func F%03d() {}\n", i)
	}
	for _, name := range []string{"Outline", "Find in Files", "Commit", "Git Log", "Git Log's branches"} {
		for _, window := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/window=%v", name, window), func(t *testing.T) {
				t.Parallel()
				d := outlineApp(t, "many.go", src)
				s := d.State()
				s.setTool(toolOutline, false)
				l := longLists(s)[name]
				if l.tool != "" {
					s.setTool(l.tool, true)
				}
				check := func(what string, n, height int) {
					t.Helper()
					l.fill(n)
					rects := listFrame(s, window, 220, height)
					ids := l.rowIDs()
					view, ok := rects[l.view]
					if !ok || view.H <= 0 {
						t.Fatalf("%s: %s is not laid out", what, l.view)
					}
					// Rows cover the view from its top to its bottom, or to the last row.
					const pad = 9.0 // a view's own padding, at most
					rowH, reached := 0.0, view.Y+pad
					for _, id := range ids {
						if r, ok := rects[id]; ok && r.Y <= reached+0.5 {
							rowH, reached = r.H, max(reached, r.Y+r.H)
						}
					}
					if end, ok := rects[ids[len(ids)-1]]; reached+pad < view.Y+view.H && (!ok || end.Y+end.H > reached+0.5 || rowH == 0) {
						t.Fatalf("%s: %d rows drawn down to %v of a view %+v", what, len(ids), reached, view)
					}
					line := 1.0
					if window {
						line = windowMetrics.Line
					}
					if got := l.lines.row * line; got < rowH-0.01 || got > rowH+0.01 {
						t.Fatalf("%s: a row is recorded %v tall, drawn %v", what, got, rowH)
					}
				}
				check("short", 3, 50)
				check("long", 200, 50)
				l.scroll.at = 100
				check("long, scrolled", 200, 50)
				check("short again", 3, 50)
				check("long again", 200, 50)
				check("taller", 200, 90)
				check("lower", 200, 40)
				check("short, taller", 3, 90)
				check("long in it", 200, 90)

				// A row revealed from above or below is whole in the view.
				for _, i := range []int{100, 20, 199} {
					l.scroll.at = l.lines.reveal(l.scroll.at, i, !window)
					rects := listFrame(s, window, 220, 90)
					view, r := rects[l.view], rects[l.rowIDs()[i]]
					if r.H == 0 || r.Y < view.Y-0.5 || r.Y+r.H > view.Y+view.H+0.5 {
						t.Fatalf("row %d revealed at %+v in %+v", i, r, view)
					}
				}

				// The wheel's end is the last row's.
				l.scroll.at = s.clampGlide(1e6, l.view, l.content)
				rects := listFrame(s, window, 220, 90)
				ids := l.rowIDs()
				if view, r := rects[l.view], rects[ids[len(ids)-1]]; r.H == 0 || r.Y+r.H > view.Y+view.H+windowMetrics.Line/2 {
					t.Fatalf("scrolled to the end: the last row %+v, in %+v", r, view)
				}
			})
		}
	}
}
