package livemd

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/markdown"
)

const sample = "# Title *em*\n" +
	"\n" +
	"Para **bold** and [link](url \"t\") `code`.\n" +
	"- item\n" +
	"- [ ] task *y*\n" +
	"  - [x] done\n" +
	"1. one\n" +
	"> quote **q**\n" +
	"> lazy\n" +
	"> ```go\n" +
	"> fmt.Println(1)\n" +
	"> ```\n" +
	"```go\n" +
	"x := 1\n" +
	"```\n" +
	"    indented\n" +
	"| a | b |\n" +
	"|---|:-:|\n" +
	"| **x** | y |\n" +
	"\n" +
	"Setext\n" +
	"===\n" +
	"<div>html</div>\n" +
	"\n" +
	"---\n"

func sampleDoc(t *testing.T) *Doc {
	t.Helper()
	d := New(sample, markdown.Parse(sample))
	if len(d.Lines) != strings.Count(sample, "\n")+1 {
		t.Fatalf("lines = %d, want %d", len(d.Lines), strings.Count(sample, "\n")+1)
	}
	return d
}

func TestNewSplitsLines(t *testing.T) {
	t.Parallel()
	d := sampleDoc(t)
	heading, para, bullet, task, done, quote, fence, code, table, html, rule := d.Lines[0], d.Lines[2], d.Lines[3], d.Lines[4], d.Lines[5], d.Lines[7], d.Lines[9], d.Lines[13], d.Lines[16], d.Lines[22], d.Lines[24]
	if heading.Level != 1 || len(heading.Marks) != 3 || heading.Marks[0].Kind != markdown.MarkHeading || heading.Marks[0] != (Mark{Start: 0, End: 2, Kind: markdown.MarkHeading}) {
		t.Errorf("heading line: %+v", heading)
	}
	if para.Marks[0] != (Mark{Start: 5, End: 7, Kind: markdown.MarkEmphasis, Group: para.Marks[1].Group}) || para.Marks[2].Kind != markdown.MarkLink || len(para.Runs) < 4 || para.Runs[1] != (Run{Start: 7, End: 11, Style: markdown.Bold, Link: -1}) {
		t.Errorf("paragraph line: %+v marks %+v runs %+v", para, para.Marks, para.Runs)
	}
	if !bullet.Bullet || bullet.Marks[0].Kind != markdown.MarkBullet || bullet.Marks[0].Start != 0 {
		t.Errorf("bullet line: %+v", bullet)
	}
	if !task.Task || task.Done || task.Box != [2]int{2, 5} || task.Marks[0].Kind != markdown.MarkBullet || task.Marks[1].Kind != markdown.MarkTask {
		t.Errorf("task line: %+v", task)
	}
	if !done.Task || !done.Done || !done.Bullet || done.Box != [2]int{4, 7} {
		t.Errorf("done line: %+v", done)
	}
	if !d.Lines[6].Bullet || d.Lines[6].Marks[0].End != 2 { // "1."
		t.Errorf("numbered line: %+v", d.Lines[6])
	}
	if quote.Quote != 1 || quote.Marks[0].Kind != markdown.MarkQuote || quote.Marks[1].Kind != markdown.MarkEmphasis {
		t.Errorf("quote line: %+v", quote)
	}
	if d.Lines[8].Quote != 1 || len(d.Lines[8].Marks) != 1 {
		t.Errorf("lazy quote line: %+v", d.Lines[8])
	}
	if fence.Quote != 1 || len(fence.Marks) != 2 || fence.Marks[1].Kind != markdown.MarkFence || !fence.Code {
		t.Errorf("fence in a quote: %+v", fence)
	}
	if !code.Code || len(code.Spans) == 0 || code.Spans[0].End > len("x := 1") {
		t.Errorf("code line: %+v", code)
	}
	if !table.Plain || len(table.Marks) != 0 || len(table.Runs) != 0 {
		t.Errorf("table line: %+v", table)
	}
	if !html.Plain || html.Marks != nil || html.Runs != nil {
		t.Errorf("html line: %+v", html)
	}
	if rule.Plain || rule.Marks != nil || rule.Runs != nil {
		t.Errorf("rule line: %+v", rule)
	}
	if d.Lines[20].Level != 1 || len(d.Lines[20].Marks) != 0 || d.Lines[21].Level != 1 || len(d.Lines[21].Marks) != 1 || d.Lines[21].Marks[0].Kind != markdown.MarkHeading {
		t.Errorf("setext lines: %+v %+v", d.Lines[20], d.Lines[21])
	}
	if len(d.Targets) != 1 || d.Targets[0] != "url" || para.Runs[3].Link != 0 {
		t.Errorf("targets: %v", d.Targets)
	}
}

