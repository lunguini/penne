package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

const inlineSource = "package main\n\nfunc main() {\n\tn := 1\n%s\tprintln(n + v|al)\n}\n"

// inlined runs Inline at the caret and waits for the edit.
func inlined(t *testing.T, d *flatest.Driver[State], f *paneFileView) string {
	t.Helper()
	version := f.doc.Version()
	d.Send(flatte.MenuEvent{ID: mInline})
	waitFor(t, d, "the inlining", func(*State) bool { return f.doc.Version() != version })
	return f.doc.Text().String()
}

// Inlining a variable's one use removes its declaration, in one undo step.
func TestInlineRemovesTheDeclaration(t *testing.T) {
	t.Parallel()
	d, f := goplsMain(t, strings.Replace(inlineSource, "%s", "\tval := n * 2\n", 1))
	was := f.doc.Text().String()
	if got := inlined(t, d, f); got != "package main\n\nfunc main() {\n\tn := 1\n\tprintln(n + n * 2)\n}" {
		t.Fatalf("inlined:\n%s", got)
	}
	d.Send(cmdKey('z'))
	if got := f.doc.Text().String(); got != was {
		t.Fatalf("one undo leaves:\n%s", got)
	}
}

// With another use the variable stays.
func TestInlineKeepsAVariableStillUsed(t *testing.T) {
	t.Parallel()
	d, f := goplsMain(t, strings.Replace(inlineSource, "%s", "\tval := n * 2\n\tprintln(val)\n", 1))
	if got := inlined(t, d, f); !strings.Contains(got, "\tval := n * 2\n\tprintln(val)\n") || strings.Contains(got, "n + val") {
		t.Fatalf("inlined:\n%s", got)
	}
}

// A declaration Penne cannot take out whole stays, and the status says so.
func TestInlineSaysWhatIsLeft(t *testing.T) {
	t.Parallel()
	d, f := goplsMain(t, strings.Replace(inlineSource, "%s", "\tval := n * 2 // twice\n", 1))
	if got := inlined(t, d, f); !strings.Contains(got, "// twice") {
		t.Fatalf("inlined:\n%s", got)
	}
	d.Settle()
	if s := d.State(); s.notice != "val has no use left: remove it where it is declared" {
		t.Fatalf("notice %q", s.notice)
	}
}

// Inlining a call leaves the function.
func TestInlineACallKeepsTheFunction(t *testing.T) {
	t.Parallel()
	d, f := goplsMain(t, "package main\n\nfunc twice(n int) int { return n * 2 }\n\nfunc main() { println(twi|ce(4)) }\n")
	if got := inlined(t, d, f); !strings.Contains(got, "func twice(") || strings.Contains(got, "println(twice") {
		t.Fatalf("inlined:\n%s", got)
	}
}
