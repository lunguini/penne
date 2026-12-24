package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
)

func TestPluralWord(t *testing.T) {
	tests := []struct {
		name      string
		n         int
		one, many string
		word      string
		suffix    string
	}{
		{name: "singular", n: 1, one: "file", many: "files", word: "file", suffix: ""},
		{name: "plural", n: 2, one: "file", many: "files", word: "files", suffix: "s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pluralWord(tt.n, tt.one, tt.many); got != tt.word {
				t.Fatalf("pluralWord(%d, %q, %q) = %q, want %q", tt.n, tt.one, tt.many, got, tt.word)
			}
			if got := plural(tt.n); got != tt.suffix {
				t.Fatalf("plural(%d) = %q, want %q", tt.n, got, tt.suffix)
			}
		})
	}
}

// The terminal's bottom line names the key that leaves where the keyboard
// is, and that key does: Tab types a tab in the code.
func TestTheBottomLineNamesTheKeyThatLeaves(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	hint := func(want, not string) {
		t.Helper()
		lines := strings.Split(strings.TrimRight(frameText(d.Frame()), "\n"), "\n")
		if last := lines[len(lines)-1]; !strings.Contains(last, want) || strings.Contains(last, not) {
			t.Fatalf("the bottom line has not %q: %q", want, last)
		}
	}
	s.focus.Select(int(PaneEditor))
	hint("Esc: files", "Tab")
	d.Send(key(flatte.KeyEscape))
	if s.focused() != PaneTree {
		t.Fatalf("Escape went to %v", s.focused())
	}
	hint("Tab: switch pane", "Esc")
	d.Send(key(flatte.KeyTab))
	if s.focused() == PaneTree {
		t.Fatal("Tab stayed in the files")
	}
	withTerminal(t, d)
	hint(s.termChord(mTerminalFocus)+": editor", "Tab")
	d.Send(key(flatte.KeyF4))
	if s.focused() != PaneEditor {
		t.Fatalf("F4 went to %v", s.focused())
	}
}
