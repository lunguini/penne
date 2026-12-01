package app

import (
	"testing"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

// The status bar counts what is selected: characters (runes, line breaks
// included), lines when it spans several, and how many selections when
// more than one; nothing for a bare caret.
func TestSelectionSize(t *testing.T) {
	doc := editor.New(buffer.New([]string{"héllo world", "second line", "third", ""}))
	v := doc.View(editor.UnshownView)
	if got := selectionSize(v); got != "" {
		t.Fatalf("caret: %q", got)
	}
	v.Select(buffer.Pos{Line: 0, Col: 0}, buffer.Pos{Line: 0, Col: len("héllo")})
	if got := selectionSize(v); got != "5 characters selected" {
		t.Errorf("one line: %q", got)
	}
	v.Select(buffer.Pos{Line: 0, Col: len("héllo ")}, buffer.Pos{Line: 1, Col: 6})
	if got := selectionSize(v); got != "12 characters, 2 lines selected" {
		t.Errorf("two lines: %q", got)
	}
	v.SetSels([]editor.Sel{{Anchor: buffer.Pos{Line: 0, Col: 0}, Cursor: buffer.Pos{Line: 0, Col: 1}}, {Anchor: buffer.Pos{Line: 2, Col: 0}, Cursor: buffer.Pos{Line: 2, Col: 5}}, {Anchor: buffer.Pos{Line: 1, Col: 0}, Cursor: buffer.Pos{Line: 1, Col: 0}}}, 0)
	if got := selectionSize(v); got != "2 selections: 6 characters selected" {
		t.Errorf("multi: %q", got)
	}
}
