package markdown

import (
	"fmt"
	"strings"
	"testing"
)

// sourceDoc is a document with every construct the source map describes:
// its lines are numbered in the tests below.
func sourceDoc(t *testing.T) (string, Doc, []string) {
	t.Helper()
	lines := []string{
		"# Title *em*", // 0
		"",
		"Para **bold** and *it* `code` ~~strike~~ [link](url \"t\") ![img](s.png) https://x.y <b>raw</b> a\\*b &amp;", // 2
		"soft **a",
		"b** break  ",
		"hard\\",
		"next ***a*** _u_ [**x**](y)", // 6
		"",
		"Setext heading", // 8
		"===",            // 9
		"",
		"- item **x**", // 11
		"- [ ] task *y*",
		"  - [x] done",
		"1. one",
		"2) two", // 15
		"",
		"> quote **q**", // 17
		"> lazy",
		"> ```go", // 19
		"> fmt.Println(1)",
		"> ```", // 21
		"after",
		"",
		"```go", // 24
		"x := 1 // c",
		"```", // 26
		"    indented code",
		"",
		"| a | b |", // 29
		"|---|:-:|",
		"| **x** | y |", // 31
		"",
		"<div>html</div>", // 33
		"",
		"---", // 35
		"",
		"term [^1]",
		"",
		"[^1]: note **n**",
	}
	src := strings.Join(lines, "\n")
	return src, Parse(src), lines
}

// The source map is what an editor that shows Markdown as it renders needs:
// where each styled run is in the text, and which bytes are markers it may
// hide (Doc.Runs, Doc.Marks, Block.End, Block.Offsets).
func TestSourceMarks(t *testing.T) {
	t.Parallel()
	src, d, lines := sourceDoc(t)
	if d.Lines != len(lines) {
		t.Fatalf("lines = %d, want %d", d.Lines, len(lines))
	}
	for _, m := range d.Marks {
		if m.Start < 0 || m.End > len(src) || m.Start >= m.End || m.Kind == 0 || m.Kind > MarkQuote {
			t.Fatalf("bad mark %+v", m)
		}
	}
	for i := 1; i < len(d.Marks); i++ {
		if d.Marks[i-1].End > d.Marks[i].Start {
			t.Fatalf("marks overlap or are unsorted: %+v %+v", d.Marks[i-1], d.Marks[i])
		}
	}
	// Inline markers come in groups: a pair of delimiters, a link's
	// brackets; block markers (headings, bullets, fences, quotes) share
	// no group.
	byGroup := map[int][]SrcMark{}
	for _, m := range d.Marks {
		byGroup[m.Group] = append(byGroup[m.Group], m)
	}
	for g, ms := range byGroup {
		if g == 0 {
			for _, m := range ms {
				if m.Kind <= MarkImage {
					t.Errorf("inline marker %+v without a group", m)
				}
			}
			continue
		}
		switch ms[0].Kind {
		case MarkEmphasis, MarkStrike, MarkCode:
			if len(ms) != 2 || src[ms[0].Start:ms[0].End] != src[ms[1].Start:ms[1].End] {
				t.Errorf("group %d: %d marks %v, want a pair of equal delimiters", g, len(ms), ms)
			}
		case MarkLink, MarkImage:
			if len(ms) != 2 || src[ms[1].Start] != ']' {
				t.Errorf("link group %d: %v", g, ms)
			}
		}
	}
	// marks on a line, as the text they cover and their kind.
	var show []string
	for _, m := range d.Marks {
		show = append(show, fmt.Sprintf("%d:%q:%d", strings.Count(src[:m.Start], "\n"), src[m.Start:m.End], m.Kind))
	}
	has := func(line int, text string, kind MarkKind) bool {
		for _, s := range show {
			if s == fmt.Sprintf("%d:%q:%d", line, text, kind) {
				return true
			}
		}
		return false
	}
	for _, tc := range []struct {
		line int
		text string
		kind MarkKind
	}{
		{0, "# ", MarkHeading}, {0, "*", MarkEmphasis},
		{2, "**", MarkEmphasis}, {2, "*", MarkEmphasis}, {2, "`", MarkCode}, {2, "~~", MarkStrike},
		{2, "[", MarkLink}, {2, `](url "t")`, MarkLink}, {2, "![", MarkImage}, {2, "](s.png)", MarkImage},
		{3, "**", MarkEmphasis}, {4, "**", MarkEmphasis}, // across a soft line break
		{6, "*", MarkEmphasis}, {6, "**", MarkEmphasis}, {6, "_", MarkEmphasis}, {6, "[", MarkLink}, {6, "](y)", MarkLink},
		{9, "===", MarkHeading},
		{11, "-", MarkBullet}, {12, "-", MarkBullet}, {12, "[ ]", MarkTask}, {13, "-", MarkBullet}, {13, "[x]", MarkTask},
		{14, "1.", MarkBullet}, {15, "2)", MarkBullet},
		{17, ">", MarkQuote}, {18, ">", MarkQuote}, {19, ">", MarkQuote}, {19, "```go", MarkFence}, {21, ">", MarkQuote}, {21, "```", MarkFence},
		{24, "```go", MarkFence}, {26, "```", MarkFence},
	} {
		if !has(tc.line, tc.text, tc.kind) {
			t.Errorf("no %s mark %q on line %d", markName(tc.kind), tc.text, tc.line)
		}
	}
	// ***a*** is two emphasis spans: four delimiters tiling the two runs.
	at := strings.Index(src, "***a***")
	var triple [][2]int
	for _, m := range d.Marks {
		if m.Kind == MarkEmphasis && m.Start >= at && m.End <= at+7 {
			triple = append(triple, [2]int{m.Start - at, m.End - at})
		}
	}
	if len(triple) != 4 || triple[0] != [2]int{0, 1} || triple[1] != [2]int{1, 3} || triple[2] != [2]int{4, 6} || triple[3] != [2]int{6, 7} {
		t.Errorf("***a*** delimiters: %v", triple)
	}
	// Nothing is hidden in a table, HTML, or an image's alt text; the
	// indented code block and the rule are plain lines; escapes stay.
	for _, l := range []int{27, 29, 30, 31, 33, 35, 37} {
		for _, s := range show {
			if strings.HasPrefix(s, fmt.Sprintf("%d:", l)) {
				t.Errorf("marks on line %d: %s", l, s)
			}
		}
	}
}

