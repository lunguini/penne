package markdown

import (
	"image"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// terminal draws src as a terminal shows it, without colors, lines'
// trailing spaces trimmed.
func terminal(t *testing.T, src string, width int) string {
	t.Helper()
	p := theme.Default().Dark
	node := Render(Parse(src), Options{Palette: &p, ID: "md:"})
	content, _ := layout.SolveAndCompose(layout.Scroll{Child: node}, width, 200)
	lines := strings.Split(ansi.Strip(content), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}

func TestTerminalGolden(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("testdata/sample.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		width  int
		golden string
	}{{60, "testdata/sample.golden"}, {28, "testdata/narrow.golden"}} {
		got := terminal(t, string(src), c.width)
		want, err := os.ReadFile(c.golden)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("at %d columns the render differs from %s:\n%s", c.width, c.golden, got)
		}
	}
}

func TestRenderNamesLinksAndHeadings(t *testing.T) {
	t.Parallel()
	d := Parse("# Title\n\nSee [a](https://a.example).\n\nNo links.\n")
	n := Render(d, Options{ID: "p:"})
	comp := layout.Compose(layout.Scroll{Child: n}, 40, 80)
	for _, id := range []string{"p:" + HeadingPrefix + "title", "p:" + LinkPrefix + "0:0"} {
		if id == "p:"+HeadingPrefix+"title" {
			if r, ok := comp.Rects[id]; !ok || r.W == 0 {
				t.Errorf("%s not laid out: %v", id, comp.Rects)
			}
		} else if !hasHit(comp, id, 40, 80) {
			t.Errorf("%s has no run hit target", id)
		}
	}
	if hasHit(comp, "p:"+LinkPrefix+"1:0", 40, 80) {
		t.Error("a text without links has no run target")
	}
}

func TestRenderGivesEachLinkRunItsOwnTarget(t *testing.T) {
	t.Parallel()
	d := Parse("[one](https://one.example) and [two](https://two.example)\n")
	label, ok := find[layout.Label](Render(d, Options{ID: "p:"}))
	if !ok {
		t.Fatal("paragraph label missing")
	}
	var got []string
	for _, run := range label.Runs {
		if run.ID != "" {
			got = append(got, run.Text+"="+run.ID)
		}
	}
	want := []string{"one=p:" + LinkPrefix + "0:0", "two=p:" + LinkPrefix + "0:1"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("link run targets: %v, want %v", got, want)
	}
}

func TestRenderRepeatedLinkDestinationsHaveDistinctTargets(t *testing.T) {
	t.Parallel()
	d := Parse("[one](https://same.example) and [two](https://same.example)\n")
	label, ok := find[layout.Label](Render(d, Options{ID: "p:"}))
	if !ok {
		t.Fatal("paragraph label missing")
	}
	var got []string
	for _, run := range label.Runs {
		if run.ID != "" {
			got = append(got, run.ID)
		}
	}
	want := []string{"p:" + LinkPrefix + "0:0", "p:" + LinkPrefix + "0:1"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("repeated destination targets: %v, want %v", got, want)
	}
}

func TestRenderAlignedTableCellsWrap(t *testing.T) {
	t.Parallel()
	d := Parse("| Left | Center | Right |\n|:---|:---:|---:|\n| left content | center content | right content |\n")
	var labels []layout.Label
	collectLabels(Render(d, Options{Graphical: true}), &labels)
	found := map[string]bool{}
	for _, label := range labels {
		var text string
		for _, run := range label.Runs {
			text += run.Text
		}
		if strings.Contains(text, "center content") {
			found["center"] = label.Align == layout.AlignCenter && label.Wrap
		}
		if strings.Contains(text, "right content") {
			found["right"] = label.Align == layout.AlignEnd && label.Wrap
		}
	}
	if !found["center"] || !found["right"] {
		t.Fatalf("aligned cells should keep wrapping and use Label.Align: %v", found)
	}
}

func TestAlignedCellWrapsEachLine(t *testing.T) {
	t.Parallel()
	in := Inline{Spans: []Span{{Text: "one two three"}}, Links: -1}
	for _, c := range []struct {
		name  string
		align Align
		want  string
	}{{"center", AlignCenter, " one\n two\nthree"}, {"right", AlignRight, "  one\n  two\nthree"}} {
		t.Run(c.name, func(t *testing.T) {
			n := (renderer{}).cell(in, layout.TextStyle{}, c.align, layout.Fixed(5))
			got, _ := layout.SolveAndCompose(n, 5, 3)
			if got != c.want {
				t.Fatalf("wrapped alignment:\n%q\nwant:\n%q", got, c.want)
			}
		})
	}
}

func TestRenderTableWindowHeightIncludesOnlyHairlineRules(t *testing.T) {
	t.Parallel()
	n := Render(Parse("| A | B |\n|---|---|\n| one | two |\n| three | four |\n"), Options{Graphical: true, LinePoints: 16})
	scroll, ok := find[layout.Scroll](n)
	if !ok {
		t.Fatal("table scroll missing")
	}
	if got, want := scroll.H, layout.Points(50).Cells(4); got.Kind != want.Kind || got.Value != want.Value {
		t.Fatalf("table viewport height %+v, want %+v", got, want)
	}
}

func TestRenderMarkdownRulesUseHairlines(t *testing.T) {
	t.Parallel()
	n := Render(Parse("# Heading\n\n## Subheading\n\n---\n\n| A | B |\n|---|---|\n| one | two |\n| three | four |\n"), Options{Graphical: true})
	var rules []layout.Rule
	collectRules(n, &rules)
	if len(rules) < 5 {
		t.Fatalf("expected heading, horizontal, and table rules; got %d", len(rules))
	}
	for _, rule := range rules {
		if !rule.Hairline {
			t.Errorf("Markdown rule has line height: %+v", rule)
		}
	}
}

// children lists n's layout children, a Fit's both branches included.
func children(n layout.Node) []layout.Node {
	var kids []layout.Node
	switch c := n.(type) {
	case layout.Col:
		kids = c.Children
	case layout.Row:
		kids = c.Children
	case layout.Fit:
		kids = []layout.Node{c.Preferred, c.Fallback}
	}
	return kids
}

// find is the first node of type T in n's tree.
func find[T layout.Node](n layout.Node) (T, bool) {
	return findWhere(n, func(T) bool { return true })
}

// findWhere is the first node of type T in n's tree that keep accepts.
func findWhere[T layout.Node](n layout.Node, keep func(T) bool) (T, bool) {
	if t, ok := n.(T); ok && keep(t) {
		return t, true
	}
	for _, k := range children(n) {
		if t, ok := findWhere(k, keep); ok {
			return t, true
		}
	}
	var zero T
	return zero, false
}

func TestRenderWindowSizesHeadingsAndImages(t *testing.T) {
	t.Parallel()
	pic := image.NewRGBA(image.Rect(0, 0, 2000, 1000))
	d := Parse("![Logo](logo.png)\n")
	node := Render(d, Options{Graphical: true, Image: func(src string) image.Image {
		if src == "logo.png" {
			return pic
		}
		return nil
	}})
	img, ok := find[layout.Image](node)
	if !ok || img.Source != pic || img.Text != "Logo" {
		t.Fatalf("a loaded picture should draw as an Image: %+v", img)
	}
	if w, h := img.W, img.H; w != layout.Points(720) || h != layout.Points(360) {
		t.Errorf("a wide picture is capped by the column and height: %v × %v", w, h)
	}
	fitted, ok := findWhere(node, func(img layout.Image) bool { return img.Aspect })
	if !ok {
		t.Fatal("an image should have an aspect-sized fitted layout")
	}
	if fitted.H.Kind != layout.SizeAuto || fitted.H.Max != int(maxImagePoints) {
		t.Errorf("fitted image = %+v, want aspect sizing capped at %vpt", fitted, maxImagePoints)
	}
	// A terminal, or a picture not loaded, shows its description.
	if _, ok := find[layout.Image](Render(d, Options{Image: func(string) image.Image { return pic }})); ok {
		t.Error("a terminal draws no picture")
	}
	h, _ := find[layout.Label](Render(Parse("## Sub\n"), Options{Graphical: true}))
	if h.Runs[0].Style.Size != headingPoints[1] || !h.Runs[0].Style.Bold {
		t.Errorf("h2 in a window: %+v", h.Runs[0].Style)
	}
}

func TestRenderImageFillsANarrowerColumnAtItsRatio(t *testing.T) {
	t.Parallel()
	doc := Parse("![Logo](logo.png)\n")
	box := func(pic image.Image, width float64) layout.PointRect {
		scene := layout.LayoutScene(Render(doc, Options{
			Graphical: true,
			Image:     func(string) image.Image { return pic },
		}), width, 1000, layout.Metrics{Column: 8, Line: 16, Step: 8})
		for _, op := range scene.Ops {
			if img, ok := op.(layout.ImageOp); ok {
				return img.Rect
			}
		}
		t.Fatalf("rendered scene has no image operation at width %v", width)
		return layout.PointRect{}
	}
	// A 600×300 picture wider than the 536pt column fills it at its ratio,
	// instead of reserving its natural height; once the column (760pt at
	// most, less its margins) holds it, it keeps its natural size.
	pic := image.NewRGBA(image.Rect(0, 0, 600, 300))
	if got := box(pic, 600); got.W != 536 || got.H != 268 {
		t.Errorf("narrow column: image box = %+v, want 536×268 from the column width and the ratio", got)
	}
	if got := box(pic, 800); got.X != 32 || got.W != 600 || got.H != 300 {
		t.Errorf("wide column: image box = %+v, want the natural 600×300 at the column's left edge", got)
	}
}

func TestRenderCentersAtTheAssignedWidth(t *testing.T) {
	t.Parallel()
	doc := Parse("# Current width\n")
	metrics := layout.Metrics{Column: 8, Line: 16, Step: 8}
	column := func(width float64) layout.PointRect {
		scene := layout.LayoutScene(Render(doc, Options{Graphical: true, ID: "md:"}), width, 1000, metrics)
		r, ok := scene.Rects["md:column"]
		if !ok {
			t.Fatalf("render has no measured Markdown column at width %.0f: %+v", width, scene.Rects)
		}
		return r
	}

	wide := column(1400)
	if wide.X != 320 || wide.W != 760 {
		t.Errorf("wide column = %+v, want x=320 w=760", wide)
	}
	narrow := column(800)
	if narrow.X != 32 || narrow.W != 736 {
		t.Errorf("narrow column = %+v, want x=32 w=736", narrow)
	}
}

func TestRenderEmptyDocument(t *testing.T) {
	t.Parallel()
	if got := terminal(t, "", 40); !strings.Contains(got, "This document is empty.") {
		t.Errorf("empty: %q", got)
	}
}

func TestRenderWideBlocksHaveIndependentHorizontalScroll(t *testing.T) {
	t.Parallel()
	d := Parse("```text\n" + strings.Repeat("x", 60) + "\n```\n\n| Left | Right |\n|---|---|\n| a | b |\n")
	n := Render(d, Options{ID: "p:", OffsetX: func(line int) int {
		if line == d.Blocks[0].Line {
			return 7
		}
		return 3
	}})
	var scrolls []layout.Scroll
	collectScrolls(n, &scrolls)
	if len(scrolls) != 2 {
		t.Fatalf("horizontal scroll blocks: %+v", scrolls)
	}
	if !scrolls[0].ScrollX || scrolls[0].OffsetX != 7 || scrolls[0].ID != "p:"+BlockPrefix+strconv.Itoa(d.Blocks[0].Line) {
		t.Errorf("code scroll: %+v", scrolls[0])
	}
	if !scrolls[1].ScrollX || scrolls[1].OffsetX != 3 || scrolls[1].ID != "p:"+BlockPrefix+strconv.Itoa(d.Blocks[1].Line) {
		t.Errorf("table scroll: %+v", scrolls[1])
	}
}

func TestRenderFootnoteAnchorsAndBacklink(t *testing.T) {
	t.Parallel()
	d := Parse("Note[^a].\n\n[^a]: Details.\n")
	n := Render(d, Options{Graphical: true, ID: "p:"})
	_, rects := layout.SolveAndCompose(n, 40, 20)
	for _, id := range []string{"p:" + HeadingPrefix + "fn-1", "p:" + HeadingPrefix + "fnref-1-0"} {
		if r, ok := rects[id]; !ok || r.W == 0 {
			t.Errorf("%s not laid out: %v", id, rects)
		}
	}
	if got := terminal(t, "Note[^a].\n\n[^a]: Details.\n", 40); !strings.Contains(got, "1") || !strings.Contains(got, "Details.") || !strings.Contains(got, "↩") {
		t.Errorf("footnote view: %s", got)
	}
	var labels []layout.Label
	collectLabels(n, &labels)
	smallLink := false
	for _, label := range labels {
		for _, run := range label.Runs {
			if run.Text == "1" && run.Style.Size == 10 && run.Style.Color == layout.ColorAccent && run.Style.Underline {
				smallLink = true
			}
		}
	}
	if !smallLink {
		t.Error("footnote reference is not a small accent link")
	}
}

func TestRenderAlertUsesSemanticThemeRoles(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		kind  string
		title string
		role  layout.TextColor
	}{{"NOTE", "Note", layout.ColorInfo}, {"TIP", "Tip", layout.ColorSuccess}, {"IMPORTANT", "Important", layout.ColorAccent}, {"WARNING", "Warning", layout.ColorWarning}, {"CAUTION", "Caution", layout.ColorDanger}} {
		t.Run(c.kind, func(t *testing.T) {
			n := Render(Parse("> [!"+c.kind+"]\n> Careful.\n"), Options{Graphical: true})
			var labels []layout.Label
			collectLabels(n, &labels)
			for _, l := range labels {
				if l.Text == c.title && l.Style.Color == c.role && l.Style.Bold {
					return
				}
			}
			t.Fatalf("%s title has no semantic color role: %+v", c.title, labels)
		})
	}
}