// The display of a line: the primary caret's line shows every marker as
// written; elsewhere a marker is replaced by a glyph or hidden, and the
// display's bytes map back to the source exactly.
func TestDisplay(t *testing.T) {
	t.Parallel()
	d := sampleDoc(t)
	all := func(Mark) bool { return true }
	none := func(Mark) bool { return false }
	glyph := func(m Mark) string {
		switch m.Kind {
		case markdown.MarkBullet:
			return "•"
		case markdown.MarkTask:
			return "☐"
		case markdown.MarkQuote:
			return "│"
		}
		return ""
	}
	para := d.Display(2, sampleLines(2), all, glyph)
	if para.Text != sampleLines(2) || len(para.Marks) != 0 || para.ToSrc[len(para.Text)] != len(sampleLines(2)) {
		t.Errorf("revealed line: %q", para.Text)
	}
	shown := d.Display(2, sampleLines(2), none, glyph)
	if shown.Text != "Para bold and link code." {
		t.Errorf("hidden line: %q", shown.Text)
	}
	// Source → display: bytes before a marker map straight; inside one, to
	// its start; its end, to after the glyph.
	for src, want := range map[int]int{0: 0, 5: 5, 6: 5, 7: 5, 8: 6, 11: 9, 13: 9, 17: 13, 18: 14, 23: 18, 33: 18, 34: 19, 40: 23, 41: 24} {
		if got := shown.Disp(src); got != want {
			t.Errorf("Disp(%d) = %d, want %d", src, got, want)
		}
	}
	// Display → source: exact for visible bytes; a glyph's bytes are its
	// marker's end, so a click on a hidden marker lands after it.
	for disp, want := range map[int]int{0: 0, 5: 7, 9: 13, 13: 17, 14: 19, 17: 22, 18: 33, 19: 35, 23: 40, 24: 41} {
		if got := shown.Src(disp); got != want {
			t.Errorf("Src(%d) = %d, want %d", disp, got, want)
		}
	}
	for i := 0; i <= len(shown.Text); i++ {
		if src := shown.Src(i); shown.Disp(src) != i {
			t.Errorf("byte %d: Src %d Disp %d", i, src, shown.Disp(src))
		}
	}
	// Replacements: a bullet, a task box, a quote bar.
	task := d.Display(4, sampleLines(4), none, glyph)
	if task.Text != "• ☐ task y" || task.Marks[0].From != 0 || task.Marks[0].To != 3 || task.Marks[1].From != 4 || task.Marks[1].To != 7 {
		t.Errorf("task line: %q marks %+v", task.Text, task.Marks)
	}
	if q := d.Display(7, sampleLines(7), none, glyph); q.Text != "│ quote q" {
		t.Errorf("quote line: %q", q.Text)
	}
	if f := d.Display(9, sampleLines(9), none, glyph); f.Text != "│ " {
		t.Errorf("fence line: %q", f.Text)
	}
	if h := d.Display(0, sampleLines(0), none, glyph); h.Text != "Title em" {
		t.Errorf("heading line: %q", h.Text)
	}
	// A line shown as written is its source.
	if p := d.Display(16, sampleLines(16), none, glyph); p.Text != sampleLines(16) || len(p.Marks) != 0 {
		t.Errorf("plain line: %q", p.Text)
	}
	// Reveal by group: the link's brackets together, the emphasis apart.
	group := func(m Mark) bool { return m.Kind == markdown.MarkLink }
	if l := d.Display(2, sampleLines(2), group, glyph); l.Text != "Para bold and [link](url \"t\") code." {
		t.Errorf("link revealed: %q", l.Text)
	}
}

