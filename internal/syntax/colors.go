package syntax

import (
	"slices"
	"sort"

	"github.com/lunguini/penne/internal/buffer"
)

// Lines is read access to a text by line (buffer.Text has it).
type Lines interface {
	Lines() int
	Line(i int) string
}

// Huge files color lazily: only chunks within hugeRadius lines of the view
// are highlighted, and colors further than twice that are dropped, so
// memory and CPU follow the view rather than the file.
var hugeLines = 200_000

const hugeRadius = 3000

// Colors is a file's highlighting, held per chunk (see Chunks). It is owned
// by one goroutine (the app's loop): edits re-chunk only the lines around
// them, and a line's colors are found by a binary search over chunks, so
// no per-keystroke work grows with the file. Highlighting itself runs
// elsewhere: Want hands out jobs (a chunk's lines), RunJobs does them on
// any goroutine, and Apply takes the results back.
type Colors struct {
	path     string
	language string
	lang     bool  // the path's language is highlighted at all
	text     Lines // the text as of the last edit (jobs copy their lines from it)
	ents     []entry
	total    int
	cache    map[uint64][][]Span // highlighted chunks by hash: current, and recently replaced (undo)
	inflight map[uint64]bool
	host     *host // set for a language that holds others: each chunk then starts in a state of it
	lastMade int   // chunks the last Edit rebuilt (tests)
	restated int   // chunks an edit elsewhere made start in another state (tests)
	asked    int   // chunks read because their ranges were asked for (tests)
	snaps    int   // edits that ended a chunk at an old boundary (tests)
}

// resyncChunks bounds how far past an edit re-chunking runs before it
// ends a chunk at the next old boundary instead of waiting for the content
// to pick one: every edit then costs a few chunks, whatever the text. The
// chunks may then differ from chunking the text afresh, which only moves
// where parsing restarts (every boundary is still a sensible start).
const resyncChunks = 8

type entry struct {
	Chunk  // Hash is computed when first needed (hashed)
	hashed bool
	state  hostState // what of a host file the chunk starts in
	nested []Nested  // the ranges of a host file in it, once held
	held   bool
	spans  [][]Span // the chunk's colors, or until fresh, those carried over from before an edit
	fresh  bool     // spans are this chunk's own highlight
}

// hash is entry k's hash, computed on first use: most chunks of a huge
// file are never colored, so opening one hashes none of them.
func (c *Colors) hash(k int) uint64 {
	e := &c.ents[k]
	if !e.hashed {
		e.Hash, e.hashed = chunkOf(c.text, e.Start, e.End).Hash^e.state.hash(), true
	}
	return e.Hash
}

// Job is a chunk to highlight: its hash and its lines.
type Job struct {
	Hash  uint64
	Lines []string
	state hostState
}

// NewColors chunks t for path, with nothing highlighted yet.
func NewColors(path string, t Lines) *Colors {
	lang, ok := Language(path)
	if !ok {
		lang = PlainText
	}
	return NewColorsForLanguage(path, t, lang)
}

// NewColorsForLanguage chunks t for lang, regardless of path's suffix.
func NewColorsForLanguage(path string, t Lines, lang string) *Colors {
	canonical, ok := ResolveLanguage(lang)
	if !ok {
		canonical = PlainText
	}
	_, _, highlights := highlighterForName(canonical)
	c := &Colors{path: path, language: canonical, lang: highlights, text: t, total: t.Lines(), cache: map[uint64][][]Span{}, inflight: map[uint64]bool{}}
	scan := t
	if r, ok := t.(interface {
		LinesRange([]string, int, int) []string
	}); ok { // one copy of the line headers beats a lookup per line
		scan = lineSlice(r.LinesRange(nil, 0, t.Lines()))
	}
	for _, ch := range boundsOf(scan, 0) {
		c.ents = append(c.ents, entry{Chunk: ch})
	}
	if c.host = hosts[canonical]; c.host != nil {
		st := c.host.start()
		for k := range c.ents {
			e := &c.ents[k]
			e.state = st
			st = c.host.scan(st, scan, e.Start, e.End, nil)
		}
	}
	return c
}

// Path is the file the colors are for.
func (c *Colors) Path() string { return c.path }

// Language is the canonical language used by these colors.
func (c *Colors) Language() string { return c.language }

// Line is line i's spans (nil when not highlighted).
func (c *Colors) Line(i int) []Span {
	k := c.find(i)
	if k < 0 {
		return nil
	}
	e := &c.ents[k]
	if e.spans == nil || i-e.Start >= len(e.spans) {
		return nil
	}
	return e.spans[i-e.Start]
}

// find is the index of the entry holding line i, or -1.
func (c *Colors) find(i int) int {
	k := sort.Search(len(c.ents), func(k int) bool { return c.ents[k].Start > i }) - 1
	if k < 0 || i >= c.ents[k].End {
		return -1
	}
	return k
}