// walk visits n and every node under it, both branches of a Fit included.
func walk(n layout.Node, visit func(layout.Node)) {
	if n == nil {
		return
	}
	visit(n)
	if f, ok := n.(layout.Fit); ok {
		walk(f.Preferred, visit)
		walk(f.Fallback, visit)
		return
	}
	if c, ok := n.(interface{ GetChildren() []layout.Node }); ok {
		for _, child := range c.GetChildren() {
			walk(child, visit)
		}
	}
}

// collect appends every node of type T under n.
func collect[T layout.Node](n layout.Node, out *[]T) {
	walk(n, func(n layout.Node) {
		if v, ok := n.(T); ok {
			*out = append(*out, v)
		}
	})
}

func collectScrolls(n layout.Node, out *[]layout.Scroll) { collect(n, out) }
func collectLabels(n layout.Node, out *[]layout.Label)   { collect(n, out) }
func collectRules(n layout.Node, out *[]layout.Rule)     { collect(n, out) }

func hasHit(comp layout.Composition, id string, width, height int) bool {
	for y := range height {
		for x := range width {
			if target, _ := comp.HitTest(x, y); target == id {
				return true
			}
		}
	}
	return false
}

// PictureHeight is the height Picture lays out at a width: the natural
// size where it fits, else the picture at its ratio, 360pt at most.
func TestPictureHeightMatchesItsLayout(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{200, 100}, {800, 400}, {300, 1200}, {1600, 200}} {
		img := image.NewRGBA(image.Rect(0, 0, size[0], size[1]))
		for _, c := range [][2]float64{{120, 1}, {300, 1}, {500, 1}, {900, 1}, {120, 2}, {300, 2}, {500, 2}} {
			width, density := c[0], c[1]
			scene := layout.LayoutScene(layout.Col{Children: []layout.Node{Picture(img, "alt", density)}}, width, 2000, layout.Metrics{Column: 8, Line: 16})
			var got float64
			for _, op := range scene.Ops {
				if im, ok := op.(layout.ImageOp); ok {
					got = im.Rect.H
				}
			}
			if want := PictureHeight(img, width, density); math.Abs(got-want) > 0.5 {
				t.Errorf("%v at %v wide, density %v: laid out %v tall, PictureHeight %v", size, width, density, got, want)
			}
		}
	}
}

