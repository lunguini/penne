package app

import (
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// A file with one very long line is a large file: it opens without
// highlighting, language server, guides or soft wrap, says so over the
// code, and the bar's button turns them on for that file.
func TestLargeFileOpensLightAndTurnsOnAnyway(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x := 1; ", largeLineChars/8+10)
	text := "package main\n\nfunc f() {\n\tif x {\n\t\t" + long + "\n\t}\n}\n"
	fake := lsptest.New()
	d := launch(t, restoreRoot(t, map[string]string{"go.mod": "module m\n", "big.go": text}), withLanguageServer(fake))
	openAll(t, d, "big.go")
	s := d.State()
	s.settings.cfg.Editor.SoftWrap = true
	f := s.currentFile().openFile
	if !f.light() || f.colors != nil {
		t.Fatalf("large %v on %v colors %v: a file with a %d-character line should open light", f.large, f.largeOn, f.colors != nil, len(long))
	}
	frame := frameText(d.Frame())
	for _, want := range []string{"Large file: some features are off", "Turn on anyway"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("frame lacks %q:\n%s", want, frame[:min(len(frame), 2400)])
		}
	}
	if strings.Contains(frame, "▏") {
		t.Fatal("a large file draws indent guides")
	}
	if s.paneView(s.pane).softWrap() {
		t.Fatal("a large file wraps its lines")
	}
	d.Settle()
	if f.lspVersion != 0 {
		t.Fatal("a large file was handed to a language server")
	}
	// Editing works as ever, brackets close without reading the syntax.
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 1}, false)
	typeText(d, "(")
	if got := f.doc.Line(1); got != "()" {
		t.Fatalf("typing in a large file: %q", got)
	}
	// Turn it on anyway.
	clickTarget(t, d, idLargeOn)
	d.Settle()
	if f.light() || f.colors == nil {
		t.Fatalf("still light after the button: on %v colors %v", f.largeOn, f.colors != nil)
	}
	waitFor(t, d, "the language server", func(*State) bool { return f.lspVersion > 0 })
	if frame := frameText(d.Frame()); strings.Contains(frame, "Turn on anyway") {
		t.Fatalf("the bar is still shown:\n%s", frame[:min(len(frame), 1500)])
	}
}

func TestLargeTextLimits(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		text buffer.Text
		want bool
	}{
		{"small", buffer.FromString("a\nb"), false},
		{"many lines", buffer.FromString(strings.Repeat("\n", largeLines)), true},
		{"exactly the lines", buffer.FromString(strings.Repeat("\n", largeLines-1)), false},
		{"a long line", buffer.FromString("a\n" + strings.Repeat("x", largeLineChars+1)), true},
		{"a line at the limit", buffer.FromString(strings.Repeat("x", largeLineChars)), false},
		{"many bytes", buffer.FromString(strings.Repeat(strings.Repeat("y", 1000)+"\n", largeBytes/1000+10)), true},
	}
	for _, c := range cases {
		if got := largeText(c.text); got != c.want {
			t.Errorf("%s: largeText = %v, want %v", c.name, got, c.want)
		}
	}
}