// Edit follows an edit to t: old lines [from, oldEnd) became [from,
// newEnd). Chunks are rebuilt from the one holding the edit until the
// boundaries fall back into step with the old ones (content-defined, so
// that is soon), and the rest shift. New chunks keep the colors of lines
// that did not change until they are highlighted; the edited lines have
// none.
func (c *Colors) Edit(t Lines, from, oldEnd, newEnd int) {
	delta := newEnd - oldEnd
	old := c.ents
	carry := func(k int) []Span { // new line k's colors from before the edit
		switch {
		case k < from:
			return c.Line(k)
		case k >= newEnd:
			return c.Line(k - delta)
		}
		return nil
	}
	if t.Lines() <= chunkWholeLines || len(old) <= 1 {
		c.replace(t, 0, len(old), chunksOf(t, 0), carry)
		return
	}
	a := max(c.find(min(from, c.total-1)), 0)
	if a > 0 && old[a].Start == from {
		a-- // the edit may remove the boundary at its first line
	}
	var made []Chunk
	j := len(old)
	for s := old[a].Start; ; {
		end := nextBoundary(t, s)
		made = append(made, chunkOf(t, s, end))
		if end >= t.Lines() {
			break
		}
		if end >= newEnd {
			// An old chunk starts here: from now on the text, and so the
			// chunking, is as before.
			k := sort.Search(len(old), func(k int) bool { return old[k].Start >= end-delta })
			if k > a && k < len(old) && old[k].Start == end-delta {
				j = k
				break
			}
			if len(made) >= resyncChunks && k > a && k < len(old) {
				// Still out of step: end this chunk where the next old one
				// starts (past the edit, so its text is unchanged).
				last := &made[len(made)-1]
				if old[k].Start+delta > last.Start {
					*last = chunkOf(t, last.Start, old[k].Start+delta)
					j = k
					c.snaps++
					break
				}
			}
		}
		s = end
	}
	c.lastMade = len(made)
	c.replace(t, a, j, made, carry)
}

// replace swaps entries [a, j) for made and shifts those after.
func (c *Colors) replace(t Lines, a, j int, made []Chunk, carry func(int) []Span) {
	delta := t.Lines() - c.total
	news := make([]entry, len(made))
	st := c.host.start()
	if a > 0 {
		st = c.ents[a].state // the text before it is as it was
	}
	for i, ch := range made {
		e := entry{Chunk: ch, hashed: true, state: st}
		if c.host != nil {
			e.Hash ^= st.hash()
			f := &findings{} // read on the way: typing asks for them several times a key
			st = c.host.scan(st, t, ch.Start, ch.End, f)
			e.nested, e.held = f.nested, true
		}
		if spans, ok := c.cache[e.Hash]; ok {
			e.spans, e.fresh = spans, true
		} else {
			e.spans = make([][]Span, ch.End-ch.Start)
			any := false
			for k := ch.Start; k < ch.End; k++ {
				e.spans[k-ch.Start] = carry(k)
				any = any || e.spans[k-ch.Start] != nil
			}
			if !any {
				e.spans = nil
			}
		}
		news[i] = e
	}
	tail := c.ents[j:]
	for i := range tail {
		tail[i].Start += delta
		tail[i].End += delta
	}
	c.ents = slices.Concat(c.ents[:a], news, tail)
	c.total, c.text = t.Lines(), t
	if c.host != nil {
		// An edit that opens or closes a script or a comment changes what
		// the chunks after it start in; the first that starts as before ends
		// that. They keep their old colors until highlighted again.
		for k := a + len(news); k < len(c.ents) && c.ents[k].state != st; k++ {
			e := &c.ents[k]
			e.state, e.hashed, e.fresh, e.nested, e.held = st, false, false, nil, false
			st = c.host.scan(st, t, e.Start, e.End, nil)
			c.restated++
		}
	}
	if len(c.cache) > len(c.ents)+256 { // keep current chunks only
		keep := make(map[uint64][][]Span, len(c.ents))
		for _, e := range c.ents {
			if e.fresh {
				keep[e.Hash] = e.spans
			}
		}
		c.cache = keep
	}
}

