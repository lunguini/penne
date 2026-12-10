package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/workspace"
)

// A server's edit to a file with mixed line endings keeps each line's
// ending (it was refused before the edit went through editOnDisk).
func TestEditOnDiskKeepsLineEndings(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "mixed.txt")
	if err := os.WriteFile(path, []byte("one\r\ntwo\nthree\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	edit := lsp.TextEdit{Range: lsp.Range{Start: lsp.Position{Line: 1}, End: lsp.Position{Line: 1, Character: 3}}, NewText: "2"}
	written, err := editOnDisk([]diskEdit{lspDiskEdit(path, []lsp.TextEdit{edit})}, workspace.SavePath, nil)
	if err != nil || len(written) != 1 {
		t.Fatalf("editOnDisk: %v, %d written", err, len(written))
	}
	if b, _ := os.ReadFile(path); string(b) != "one\r\n2\nthree\r\n" {
		t.Fatalf("on disk: %q", b)
	}
}
