//go:build darwin || linux

package workspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/lunguini/penne/internal/testwait"
)

func TestScanSkipsIgnoreFIFO(t *testing.T) {
	root := t.TempDir()
	write(t, root, "visible.txt", "")
	path := filepath.Join(root, ".gitignore")
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	type result struct {
		tree Tree
		err  error
	}
	done := make(chan result, 1)
	go func() {
		tree, err := ScanContext(ctx, root, 0)
		done <- result{tree, err}
	}()
	got, ok := testwait.RecvOK(done)
	if !ok {
		cancel()
		// Release a reader blocked in open so the goroutine can exit.
		if f, err := os.OpenFile(path, os.O_WRONLY|unix.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
		t.Fatal("scan blocked on an ignore FIFO without a writer")
	}
	visible, _ := listing(got.tree.Root)
	if got.err != nil || !slices.Contains(visible, "visible.txt") {
		t.Fatalf("scan returned %v, %v", visible, got.err)
	}
}
