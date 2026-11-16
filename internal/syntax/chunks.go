package syntax

import (
	"sort"
	"strings"
	"time"
)

// Long files are highlighted in chunks: each chunk is parsed on its own, so
// an edit re-highlights one chunk instead of the file, and colors arrive
// for the visible chunk first. A chunk starts at a top-level line (column
// 0, after a blank line), where parsing from scratch gives the same result
// as parsing the whole file in all but unusual text (a blank line followed
// by unindented text inside a multi-line string or comment).
//
// Boundaries are content-defined: a candidate line ends a chunk when its
// own hash picks it (and the chunk is long enough), never because of where
// the chunk started, so an edit moves only the boundaries next to it.
const (
	chunkWholeLines = 1500 // files up to this long are one chunk (exact)
	chunkMinLines   = 64
	chunkMaxLines   = 512 // ends at the next candidate once this long
	chunkHardLines  = 4 * chunkMaxLines
	chunkModulus    = 8
)

// Chunk is lines [Start, End) and a hash of their text.
type Chunk struct {
	Start, End int
	Hash       uint64
}

// Chunks splits a file into highlighting chunks covering it in order.
func Chunks(lines []string) []Chunk {
	if len(lines) == 0 {
		return nil
	}
	var cs []Chunk
	start := 0
	if len(lines) > chunkWholeLines {
		for i := 1; i < len(lines); i++ {
			n := i - start
			if n < chunkMinLines {
				continue
			}
			candidate := isBlank(lines[i-1]) && startsTopLevel(lines[i])
			if candidate && (lineHash(lines[i])%chunkModulus == 0 || n >= chunkMaxLines) || n >= chunkHardLines {
				cs = append(cs, chunkOf(lines, start, i))
				start = i
			}
		}
	}
	return append(cs, chunkOf(lines, start, len(lines)))
}

func isBlank(s string) bool { return strings.TrimSpace(s) == "" }

func startsTopLevel(s string) bool {
	if s == "" {
		return false
	}
	switch s[0] {
	case ' ', '\t', '}', ')', ']':
		return false
	}
	return true
}

// FNV-1a, inline: hashing every line of a long file on each pass must not
// allocate.
const (
	fnvOffset = 14695981039346656037
	fnvPrime  = 1099511628211
)

func fnvString(h uint64, s string) uint64 {
	for i := 0; i < len(s); i++ {
		h = (h ^ uint64(s[i])) * fnvPrime
	}
	return h
}

func lineHash(s string) uint64 { return fnvString(fnvOffset, s) }

func chunkOf(lines []string, start, end int) Chunk {
	h := uint64(fnvOffset)
	for _, l := range lines[start:end] {
		h = (fnvString(h, l) ^ '\n') * fnvPrime
	}
	return Chunk{Start: start, End: end, Hash: h}
}

// Cache holds highlighted chunks by hash. A Cache is never changed once
// shared: With and Only return new ones, so a background pass can read one
// while the app moves on.
type Cache map[uint64][][]Span

// With returns c plus add.
func (c Cache) With(add map[uint64][][]Span) Cache {
	out := make(Cache, len(c)+len(add))
	for k, v := range c {
		out[k] = v
	}
	for k, v := range add {
		out[k] = v
	}
	return out
}

// Only returns c without the chunks not in cs (what the file no longer has).
func (c Cache) Only(cs []Chunk) Cache {
	out := make(Cache, len(cs))
	for _, ch := range cs {
		if v, ok := c[ch.Hash]; ok {
			out[ch.Hash] = v
		}
	}
	return out
}

// PassResult is one pass's work: the chunks it highlighted, and whether
// every chunk is now highlighted.
type PassResult struct {
	Computed map[uint64][][]Span
	Done     bool
}

// Pass highlights chunks cache lacks, nearest line near first, until budget
// is spent (always at least one) or stop reports true. A language without
// highlighting is done at once. Safe for concurrent use.
func Pass(path string, lines []string, cs []Chunk, cache Cache, near int, budget time.Duration, stop func() bool) PassResult {
	if _, ok := Language(path); !ok {
		return PassResult{Done: true}
	}
	var todo []Chunk
	for _, c := range cs {
		if _, ok := cache[c.Hash]; !ok {
			todo = append(todo, c)
		}
	}
	dist := func(c Chunk) int {
		switch {
		case near < c.Start:
			return c.Start - near
		case near >= c.End:
			return near - c.End + 1
		}
		return 0
	}
	sort.SliceStable(todo, func(i, j int) bool { return dist(todo[i]) < dist(todo[j]) })
	out := PassResult{Computed: map[uint64][][]Span{}}
	t0 := time.Now()
	for i, c := range todo {
		if i > 0 && (time.Since(t0) >= budget || stop != nil && stop()) {
			return out
		}
		if _, dup := out.Computed[c.Hash]; dup {
			continue
		}
		r, ok := Highlight(path, lines[c.Start:c.End])
		if !ok { // too large to parse: plain, and not retried
			r.Lines = make([][]Span, c.End-c.Start)
		}
		out.Computed[c.Hash] = r.Lines
	}
	out.Done = true
	return out
}

// Assemble lays the cached chunks out as per-line spans for n lines. Lines
// of chunks the cache lacks keep fallback's spans (the previous colors,
// already shifted to the current lines) until a pass reaches them.
func Assemble(cs []Chunk, cache Cache, fallback [][]Span, n int) [][]Span {
	out := make([][]Span, n)
	for _, c := range cs {
		if spans, ok := cache[c.Hash]; ok {
			copy(out[c.Start:c.End], spans)
		} else if c.Start < len(fallback) {
			copy(out[c.Start:c.End], fallback[c.Start:min(c.End, len(fallback))])
		}
	}
	return out
}

// Language is the name of path's language when Penne highlights it.
func Language(path string) (string, bool) {
	_, name, ok := highlighterFor(path)
	return name, ok
}