// DrawTable draws a table block alone as Render does, TablePoints tall;
// CodeFace sets its text in the code face, the header bold, each column
// aligned by its delimiter row.
func TestDrawTableAlone(t *testing.T) {
	t.Parallel()
	d := Parse("| L | C | R |\n|:--|:-:|--:|\n| a | `b` | [c](x) |\n")
	b := d.Blocks[0]
	n := DrawTable(b, Options{Graphical: true, LinePoints: 16, ID: "t:", CodeFace: true, MonoFont: "M"})
	scroll, ok := find[layout.Scroll](n)
	if !ok || !scroll.ScrollX || scroll.ID != "t:"+BlockPrefix+"0" {
		t.Fatalf("table scroll = %+v, %v", scroll, ok)
	}
	if got := TablePoints(b, 16); got != 33 || scroll.H.Value != got {
		t.Fatalf("TablePoints = %d, viewport %+v; want 33 (two lines and a hairline)", got, scroll.H)
	}
	var labels []layout.Label
	collectLabels(n, &labels)
	if len(labels) != 6 {
		t.Fatalf("labels = %d, want 6", len(labels))
	}
	for i, l := range labels {
		if l.Style.Role != layout.TextCode || l.Style.Bold != (i < 3) {
			t.Errorf("cell %d style %+v: want the code face, bold in the header", i, l.Style)
		}
	}
	if labels[1].Align != layout.AlignCenter || labels[2].Align != layout.AlignEnd || labels[0].Align != labels[3].Align {
		t.Errorf("aligns = %v %v %v", labels[0].Align, labels[1].Align, labels[2].Align)
	}
	if r := labels[4].Runs; len(r) != 1 || r[0].Style.Font != "M" {
		t.Errorf("code cell runs = %+v", r)
	}
	if r := labels[5].Runs; len(r) != 1 || !r[0].Style.Underline {
		t.Errorf("link cell runs = %+v, want underlined", r)
	}
}

