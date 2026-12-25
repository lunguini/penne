package app

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/lunguini/penne/internal/testwait"
	"github.com/lunguini/penne/internal/workspace"
)

func TestReadAheadReadsSeveralAtOnceInOrder(t *testing.T) {
	t.Parallel()
	var paths []string
	for i := range 60 {
		paths = append(paths, strconv.Itoa(i))
	}
	var out, most, begun atomic.Int32
	both := make(chan struct{})
	read := func(p string) string {
		for n := out.Add(1); ; {
			if m := most.Load(); n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		defer out.Add(-1)
		if begun.Add(1) == 2 {
			close(both)
		}
		if _, ok := testwait.RecvOK(both); !ok {
			t.Error("a file was read alone")
		}
		return "read " + p
	}
	var got []string
	readAhead(t.Context(), paths, 3, read, func(p, r string) bool {
		if r != "read "+p {
			t.Errorf("%s was given %q", p, r)
		}
		got = append(got, p)
		return len(got) < 10
	})
	if !slices.Equal(got, paths[:10]) {
		t.Fatalf("taken: %v", got)
	}
	if most.Load() > 3 || begun.Load() > 34 {
		t.Fatalf("%d at once, %d read for 10 taken", most.Load(), begun.Load())
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	readAhead(ctx, paths, 3, func(string) int { return 0 }, func(string, int) bool {
		t.Error("taken after the end")
		return false
	})
}

// The symbols are read several files at a time, as the parser takes seconds
// for a large project; what one pass finds is what reading them one after
// the other did.
func TestSymbolPassReadsEveryFile(t *testing.T) {
	t.Parallel()
	texts, present, pending := map[string]string{}, map[string]symbolFileCandidate{}, map[string]uint64{"gone.go": 1}
	for i := range 40 {
		texts[fmt.Sprintf("f%02d.go", i)] = fmt.Sprintf("package a\n\nfunc F%02d() {}\n", i)
	}
	root := restoreRoot(t, texts)
	for p := range texts {
		present[p], pending[p] = symbolFileCandidate{path: p, root: root, rel: p, display: p, lang: "go"}, 1
	}
	files := map[string]indexedSymbolFile{"gone.go": {bytes: 5}}
	b := updateProjectSymbols(t.Context(), pending, present, files, map[string]workspace.FileStamp{}, 5, false)
	if len(b.files) != 40 || len(b.processed) != 41 || b.truncated {
		t.Fatalf("%d files, %d processed, truncated %v", len(b.files), len(b.processed), b.truncated)
	}
	size := int64(0)
	for p, text := range texts {
		if f := b.files[p]; len(f.symbols) != 1 || f.symbols[0].Name != "F"+p[1:3] {
			t.Fatalf("%s: %+v", p, f)
		}
		size += int64(len(text))
	}
	if b.bytes != size {
		t.Fatalf("%d bytes counted of %d", b.bytes, size)
	}
}