func markName(k MarkKind) string {
	switch k {
	case MarkEmphasis:
		return "emphasis"
	case MarkStrike:
		return "strike"
	case MarkCode:
		return "code"
	case MarkLink:
		return "link"
	case MarkImage:
		return "image"
	case MarkHeading:
		return "heading"
	case MarkBullet:
		return "bullet"
	case MarkTask:
		return "task"
	case MarkFence:
		return "fence"
	case MarkQuote:
		return "quote"
	}
	return "?"
}

func TestSourceRuns(t *testing.T) {
	t.Parallel()
	src, d, _ := sourceDoc(t)
	for i, r := range d.Runs {
		if r.Start < 0 || r.End > len(src) || r.Start >= r.End || i > 0 && d.Runs[i-1].End > r.Start {
			t.Fatalf("run %d = %+v", i, r)
		}
	}
	run := func(text string, style Style) SrcRun {
		for _, r := range d.Runs {
			if src[r.Start:r.End] == text && r.Style == style {
				return r
			}
		}
		return SrcRun{}
	}
	for _, tc := range []struct {
		text  string
		style Style
	}{{"bold", Bold}, {"it", Italic}, {"code", Mono}, {"strike", Strike}, {"link", 0}, {"em", Italic}, {"x", Bold}, {"raw", 0}, {" a\\*b", 0}, {"hard", 0}, {" break", 0}} {
		if run(tc.text, tc.style) == (SrcRun{}) {
			t.Errorf("no run %q in style %d", tc.text, tc.style)
		}
	}
	if r := run("link", 0); r.Link < 0 || d.Targets[r.Link] != "url" {
		t.Errorf("link run = %+v", r)
	}
	if r := run("https://x.y", 0); r.Link < 0 || d.Targets[r.Link] != "https://x.y" {
		t.Errorf("autolink run = %+v", r)
	}
	if r := run("Para ", 0); r.Link != -1 {
		t.Errorf("plain run in a link: %+v", r)
	}
	for _, r := range d.Runs {
		if l := strings.Count(src[:r.Start], "\n"); l >= 29 && l <= 31 || l == 33 {
			t.Errorf("run inside a table or HTML: %+v (%q)", r, src[r.Start:r.End])
		}
	}
}