// Carets: the primary caret's line shows every marker; another line shows
// the markers of a span an extra cursor touches.
func TestCaretsReveal(t *testing.T) {
	t.Parallel()
	d := sampleDoc(t)
	c := Carets{Line: 2, Extra: map[int][]int{4: {12}}} // an extra cursor on the y of *y*
	reveal := c.Revealer(d)
	// "Para **bold** and [link](url "t") `code`.": the caret's line keeps
	// its spans rendered but the one the caret is in.
	for _, m := range d.Lines[2].Marks {
		if reveal(2, m) {
			t.Errorf("the caret at the line's start reveals %+v", m)
		}
	}
	inBold := Carets{Line: 2, Col: 8}.Revealer(d)
	for _, m := range d.Lines[2].Marks {
		if inBold(2, m) != (m.Kind == markdown.MarkEmphasis) {
			t.Errorf("caret in **bold**: %+v revealed %v", m, inBold(2, m))
		}
	}
	// The pointer over a link reveals it; over other spans, nothing.
	hover := func(col int) func(int, Mark) bool {
		return Carets{Line: 0, Hovering: true, Hover: [2]int{2, col}}.Revealer(d)
	}
	for _, m := range d.Lines[2].Marks {
		if got := hover(20)(2, m); got != (m.Kind == markdown.MarkLink) {
			t.Errorf("pointer on the link: %+v revealed %v", m, got)
		}
		if hover(8)(2, m) || hover(36)(2, m) {
			t.Errorf("pointer on bold or code reveals %+v", m)
		}
	}
	if (Carets{Line: 0, Hover: [2]int{2, 20}}).Revealer(d)(2, d.Lines[2].Marks[2]) {
		t.Error("a hover without Hovering reveals the link")
	}
	// A heading's # shows on the caret's line wherever the caret is.
	if !(Carets{Line: 0, Col: 9}).Revealer(d)(0, d.Lines[0].Marks[0]) {
		t.Error("the caret's heading hides its #")
	}
	task := d.Lines[4]
	var shown, hidden []Mark
	for _, m := range task.Marks {
		if reveal(4, m) {
			shown = append(shown, m)
		} else {
			hidden = append(hidden, m)
		}
	}
	if len(shown) != 2 || shown[0].Kind != markdown.MarkEmphasis || shown[1].Kind != markdown.MarkEmphasis || shown[0].Group != shown[1].Group {
		t.Errorf("touched group: %v", shown)
	}
	if len(hidden) != 2 || hidden[0].Kind != markdown.MarkBullet || hidden[1].Kind != markdown.MarkTask {
		t.Errorf("untouched: %v", hidden)
	}
	// A cursor at a marker's edge touches it; one away does not.
	edge := Carets{Line: 0, Extra: map[int][]int{4: {2}}}.Revealer(d)
	if !edge(4, task.Marks[1]) {
		t.Error("a cursor at the box's start does not reveal it")
	}
	away := Carets{Line: 0, Extra: map[int][]int{4: {8}}}.Revealer(d) // on "task"
	for _, m := range task.Marks {
		if away(4, m) {
			t.Errorf("a cursor away reveals %+v", m)
		}
	}
	// A block marker (group 0) reveals when touched.
	if !(Carets{Line: 0, Extra: map[int][]int{4: {0}}}.Revealer(d)(4, task.Marks[0])) {
		t.Error("a cursor at the bullet does not reveal it")
	}
}

// Follow keeps a decoration aligned with an edit until the next parse: the
// lines an edit replaced show as written, the rest keep theirs.
func TestFollow(t *testing.T) {
	t.Parallel()
	d := sampleDoc(t)
	d.Follow(editor.Hunks{{A0: 3, A1: 5, B0: 3, B1: 8}}) // lines 3–4 became five lines
	if len(d.Lines) != 29 || d.Lines[0].Level != 1 {
		t.Fatalf("spliced: %d lines", len(d.Lines))
	}
	for i := 3; i <= 7; i++ {
		if l := d.Lines[i]; l.Marks != nil || l.Runs != nil || l.Bullet || l.Code || l.Plain || l.Quote != 0 || l.Level != 0 || l.Spans != nil {
			t.Errorf("line %d still decorated: %+v", i, l)
		}
	}
	if !d.Lines[8].Task || d.Lines[8].Marks[0].End != 3 || d.Lines[12].Quote != 1 || len(d.Lines[27].Marks) != 0 || d.Lines[27].Plain {
		t.Errorf("lines after the edit shifted: %+v %+v %+v", d.Lines[8], d.Lines[12], d.Lines[27])
	}
}

func sampleLines(i int) string { return strings.Split(sample, "\n")[i] }

// A code block's lines are its own, not the blank lines its block runs
// through after its closing fence (or its last indented line).
func TestCodeLinesStopAtTheBlock(t *testing.T) {
	t.Parallel()
	for _, src := range []string{"```go\nx\n```\n\n\nafter\n", "para\n\n    code\n\n\nafter\n", "```go\nx\n```\n\nafter [l](./o.md).\n"} {
		d := New(src, markdown.Parse(src))
		var code []int
		for i, l := range d.Lines {
			if l.Code {
				code = append(code, i)
			}
		}
		want := []int{0, 1, 2}
		if src[0] == 'p' {
			want = []int{2}
		}
		if fmt.Sprint(code) != fmt.Sprint(want) {
			t.Errorf("%q: code lines %v, want %v", src, code, want)
		}
	}
}

