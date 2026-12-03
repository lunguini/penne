package markdown

import (
	"image/color"
	"strings"
	"testing"

	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// tableMetrics sets text 7 points a letter, bold 9, code 8 (as
// tableMeasure measures it), lines 16 tall.
var tableMetrics = layout.Metrics{Column: 8, Line: 16, Step: 8,
	MeasureText: func(s string, st layout.TextStyle, _ float64) (float64, float64) {
		return float64(len(s)) * letter(st), 16
	},
	MeasureRuns: func(runs []layout.Run, _ float64) (float64, float64) {
		total := 0.0
		for _, r := range runs {
			total += float64(len(r.Text)) * letter(r.Style)
		}
		return total, 16
	},
}

func letter(st layout.TextStyle) float64 {
	switch {
	case st.Role == layout.TextCode || st.Font == "M":
		return 8
	case st.Bold:
		return 9
	}
	return 7
}

// tableMeasure is a window's prose measure in tableMetrics' letters.
func tableMeasure(runs []layout.Run, _ float64) []float64 {
	xs := []float64{0}
	for _, r := range runs {
		for range len(r.Text) {
			xs = append(xs, xs[len(xs)-1]+letter(r.Style))
		}
	}
	return xs
}

// laidTable lays n out width points wide: each text's rect by its text,
// and every box.
func laidTable(n layout.Node, width float64) (texts map[string]layout.PointRect, boxes []layout.BoxOp) {
	scene := layout.LayoutScene(layout.Col{Children: []layout.Node{n}}, width, 400, tableMetrics)
	texts = map[string]layout.PointRect{}
	for _, op := range scene.Ops {
		switch o := op.(type) {
		case layout.TextOp:
			text := o.Text
			if len(o.Runs) > 0 {
				text = ""
				for _, r := range o.Runs {
					text += r.Text
				}
			}
			texts[text] = o.Rect
		case layout.BoxOp:
			boxes = append(boxes, o)
		}
	}
	return texts, boxes
}

// A window's table is framed: a hairline border round a rounded box, the
// header on its tint, columns as wide as the measure sets their widest
// cells with the cell padding either side and a hairline between them,
// every row one line and the padding tall, aligned as the delimiter row
// says; as tall as TablePoints.
func TestDrawTableFramesMeasuredColumns(t *testing.T) {
	t.Parallel()
	b := Parse("| Name | Role |\n|---|:-:|\n| Ada | `go` |\n| Linus | M |\n").Blocks[0]
	p := theme.Default().Dark
	n := DrawTable(b, Options{Graphical: true, LinePoints: 16, ID: "t:", TextPoints: 15, Palette: &p, Measure: tableMeasure, MonoFont: "M"})
	at, boxes := laidTable(n, 600)
	left := float64(tableBorder + tablePadX)
	// Name: 4 bold letters, 36, wider than Linus (35): its column 36 and
	// the slack; Role's is 36 too.
	col := 36.0 + tableSlack
	second := left + col + tablePadX + tableBorder + tablePadX
	top := float64(tableMargin + tableBorder)
	row := float64(tableRowPoints(16) + tableBorder)
	if at["Name"].X != left || at["Linus"].X != left || at["Ada"].Y != top+row+tablePadY || at["Linus"].Y != top+2*row+tablePadY {
		t.Errorf("first column: Name %v, Ada %v, Linus %v", at["Name"], at["Ada"], at["Linus"])
	}
	if at["Role"].X != second+(col-36)/2 || at["M"].X != second+(col-7)/2 || at["go"].X != second+(col-16)/2 {
		t.Errorf("centred column: Role %v, go %v, M %v (from %v)", at["Role"], at["go"], at["M"], second)
	}
	width := 2*tableBorder + 4*tablePadX + tableBorder + 2*col
	var frame, head bool
	for _, bx := range boxes {
		switch {
		case bx.Box.Fill == layout.FillSeparator && bx.Box.Round && bx.Rect.W == width && bx.Rect.H == float64(TablePoints(b, 16)-2*tableMargin):
			frame = true
		case bx.Box.Flat == layout.SideBottom && bx.Box.Background == color.Color(tableHeadFill(&p)) && bx.Rect.H == float64(tableRowPoints(16)):
			head = true
		}
	}
	if !frame || !head {
		t.Errorf("frame %v, header tint %v in %+v", frame, head, boxes)
	}
	if got, want := TablePoints(b, 16), 2*tableMargin+2*tableBorder+3*tableRowPoints(16)+2*tableBorder; got != want {
		t.Errorf("TablePoints = %d, want %d", got, want)
	}
}

// In the code face a table's columns are its widest cells' columns, the
// header bold; inline code keeps the code fill, a link its underline.
func TestDrawTableInTheCodeFace(t *testing.T) {
	t.Parallel()
	b := Parse("| L | C | R |\n|:--|:-:|--:|\n| a | `b` | [c](x) |\n").Blocks[0]
	p := theme.Default().Light
	n := DrawTable(b, Options{Graphical: true, LinePoints: 16, ID: "t:", CodeFace: true, MonoFont: "M", Palette: &p})
	var labels []layout.Label
	collectLabels(n, &labels)
	if len(labels) < 6 {
		t.Fatalf("labels = %d", len(labels))
	}
	for i, l := range labels[:6] {
		if l.Style.Role != layout.TextCode || l.Style.Bold != (i < 3) || l.Wrap {
			t.Errorf("cell %d style %+v wrap %v: want the code face on one line, bold in the header", i, l.Style, l.Wrap)
		}
	}
	if r := labels[4].Runs; len(r) != 1 || r[0].Style.Bg != color.Color(CodeFill(&p)) {
		t.Errorf("code cell runs = %+v", r)
	}
	if r := labels[5].Runs; len(r) != 1 || !r[0].Style.Underline {
		t.Errorf("link cell runs = %+v, want underlined", r)
	}
	at, _ := laidTable(n, 600)
	if want := float64(tableBorder + tablePadX + 3*8 + 2*tablePadX + tableBorder); at["C"].X != want+8 { // C centred in 3 columns
		t.Errorf("C at %v, want %v", at["C"].X, want+8)
	}
}

// A table wider than its room keeps its frame at the room's width and
// clips inside it, in the block's sideways scroll.
func TestDrawTableWideClipsInItsFrame(t *testing.T) {
	t.Parallel()
	b := Parse("| " + strings.Repeat("a long cell | ", 10) + "\n|" + strings.Repeat("---|", 10) + "\n").Blocks[0]
	n := DrawTable(b, Options{Graphical: true, LinePoints: 16, ID: "t:", Measure: tableMeasure, OffsetX: func(int) int { return 3 }})
	fit, ok := find[layout.Fit](n)
	if !ok {
		t.Fatal("no Fit")
	}
	sc, ok := find[layout.Scroll](fit.Fallback)
	if !ok || !sc.ScrollX || sc.OffsetX != 3 || sc.ID != "t:"+BlockPrefix+"0" || sc.H.Value != tableRowPoints(16) {
		t.Fatalf("wide table's scroll %+v", sc)
	}
	_, boxes := laidTable(n, 300)
	for _, bx := range boxes {
		if bx.Box.Fill == layout.FillSeparator && bx.Box.Round && bx.Rect.W != 300 {
			t.Errorf("frame %v wide in 300", bx.Rect.W)
		}
	}
}

// TableRow is the row under a point: the header above its rule (the
// margin and frame too), each body row down to the next rule, the last
// row below the frame.
func TestTableRow(t *testing.T) {
	t.Parallel()
	b := Parse("| h |\n|---|\n| 1 |\n| 2 |\n").Blocks[0]
	row := float64(tableRowPoints(16) + tableBorder)
	top := float64(tableMargin + tableBorder)
	for _, c := range []struct {
		y    float64
		want int
	}{{0, 0}, {top + 1, 0}, {top + row - 1, 0}, {top + row + 1, 1}, {top + 2*row + 1, 2}, {float64(TablePoints(b, 16)) + 20, 2}} {
		if got := TableRow(b, 16, c.y); got != c.want {
			t.Errorf("TableRow at %v = %d, want %d", c.y, got, c.want)
		}
	}
}
