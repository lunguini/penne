package diff

import (
	"slices"
	"strings"
	"testing"
)

func TestNumbered(t *testing.T) {
	t.Parallel()
	a := strings.Split("1 2 3 4 5 6 7 8 9", " ")
	b := strings.Split("1 2 x 4 5 6 7 8 9 y", " ")
	text, shown := Numbered(a, b, Lines(a, b), 1)
	want := "…\n     2  2\n       -3\n     3 +x\n     4  4\n…\n     9  9\n    10 +y\n"
	if text != want {
		t.Errorf("got\n%s\nwant\n%s", text, want)
	}
	if !slices.Equal(shown, [][2]int{{2, 4}, {9, 10}}) {
		t.Errorf("shown %v", shown)
	}
	if text, shown = Numbered(a, nil, Lines(a, nil), 3); strings.Count(text, "-") != 9 || shown != nil {
		t.Errorf("a deleted file: %v\n%s", shown, text)
	}
	if text, shown = Numbered(a, a, Lines(a, a), 3); text != "" || shown != nil {
		t.Errorf("no change: %v\n%s", shown, text)
	}
	long := []string{strings.Repeat("é", 5000)}
	if text, _ = Numbered(nil, long, Lines(nil, long), 3); len(text) > numberedLine+20 {
		t.Errorf("a long line whole: %d bytes", len(text))
	}
}
