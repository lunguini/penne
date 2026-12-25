package app

import (
	"path/filepath"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/symbols"
)

// A file that cannot be read is said to be, not taken for one that says
// nothing: a stand-in's row, Go to Test's pair.
func TestAFileThatCannotBeReadIsSaid(t *testing.T) {
	t.Parallel()
	gone := filepath.Join(t.TempDir(), "gone_test.go")
	if got := lineOf(gone, 0, nil); got != "Could not read gone_test.go" {
		t.Errorf("a stand-in's line: %q", got)
	}
	a := &testAsk{lang: "go", disk: filepath.Join(filepath.Dir(gone), "a.go"), files: map[string]string{"gone_test.go": gone}, open: map[string]buffer.Text{}}
	if _, err := a.read("gone_test.go"); err == nil {
		t.Errorf("read a file that is not there")
	}
	to, ok := a.function(symbols.Symbol{Name: "F", Kind: symbols.KindFunction}, "gone_test.go", false, []string{"gone_test.go"})
	if !ok || to.unreadable != "gone_test.go" || to.path != "" {
		t.Errorf("Go to Test of a pair that cannot be read: %+v %v", to, ok)
	}
	a.open[gone] = buffer.New([]string{"package a"})
	if text, err := a.read("gone_test.go"); err != nil || text != "package a" {
		t.Errorf("the open one's text: %q, %v", text, err)
	}
}
