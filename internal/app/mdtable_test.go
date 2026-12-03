package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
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
	if sc, ok := v.pictures()[1].(layout.Scroll); !ok || !sc.ScrollX {
		t.Errorf("under line 1: %T, want the table's sideways scroll", v.pictures()[1])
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
	for _, c := range []struct {
		into float64 // lines into the table
		line int
	}{{0.5, 2}, {1.5, 4}, {2.5, 5}} {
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
	sc, ok := v.pictures()[0].(layout.Scroll)
	if !ok || sc.W.Kind != layout.Grow(1).Kind || sc.OffsetX != 0 {
		t.Fatalf("the wide table is %T %+v, want a clipping scroll as wide as the view", v.pictures()[0], sc)
	}
	doc.SetCursor(buffer.Pos{Line: 0, Col: 2}, false)
	s.syncCollapsed()
	if len(doc.Collapsed()) != 0 || !strings.HasPrefix(v.display(0).Text, "| a long") {
		t.Error("the caret on the anchor line keeps the table drawn")
	}
}
