package syntax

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
func Chunks(lines []string) []Chunk { return chunksOf(lineSlice(lines), 0) }

type lineSlice []string

func (s lineSlice) Lines() int        { return len(s) }
func (s lineSlice) Line(i int) string { return s[i] }

// chunksOf chunks t from line start (a chunk boundary) to the end.
func chunksOf(t Lines, start int) []Chunk {
	cs := boundsOf(t, start)
	for i := range cs {
		cs[i] = chunkOf(t, cs[i].Start, cs[i].End)
	}
	return cs
}

// boundsOf is chunksOf without the hashes (Hash 0).
func boundsOf(t Lines, start int) []Chunk {
	n := t.Lines()
	if n == 0 {
		return nil
	}
	if n <= chunkWholeLines {
		return []Chunk{{Start: 0, End: n}}
	}
	var cs []Chunk
	for start < n {
		end := nextBoundary(t, start)
		cs = append(cs, Chunk{Start: start, End: end})
		start = end
	}
	return cs
}

// nextBoundary is the end of the chunk starting at line start. It depends
// only on the text from start on, so chunking resumes identically from any
// boundary. A long chunk with no chosen candidate ends at any line its hash
// picks (files without blank lines), and at worst at chunkHardLines.
func nextBoundary(t Lines, start int) int {
	n := t.Lines()
	for i := start + chunkMinLines; i < n; i++ {
		k := i - start
		line := t.Line(i)
		candidate := isBlank(t.Line(i-1)) && startsTopLevel(line)
		if !candidate && k < chunkMaxLines {
			continue
		}
		h := lineHash(line)
		switch {
		case candidate && (pick(h, chunkModulus) || k >= chunkMaxLines),
			k >= chunkMaxLines && pick(h, chunkModulus*8),
			k >= chunkHardLines:
			return i
		}
	}
	return n
}

func isBlank(s string) bool {
	for i := range len(s) {
		switch s[i] {
		case ' ', '\t', '\r', '\f', '\v':
		default:
			return false
		}
	}
	return true
}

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
	for i := range len(s) {
		h = (h ^ uint64(s[i])) * fnvPrime
	}
	return h
}

func lineHash(s string) uint64 { return fnvString(fnvOffset, s) }

// pick chooses about 1 in m hashes. FNV-1a's low bits depend only on the
// low bits of each byte, so they are mixed first (splitmix64's finalizer)
// and the top bits decide.
func pick(h, m uint64) bool {
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	h ^= h >> 31
	return (h>>32)%m == 0
}

func chunkOf(t Lines, start, end int) Chunk {
	h := uint64(fnvOffset)
	for i := start; i < end; i++ {
		h = (fnvString(h, t.Line(i)) ^ '\n') * fnvPrime
	}
	return Chunk{Start: start, End: end, Hash: h}
}

// Language is the name of path's language when Penne highlights it.
func Language(path string) (string, bool) {
	if e := languageOf(path); e != nil {
		return e.Name, true
	}
	return "", false
}
