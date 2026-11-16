package syntax

import (
	"math/rand"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func goLines(funcs int) []string {
	lines := []string{"package big", ""}
	for i := range funcs {
		s := strconv.Itoa(i)
		lines = append(lines,
			"// handler"+s+" answers.",
			"func handler"+s+"(x int) (string, error) {",
			"\tif x > "+s+" {",
			"\t\treturn \"\", fmt.Errorf(\"too big: %d\", x)",
			"\t}",
			"\treturn strconv.Itoa(x * "+s+"), nil",
			"}",
			"",
		)
	}
	return lines
}

func TestChunksCoverTheFileInOrder(t *testing.T) {
	for _, lines := range [][]string{nil, {""}, goLines(3), goLines(2000), make([]string, 9000)} {
		cs := Chunks(lines)
		if len(lines) == 0 {
			if len(cs) != 0 {
				t.Fatalf("empty file: %v", cs)
			}
			continue
		}
		at := 0
		for _, c := range cs {
			if c.Start != at || c.End <= c.Start {
				t.Fatalf("%d lines: chunk %+v after %d", len(lines), c, at)
			}
			at = c.End
		}
		if at != len(lines) {
			t.Fatalf("%d lines: chunks end at %d", len(lines), at)
		}
	}
	if n := len(Chunks(goLines(100))); n != 1 {
		t.Fatalf("a small file is %d chunks, want 1 (highlighted whole)", n)
	}
	cs := Chunks(goLines(12_500)) // 100k lines
	if len(cs) < 50 {
		t.Fatalf("100k lines in %d chunks", len(cs))
	}
	for _, c := range cs[:len(cs)-1] {
		if n := c.End - c.Start; n < chunkMinLines || n > chunkMaxLines {
			t.Fatalf("chunk of %d lines", n)
		}
	}
}

// An edit changes only the chunks near it: boundaries are chosen by
// content, so they fall back into step right after the edit.
func TestChunksResyncAfterAnEdit(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	base := goLines(12_500)
	old := hashes(Chunks(base))
	for range 50 {
		lines := slices.Clone(base)
		at := r.Intn(len(lines))
		switch r.Intn(3) {
		case 0:
			lines = slices.Insert(lines, at, "\tx := 1", "")
		case 1:
			lines = slices.Delete(lines, at, min(at+3, len(lines)))
		default:
			lines[at] += " // edited"
		}
		changed := 0
		for h := range hashes(Chunks(lines)) {
			if !old[h] {
				changed++
			}
		}
		if changed > 3 {
			t.Fatalf("an edit at line %d changed %d chunks", at, changed)
		}
	}
}

func hashes(cs []Chunk) map[uint64]bool {
	m := map[uint64]bool{}
	for _, c := range cs {
		m[c.Hash] = true
	}
	return m
}

// Highlighting chunk by chunk gives each line the spans of its chunk
// highlighted alone, and a one-chunk file exactly what Highlight gives.
func TestPassesAssembleTheFile(t *testing.T) {
	for _, lines := range [][]string{goLines(40), goLines(1500)} {
		cs := Chunks(lines)
		cache := Cache{}
		var spans [][]Span
		for i := 0; ; i++ {
			got := Pass("x.go", lines, cs, cache, len(lines)/2, time.Millisecond, nil)
			cache = cache.With(got.Computed)
			spans = Assemble(cs, cache, spans, len(lines))
			if got.Done {
				break
			}
			if i > len(cs) {
				t.Fatal("passes never finished")
			}
		}
		for _, c := range cs {
			want, ok := Highlight("x.go", lines[c.Start:c.End])
			if !ok {
				t.Fatal("not highlighted")
			}
			if !reflect.DeepEqual(spans[c.Start:c.End], want.Lines) {
				t.Fatalf("chunk %+v differs from highlighting it alone", c)
			}
		}
	}
}

// The first pass does the chunk at the viewport first.
func TestPassStartsNearTheViewport(t *testing.T) {
	lines := goLines(12_500)
	cs := Chunks(lines)
	near := 70_000
	got := Pass("x.go", lines, cs, Cache{}, near, time.Nanosecond, nil)
	if got.Done || len(got.Computed) != 1 {
		t.Fatalf("one tiny pass computed %d chunks (done=%v)", len(got.Computed), got.Done)
	}
	for _, c := range cs {
		if c.Start <= near && near < c.End {
			if _, ok := got.Computed[c.Hash]; !ok {
				t.Fatal("the viewport's chunk was not first")
			}
		}
	}
	// Missing chunks keep their fallback spans until computed.
	fallback := make([][]Span, len(lines))
	fallback[0] = []Span{{0, 7, KindKeyword}}
	spans := Assemble(cs, Cache{}.With(got.Computed), fallback, len(lines))
	if !reflect.DeepEqual(spans[0], fallback[0]) {
		t.Fatalf("fallback lost: %v", spans[0])
	}
}

func TestUnsupportedLanguageHasNoChunksToDo(t *testing.T) {
	lines := strings.Split("just\ntext", "\n")
	got := Pass("notes.unknownext", lines, Chunks(lines), Cache{}, 0, time.Second, nil)
	if !got.Done || len(got.Computed) != 0 {
		t.Fatalf("unknown language: %+v", got)
	}
	if _, ok := Language("notes.unknownext"); ok {
		t.Fatal("Language reported an unknown extension")
	}
	if name, ok := Language("a/b.go"); !ok || name != "go" {
		t.Fatalf("Language(go) = %q %v", name, ok)
	}
}