// Without CodeFace a window's drawn table measures its columns: each is as
// wide as its widest cell as the window sets it (the bold header too, on
// one line), the next starting past it and the gap, aligned as its
// delimiter row says, the rows TablePoints tall at TextPoints.
func TestDrawTableMeasuresItsColumns(t *testing.T) {
	t.Parallel()
	b := Parse("| Name | Role |\n|---|:-:|\n| Ada | Engineer |\n| Linus | M |\n").Blocks[0]
	n := DrawTable(b, Options{Graphical: true, LinePoints: 16, ID: "t:", TextPoints: 15})
	m := layout.Metrics{Column: 8, Line: 16, Step: 8,
		MeasureText: func(s string, st layout.TextStyle, _ float64) (float64, float64) {
			w := 7.0
			if st.Bold {
				w = 9
			}
			return float64(len(s)) * w, 16
		},
		MeasureRuns: func(runs []layout.Run, _ float64) (float64, float64) {
			total := 0.0
			for _, r := range runs {
				w := 7.0
				if r.Style.Bold {
					w = 9
				}
				total += float64(len(r.Text)) * w
			}
			return total, 16
		}}
	scene := layout.LayoutScene(layout.Col{Children: []layout.Node{n}}, 600, 200, m)
	at := map[string]layout.PointRect{}
	for _, op := range scene.Ops {
		if o, ok := op.(layout.TextOp); ok {
			text := o.Text
			for _, r := range o.Runs {
				text = r.Text
				if r.Style.Size != 15 {
					t.Errorf("%q at %v points, want TextPoints", r.Text, r.Style.Size)
				}
			}
			at[text] = o.Rect
			if o.Wrap {
				t.Errorf("%q wraps", text)
			}
		}
	}
	// Name: 4 bold letters (36) and Linus (35): the column is 36 and the gap (16).
	if at["Name"].W != 36 || at["Linus"].X != 0 || at["Engineer"].X != 52 {
		t.Fatalf("columns: %v", at)
	}
	// Role is centred over Engineer (56 wide): bold Role is 36.
	if at["Role"].X != 52+10 || at["M"].X != 52+(56-7)/2.0 {
		t.Fatalf("centred column: Role %v, M %v", at["Role"], at["M"])
	}
	if scroll, ok := find[layout.Scroll](n); !ok || scroll.H.Value != TablePoints(b, 16) {
		t.Fatalf("viewport %+v", scroll.H)
	}
}
