package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/markdown"
)

var wideRow = "| " + strings.Repeat("a long cell value | ", 12) + "\n|" + strings.Repeat("---|", 12) + "\n"

const tableDoc = "# T\n\n| L | C | R |\n|:--|:-:|--:|\n| a | **b** | `c` |\n| d | e | f |\n\npara\n| x |\n|---|\n"

// tableWindow is src open live in a window, its tables collapsed as a
// frame finds them.
func tableWindow(t *testing.T, src string) *State {
	t.Helper()
	d := openMarkdown(t, map[string]string{"a.md": src}, "a.md")
	s := d.State()
	s.line = 16
	d.Resize(160, 50)
	d.Settle()
	s.line = 16 // the terminal driver's layout set it back
	if s.pointRects == nil {
		s.pointRects = map[string]layout.PointRect{}
	}
	s.pointRects[idEditorBody] = layout.PointRect{W: float64(s.editorBody.W) * 8, H: float64(s.editorBody.H) * 16}
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 0}, false)
	s.syncCollapsed()
	return s
}

// Off the caret a table's lines collapse and the table hangs under the
// line before it (a paragraph's too), as tall as its rows and hairlines;
// the caret in it shows its source alone.
func TestMarkdownTableInPlaceOfItsSource(t *testing.T) {
	t.Parallel()
	s := tableWindow(t, tableDoc)
	v := s.paneView(s.pane)
	doc := s.currentFile().doc
	if c := doc.Collapsed(); len(c) != 2 || c[0].Start != 2 || c[0].End != 5 || c[1].Start != 8 || c[1].End != 9 {
		t.Fatalf("collapsed = %+v, want both tables", c)
	}
	b := v.table(1)
	if b == nil || b.Line != 2 || len(b.Rows) != 2 || b.Align[1] != markdown.AlignCenter {
		t.Fatalf("table under line 1 = %+v", b)
	}
	if v.table(7) == nil || v.table(2) != nil || v.table(5) != nil {
		t.Error("tables hang under the wrong lines")
	}
	if want := float64(markdown.TablePoints(*b, 16)) / 16; v.pictureRoom(1) != want || v.rowHeight(1) != 1+want || !v.hasBelow(1) || v.hasBelow(0) {
		t.Errorf("room under the table = %v lines, want %v", v.pictureRoom(1), want)
	}
	if sc, ok := tableScroll(v.pictures()[1]); !ok || !sc.ScrollX {
		t.Errorf("under line 1: %T, want the table, its sideways scroll when wide", v.pictures()[1])
	}
	if got := v.display(7).Text; got != "para" {
		t.Errorf("the paragraph a table hangs under shows %q", got)
	}
	doc.SetCursor(buffer.Pos{Line: 4, Col: 3}, false)
	s.syncCollapsed()
	if c := doc.Collapsed(); len(c) != 1 || c[0].Start != 8 || v.table(1) != nil || v.hasBelow(1) {
		t.Fatalf("with the caret in the table: collapsed %+v", c)
	}
	if got := v.display(2).Text; got != "| L | C | R |" {
		t.Errorf("the revealed header shows %q", got)
	}
}

// A press on a drawn table puts the caret on the source line of the row
// pressed, and the table shows its source.
func TestMarkdownTableClick(t *testing.T) {
	t.Parallel()
	s := tableWindow(t, tableDoc)
	v := s.paneView(s.pane)
	doc := s.currentFile().doc
	press := func(lines float64) flatte.MouseEvent {
		return flatte.MouseEvent{Target: idEditorBody, TargetRect: s.editorBody, Button: flatte.MouseLeft, Action: flatte.MousePress,
			X: s.editorBody.X + 10, Y: s.editorBody.Y + int(lines), PreciseX: float64(s.editorBody.X + 10), PreciseY: float64(s.editorBody.Y) + lines, HasPrecise: true}
	}
	top := v.rowHeight(0) + 1 // the table's top, under line 1
	b := v.table(1)
	// A row's middle, in lines: the margin and frame, then rows of the
	// padded line and a hairline.
	middle := func(row int) float64 {
		y := markdown.TablePoints(*b, 16) - (len(b.Rows)+1)*(16+10+1) - 6 // to the first row's top
		return (float64(y) + float64(row*(16+10+1)) + 13) / 16
	}
	for _, c := range []struct {
		into float64 // lines into the table
		line int
	}{{0.1, 2}, {middle(0), 2}, {middle(1), 4}, {middle(2), 5}, {float64(markdown.TablePoints(*b, 16))/16 - 0.05, 5}} {
		doc.SetCursor(buffer.Pos{Line: 0}, false)
		s.syncCollapsed()
		if !s.clickDiagram(press(top + c.into)) {
			t.Fatalf("a press %v lines into the table was not taken", c.into)
		}
		s.syncCollapsed()
		if got := doc.Cursor(); got.Line != c.line || len(doc.Collapsed()) != 1 {
			t.Errorf("%v lines in: caret %+v, collapsed %+v; want line %d, the source shown", c.into, got, doc.Collapsed(), c.line)
		}
	}
}

