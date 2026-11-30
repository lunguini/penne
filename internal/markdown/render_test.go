package markdown

import (
	"image"
	"os"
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
