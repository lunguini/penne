package markdown

import (
	"image"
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
	_, rects := layout.SolveAndCompose(layout.Scroll{Child: Render(d, Options{ID: "p:"})}, 40, 20)
	for _, id := range []string{"p:" + HeadingPrefix + "title", "p:" + LinkPrefix + "0"} {
		if r, ok := rects[id]; !ok || r.W == 0 {
			t.Errorf("%s not laid out: %v", id, rects)
		}
	}
	if _, ok := rects["p:"+LinkPrefix+"1"]; ok {
		t.Error("a text without links is not named")
	}
}

// find is the first node of type T in n's tree.
func find[T layout.Node](n layout.Node) (T, bool) {
	if t, ok := n.(T); ok {
		return t, true
	}
	var kids []layout.Node
	switch c := n.(type) {
	case layout.Col:
		kids = c.Children
	case layout.Row:
		kids = c.Children
	case layout.Fit:
		kids = []layout.Node{c.Preferred}
	}
	for _, k := range kids {
		if t, ok := find[T](k); ok {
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
	img, ok := find[layout.Image](Render(d, Options{Graphical: true, WidthPoints: 600, Image: func(src string) image.Image {
		if src == "logo.png" {
			return pic
		}
		return nil
	}}))
	if !ok || img.Source != pic || img.Text != "Logo" {
		t.Fatalf("a loaded picture should draw as an Image: %+v", img)
	}
	if w, h := img.W, img.H; w != layout.Points(536) || h != layout.Points(268) {
		t.Errorf("a wide picture narrows to the line, keeping its shape: %v × %v", w, h)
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

func collectScrolls(n layout.Node, out *[]layout.Scroll) {
	if s, ok := n.(layout.Scroll); ok {
		*out = append(*out, s)
	}
	if c, ok := n.(interface{ GetChildren() []layout.Node }); ok {
		for _, child := range c.GetChildren() {
			collectScrolls(child, out)
		}
	}
}

func collectLabels(n layout.Node, out *[]layout.Label) {
	if l, ok := n.(layout.Label); ok {
		*out = append(*out, l)
	}
	if c, ok := n.(interface{ GetChildren() []layout.Node }); ok {
		for _, child := range c.GetChildren() {
			collectLabels(child, out)
		}
	}
}
