//go:build (darwin && cgo) || linux

package term

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProcDirectoryAfterCD(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(parent, "project")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := Start(Spec{Argv: []string{"/bin/sh", "-c", "cd .. && echo ready; read line"}, Dir: child, Cols: 80, Rows: 24}, NewQueue())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	output(t, p, "ready")
	if got := p.Directory(); got != parent {
		t.Fatalf("shell directory %q, want %q", got, parent)
	}
}