// A line that is only a picture names it (Src, Alt) and is one image
// marker, so off the caret's line the app shows a caption in its place;
// an inline picture in a paragraph stays as written.
func TestBlockImageLine(t *testing.T) {
	t.Parallel()
	src := "a\n\n![a cat](cat.png \"t\")\n\nb ![x](y.png) c\n"
	d := New(src, markdown.Parse(src))
	l := d.Lines[2]
	if l.Src != "cat.png" || l.Alt != "a cat" || l.Plain || len(l.Marks) != 1 || l.Marks[0] != (Mark{Start: 0, End: len("![a cat](cat.png \"t\")"), Kind: markdown.MarkImage}) {
		t.Fatalf("image line: %+v", l)
	}
	if d.Lines[3].Src != "" || d.Lines[4].Src != "" {
		t.Errorf("only the picture's own line names it: %+v %+v", d.Lines[3], d.Lines[4])
	}
}

// A span that crosses lines shows all its markers while the primary caret
// is inside it, on whichever line; outside it they hide off the caret's
// line as usual.
func TestCaretsRevealSpansAcrossLines(t *testing.T) {
	t.Parallel()
	src := "a **bold\nacross** b and [a\nlink](u) c\n\nnext\n"
	d := New(src, markdown.Parse(src))
	opening := d.Lines[0].Marks[0]
	if opening.Kind != markdown.MarkEmphasis || opening.Group == 0 {
		t.Fatalf("line 0 marks: %+v", d.Lines[0].Marks)
	}
	if !(Carets{Line: 1, Col: 2}).Revealer(d)(0, opening) {
		t.Error("a caret inside the bold span (on its second line) hides its opening **")
	}
	if (Carets{Line: 1, Col: 12}).Revealer(d)(0, opening) {
		t.Error("a caret past the span reveals its opening **")
	}
	var bracket Mark
	for _, m := range d.Lines[1].Marks {
		if m.Kind == markdown.MarkLink {
			bracket = m
			break
		}
	}
	if bracket.Group == 0 || !(Carets{Line: 2, Col: 1}).Revealer(d)(1, bracket) {
		t.Errorf("a caret inside the link's text on its next line hides its [ (%+v)", bracket)
	}
	if (Carets{Line: 4, Col: 1}).Revealer(d)(1, bracket) {
		t.Error("a caret in another paragraph reveals the link's [")
	}
}

// A mermaid fence's last line carries its diagram: the source between
// the fences and the fence's first line; other fences carry none.
func TestMermaidFenceDiagram(t *testing.T) {
	t.Parallel()
	src := "a\n\n```mermaid\ngraph TD\n  A --> B\n```\n\n```go\nx\n```\n\n``` Mermaid title\npie\n```\n"
	d := New(src, markdown.Parse(src))
	if got := d.Lines[5].Diagram; got != (Diagram{From: 2, Source: "graph TD\n  A --> B\n"}) {
		t.Errorf("closing fence's diagram = %+v", got)
	}
	if got := d.Lines[13].Diagram; got != (Diagram{From: 11, Source: "pie\n"}) {
		t.Errorf("a fence with a title and capitals: %+v", got)
	}
	for i, l := range d.Lines {
		if i != 5 && i != 13 && l.Diagram != (Diagram{}) {
			t.Errorf("line %d carries a diagram: %+v", i, l.Diagram)
		}
	}
}

// A table's last line carries its block (without the blank lines after
// it); its lines show as written; other lines carry none.
func TestTableLastLine(t *testing.T) {
	t.Parallel()
	src := "para\n| a | b |\n|:-:|--:|\n| 1 | 2 |\n\n\nafter\n\n| x |\n|---|\n"
	d := New(src, markdown.Parse(src))
	tb := d.Lines[3].Table
	if tb == nil || tb.Line != 1 || len(tb.Rows) != 1 || len(tb.Align) != 2 || tb.Align[0] != markdown.AlignCenter {
		t.Fatalf("line 3's table = %+v", tb)
	}
	if tb := d.Lines[9].Table; tb == nil || tb.Line != 8 || len(tb.Rows) != 0 {
		t.Fatalf("a table at the end without rows: %+v", tb)
	}
	for i, l := range d.Lines {
		if i != 3 && i != 9 && l.Table != nil {
			t.Errorf("line %d carries a table", i)
		}
		if want := i >= 1 && i <= 3 || i == 8 || i == 9; l.Plain != want {
			t.Errorf("line %d plain = %v, want %v", i, l.Plain, want)
		}
	}
}