func TestSourceBlocks(t *testing.T) {
	t.Parallel()
	src, d, _ := sourceDoc(t)
	if len(d.Blocks) != 14 {
		t.Fatalf("blocks = %d, want 14", len(d.Blocks))
	}
	b0, para, setext, quote := d.Blocks[0], d.Blocks[1], d.Blocks[2], d.Blocks[6]
	if b0.Kind != Heading || b0.Line != 0 || b0.End != 2 || para.Kind != Paragraph || para.End != 8 || setext.Kind != Heading || setext.Line != 8 || setext.End != 11 {
		t.Errorf("blocks: %+v %+v %+v", b0, para, setext)
	}
	if quote.Kind != Quote || quote.Line != 17 || quote.End != 22 {
		t.Errorf("quote = kind %d lines %d..%d, want 17..22", quote.Kind, quote.Line, quote.End)
	}
	var fenced, indented *Block
	for i := range d.Blocks {
		switch b := &d.Blocks[i]; {
		case b.Kind == Code && b.Fenced:
			fenced = b
		case b.Kind == Code:
			indented = b
		case b.Kind == Rule && b.Line != 35:
			t.Errorf("rule line = %d, want 35", b.Line)
		}
	}
	if fenced == nil || fenced.Line != 24 || fenced.End != 27 || len(fenced.Offsets) != 1 || src[fenced.Offsets[0]:fenced.Offsets[0]+len(fenced.Lines[0])] != fenced.Lines[0] {
		t.Errorf("fenced code: %+v", fenced)
	}
	if indented == nil || indented.Line != 27 || indented.End != 29 || len(indented.Offsets) != 1 || src[indented.Offsets[0]:indented.Offsets[0]+len(indented.Lines[0])] != indented.Lines[0] {
		t.Errorf("indented code: %+v", indented)
	}
	// The list's items: the first on its line, the task item on the next,
	// the nested one after.
	list := d.Blocks[3]
	if list.Kind != List || len(list.Items) != 2 || !list.Items[1].Task || list.Items[1].Done || list.Line != 11 || list.End != 14 {
		t.Errorf("list: %+v", list)
	}
	var nested *Block
	for i := range list.Items[1].Blocks {
		if list.Items[1].Blocks[i].Kind == List {
			nested = &list.Items[1].Blocks[i]
		}
	}
	if nested == nil || len(nested.Items) != 1 || !nested.Items[0].Task || !nested.Items[0].Done || nested.Line != 13 || nested.End != 14 {
		t.Errorf("nested list: %+v", nested)
	}
}

// A fenced block followed by a blank line still marks its closing fence:
// the block's lines run past it, through the blank.
func TestClosingFenceBeforeABlankLine(t *testing.T) {
	src := "a\n\n```go\nx\n```\n\nb\n"
	var fences []string
	for _, m := range Parse(src).Marks {
		if m.Kind == MarkFence {
			fences = append(fences, src[m.Start:m.End])
		}
	}
	if len(fences) != 2 || fences[0] != "```go" || fences[1] != "```" {
		t.Fatalf("fences %q, want the opening and the closing one", fences)
	}
}

// A span that starts its block has its opening delimiter marked too: no
// leaf comes before it, so no gap between leaves holds it.
func TestFencedCodeAt(t *testing.T) {
	t.Parallel()
	src := "outside\n```go\nbody\n```\n\n> ~~~go\n> body\n> ~~~\n    indented\n"
	for line, want := range map[int]bool{
		0: false, 1: false, 2: true, 3: true, 4: false,
		5: false, 6: true, 7: true, 8: false,
	} {
		if got := FencedCodeAt(src, line); got != want {
			t.Errorf("line %d is in fenced code: %v, want %v", line, got, want)
		}
	}
}

func TestSourceMarksASpanThatStartsTheBlock(t *testing.T) {
	t.Parallel()
	for _, src := range []string{"**text** after", "- **text**: after", "## *a* b", "> `c` d", "[l](u) e", "~~s~~ f", "***x*** y"} {
		d := Parse(src)
		var got []string
		for _, m := range d.Marks {
			if m.Group != 0 {
				got = append(got, src[m.Start:m.End])
			}
		}
		if len(got) < 2 || len(got)%2 != 0 {
			t.Errorf("%q: inline marks %q, want each span's two delimiters", src, got)
		}
	}
}