// Want returns chunks to highlight, nearest line near first, about budget
// lines in all (at least one chunk), and marks them in flight. Chunks seen
// before are colored from the cache at once instead. For huge files only
// chunks near the view are wanted. Nothing left: nil.
func (c *Colors) Want(near, budget int) []Job {
	if !c.lang {
		return nil
	}
	huge := c.total > hugeLines
	var todo []int
	for k := range c.ents {
		e := &c.ents[k]
		if e.fresh || huge && (e.End <= near-hugeRadius || e.Start > near+hugeRadius) {
			continue
		}
		h := c.hash(k)
		if c.inflight[h] {
			continue
		}
		if spans, ok := c.cache[h]; ok {
			e.spans, e.fresh = spans, true
			continue
		}
		todo = append(todo, k)
	}
	dist := func(k int) int {
		e := c.ents[k]
		switch {
		case near < e.Start:
			return e.Start - near
		case near >= e.End:
			return near - e.End + 1
		}
		return 0
	}
	sort.SliceStable(todo, func(x, y int) bool { return dist(todo[x]) < dist(todo[y]) })
	var jobs []Job
	lines := 0
	for _, k := range todo {
		e := c.ents[k]
		if len(jobs) > 0 && lines+(e.End-e.Start) > budget {
			break
		}
		if c.inflight[e.Hash] { // a duplicate chunk already handed out
			continue
		}
		c.inflight[e.Hash] = true
		jobs = append(jobs, Job{Hash: e.Hash, Lines: linesOf(c, e.Chunk), state: e.state})
		lines += e.End - e.Start
	}
	return jobs
}

// Apply takes the results of jobs (some may be missing: stopped early) and
// colors every chunk they cover.
func (c *Colors) Apply(jobs []Job, results map[uint64][][]Span) {
	for _, j := range jobs {
		delete(c.inflight, j.Hash)
	}
	for h, spans := range results {
		c.cache[h] = spans
	}
	for k := range c.ents {
		e := &c.ents[k]
		if !e.hashed {
			continue // never handed out, so not in results
		}
		if spans, ok := results[e.Hash]; ok {
			e.spans, e.fresh = spans, true
		}
	}
}

// Forget drops colors far from line near in a huge file (they come back
// from highlighting when the view returns).
func (c *Colors) Forget(near int) {
	if c.total <= hugeLines {
		return
	}
	for k := range c.ents {
		e := &c.ents[k]
		if e.End <= near-2*hugeRadius || e.Start > near+2*hugeRadius {
			if e.spans != nil {
				delete(c.cache, e.Hash)
			}
			e.spans, e.fresh = nil, false
		}
	}
}

// RunJobs highlights jobs for path; stop ends early (the missing results
// are wanted again later). Safe on any goroutine.
func RunJobs(path string, jobs []Job, stop func() bool) map[uint64][][]Span {
	lang, ok := Language(path)
	if !ok {
		lang = PlainText
	}
	return RunJobsForLanguage(path, lang, jobs, stop)
}

// RunJobsForLanguage highlights jobs as lang, regardless of path's suffix.
func RunJobsForLanguage(path, lang string, jobs []Job, stop func() bool) map[uint64][][]Span {
	out := make(map[uint64][][]Span, len(jobs))
	for i, j := range jobs {
		if i > 0 && stop != nil && stop() {
			break
		}
		r, ok := highlightFrom(lang, j.Lines, j.state)
		if !ok { // too large to parse: plain, not retried
			r.Lines = make([][]Span, len(j.Lines))
		}
		out[j.Hash] = r.Lines
	}
	return out
}

// LanguageAt is the language at pos: the nested one there in a file that
// holds others (PlainText when it has no grammar), else the file's. It
// reads no more than pos's chunk.
func (c *Colors) LanguageAt(pos buffer.Pos) string {
	n, ok := c.NestedAt(pos)
	switch {
	case !ok:
		return c.language
	case n.Lang == "":
		return PlainText
	}
	return n.Lang
}

// NestedAt is the range in another language around pos, a caret, in a file
// that holds others, as far as it goes in pos's chunk.
func (c *Colors) NestedAt(pos buffer.Pos) (Nested, bool) {
	k := c.find(pos.Line)
	if c.host == nil || k < 0 {
		return Nested{}, false
	}
	e := &c.ents[k]
	if !e.held {
		f := &findings{}
		c.host.scan(e.state, c.text, e.Start, e.End, f)
		e.nested, e.held = f.nested, true
		c.asked++
	}
	n, ok := nestedAt(e.nested, buffer.Pos{Line: pos.Line - e.Start, Col: pos.Col})
	n.Start.Line += e.Start
	n.End.Line += e.Start
	return n, ok
}

// linesOf copies a chunk's lines out of the text as of the last edit.
func linesOf(c *Colors, ch Chunk) []string {
	out := make([]string, 0, ch.End-ch.Start)
	for i := ch.Start; i < ch.End; i++ {
		out = append(out, c.text.Line(i))
	}
	return out
}

func (c *Colors) chunkList() []Chunk {
	out := make([]Chunk, len(c.ents))
	for i := range c.ents {
		c.hash(i)
		out[i] = c.ents[i].Chunk
	}
	return out
}

// held is how many lines currently hold colors.
func (c *Colors) held() int {
	n := 0
	for _, e := range c.ents {
		if e.spans != nil {
			n += e.End - e.Start
		}
	}
	return n
}
