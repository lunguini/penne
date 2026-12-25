package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lang"
)

// uncommented are the languages whose text has no comments.
var uncommented = []string{"diff", "plain", "vimdoc"}

// Toggle Comment puts a line of every language Penne knows in a comment and
// takes it out again, as it was. It asks the languages' folders alone, so it
// holds with any set of grammars.
func TestToggleCommentInEveryLanguage(t *testing.T) {
	t.Parallel()
	const line = "  a line of it"
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	for _, id := range lang.Now().Names() {
		v := blockCommentDoc(t, d, "one\n"+line+"\nthree\n")
		s.currentFile().lang = id
		v.SetCursor(buffer.Pos{Line: 1, Col: 4}, false)
		s.toggleLineComment(flatte.Effects[State]{})
		on := v.Line(1)
		if slices.Contains(uncommented, id) {
			if on != line {
				t.Errorf("%s has comments: %q", id, on)
			}
			continue
		}
		if on == line || !strings.HasPrefix(on, "  ") || !strings.Contains(on, "a line of it") {
			t.Errorf("%s: %q", id, on)
			continue
		}
		s.toggleLineComment(flatte.Effects[State]{})
		if off := v.Line(1); off != line {
			t.Errorf("%s: %q, then %q", id, on, off)
		}
		if v.Line(0) != "one" || v.Line(2) != "three" {
			t.Errorf("%s: the lines around it changed", id)
		}
	}
}