// A table at the file's start hangs under its own first line, which then
// shows nothing; a table wider than the view keeps its room and clips.
func TestMarkdownTableAtStartAndWide(t *testing.T) {
	t.Parallel()
	s := tableWindow(t, wideRow+"| "+strings.Repeat("x | ", 12)+"\n\nend\n")
	v := s.paneView(s.pane)
	doc := s.currentFile().doc
	doc.SetCursor(buffer.Pos{Line: 4}, false)
	s.syncCollapsed()
	if c := doc.Collapsed(); len(c) != 1 || c[0].Start != 1 || c[0].End != 2 {
		t.Fatalf("collapsed = %+v", c)
	}
	if !v.tableFirstLine(0) || v.display(0).Text != "" || v.lineText(0) != "" {
		t.Errorf("the anchor line shows %q", v.display(0).Text)
	}
	b := v.table(0)
	if b == nil || v.pictureRoom(0) != float64(markdown.TablePoints(*b, 16))/16 {
		t.Fatalf("wide table %+v, room %v", b, v.pictureRoom(0))
	}
	sc, ok := tableScroll(v.pictures()[0])
	if !ok || sc.W.Kind != layout.Grow(1).Kind || sc.OffsetX != 0 {
		t.Fatalf("the wide table is %T %+v, want a clipping scroll as wide as the view", v.pictures()[0], sc)
	}
	doc.SetCursor(buffer.Pos{Line: 0, Col: 2}, false)
	s.syncCollapsed()
	if len(doc.Collapsed()) != 0 || !strings.HasPrefix(v.display(0).Text, "| a long") {
		t.Error("the caret on the anchor line keeps the table drawn")
	}
}

// tableScroll is the sideways scroll a drawn table clips in when it is
// wider than the view (the Fit's fallback).
func tableScroll(n layout.Node) (layout.Scroll, bool) {
	var walk func(n layout.Node) (layout.Scroll, bool)
	walk = func(n layout.Node) (layout.Scroll, bool) {
		switch n := n.(type) {
		case layout.Scroll:
			return n, true
		case layout.Fit:
			return walk(n.Fallback)
		case layout.Col:
			for _, c := range n.Children {
				if sc, ok := walk(c); ok {
					return sc, true
				}
			}
		case layout.Row:
			for _, c := range n.Children {
				if sc, ok := walk(c); ok {
					return sc, true
				}
			}
		}
		return layout.Scroll{}, false
	}
	return walk(n)
}

// Turning live Markdown off and on, switching its font, soft wrap, and
// editing a table while it shows its source, with the caret off and in a
// table: every frame lays out in a window, no table stays collapsed with
// live off, and the tables come back drawn when it is on again.
func TestMarkdownTableSurvivesTogglingLiveFontAndWrap(t *testing.T) {
	t.Parallel()
	src := "| a | b |\n|---|---|\n| 1 | 2 |\n\n# T\n\ntext before\n| Command | Key |\n|:--|--:|\n| open `x` | **y** |\n| r | [l](u) |\n\nend\n"
	metrics := layout.Metrics{Column: 8, Line: 16, MeasureProse: fakeProse,
		MeasureText: func(text string, _ layout.TextStyle, _ float64) (float64, float64) { return float64(len(text)) * 7, 16 },
		MeasureRuns: func(runs []layout.Run, _ float64) (float64, float64) {
			n := 0
			for _, r := range runs {
				n += len(r.Text)
			}
			return float64(n) * 7, 16
		}}
	for _, caret := range []int{12, 0, 9} {
		s := proseWindow(t, map[string]string{"a.md": src}, "a.md")
		s.pointRects = map[string]layout.PointRect{idEditorBody: {W: 1000, H: 700}}
		doc := s.currentFile().doc
		doc.SetCursor(buffer.Pos{Line: caret}, false)
		font := func(f string) func() {
			return func() {
				c := s.settings.cfg
				c.Editor.MarkdownFont = f
				s.applySettings(c)
			}
		}
		wrap := func() { s.settings.cfg.Editor.SoftWrap = !s.settings.cfg.Editor.SoftWrap; s.wrapChanged() }
		for _, step := range []struct {
			name string
			do   func()
		}{
			{"off", s.toggleMarkdown},
			{"edit off", func() {
				doc.SetCursor(buffer.Pos{Line: 9, Col: 2}, false)
				s.afterEdit(doc.Insert("zz | "), flatte.Effects[State]{})
				doc.SetCursor(buffer.Pos{Line: caret}, false)
			}},
			{"on", s.toggleMarkdown},
			{"code font", font(config.MarkdownFontCode)},
			{"off in code font", s.toggleMarkdown},
			{"on in code font", s.toggleMarkdown},
			{"ui font", font("")},
			{"wrap", wrap},
			{"off wrapped", s.toggleMarkdown},
			{"unwrap", wrap},
			{"on", s.toggleMarkdown},
		} {
			step.do()
			s.syncMarkdown(flatte.Effects[State]{}, false)
			root := View(s, flatte.RenderContext{Width: 160, Height: 50, Graphical: true}).Root
			layout.LayoutScene(root, 1280, 800, metrics)
			v := s.paneView(s.pane)
			if !v.live() && len(doc.Collapsed()) != 0 {
				t.Errorf("caret %d, %s: collapsed %+v with live off", caret, step.name, doc.Collapsed())
			}
		}
		if caret != 0 && caret != 9 && len(doc.Collapsed()) != 2 {
			t.Errorf("caret %d: collapsed %+v after turning live on again, want both tables", caret, doc.Collapsed())
		}
	}
}
