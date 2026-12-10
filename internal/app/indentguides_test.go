package app

import (
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

const guideSource = "package main\n\nfunc f() {\n\tif x {\n\t\ty := 1\n\n\t\tz := 2\n\t}\n}\n"

func TestIndentGuidesDrawAtEachLevelThroughBlankLines(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", guideSource, 4, 4)
	frame := frameText(d.Frame())
	for _, want := range []string{"▏   ▏   y := 1", "▏   ▏   z := 2", "▏   if x {"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("frame lacks %q:\n%s", want, frame)
		}
	}
	// The blank line between the two statements keeps both guides.
	if !strings.Contains(frame, "▏   ▏") || strings.Count(frame, "▏") != 8 {
		t.Fatalf("guides are broken at the blank line:\n%s", frame)
	}
	if strings.Contains(frame, "▏package") || strings.Contains(frame, "▏func f") || strings.Contains(frame, "▏}") {
		t.Fatalf("a line at no indent has a guide:\n%s", frame)
	}
	// The text is untouched: a guide is a drawn cell, not a character.
	if got := d.State().currentFile().doc.Line(4); got != "\t\ty := 1" {
		t.Fatalf("the line holds %q", got)
	}
}

func TestIndentGuideOfTheCaretsBlockIsStronger(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", guideSource, 4, 4)
	s := d.State()
	v := s.paneView(s.pane)
	lines := v.visibleLines(0, 9)
	guides := v.indentGuides(lines)
	strong := func(line int) (cols []int) {
		for _, g := range guides[line] {
			if g.strong {
				cols = append(cols, g.col)
			}
		}
		return cols
	}
	// Caret in the if's body (level 2): its guide, the second, over the body's lines.
	for _, line := range []int{4, 5, 6} {
		if got := strong(line); len(got) != 1 || got[0] != 4 {
			t.Fatalf("line %d: strong guides %v, want the second only", line, got)
		}
	}
	if got := strong(3); len(got) != 0 { // the if line is not in its block
		t.Fatalf("the if line has strong guides %v", got)
	}
	if got := strong(7); len(got) != 0 {
		t.Fatalf("the closing line has strong guides %v", got)
	}
	// Moving the caret out of the body moves the strong guide.
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 3, Col: 3}, false)
	guides = v.indentGuides(lines)
	for _, line := range []int{3, 4, 5, 6, 7} { // the function's block: its first guide
		if got := strong(line); len(got) != 1 || got[0] != 0 {
			t.Fatalf("with the caret on the if line, line %d has strong guides %v, want the first", line, got)
		}
	}
}

func TestIndentGuidesFollowTheIndentOfTheFile(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "a.js", "function f() {\n  if (x) {\n    y();\n  }\n}\n", 2, 4)
	if frame := frameText(d.Frame()); !strings.Contains(frame, "▏ ▏ y();") {
		t.Fatalf("a two-space file has guides every two columns:\n%s", frame)
	}
}

func TestIndentGuidesOffForSettingProseAndLargeFiles(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", guideSource, 4, 4)
	d.State().settings.cfg.Editor.NoIndentGuides = true
	if frame := frameText(d.Frame()); strings.Contains(frame, "▏") {
		t.Fatalf("guides show with the setting off:\n%s", frame)
	}
	d.State().settings.cfg.Editor.NoIndentGuides = false
	d.State().currentFile().large = true
	if frame := frameText(d.Frame()); strings.Contains(frame, "▏") {
		t.Fatalf("guides show in a large file:\n%s", frame)
	}
	notes := codeAt(t, "notes.txt", "a\n    b\n        c\n", 1, 4)
	if frame := frameText(notes.Frame()); strings.Contains(frame, "▏") {
		t.Fatalf("guides show in plain text:\n%s", frame)
	}
}
