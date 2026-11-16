package syntax

import (
	"math/rand"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type sliceLines []string

func (s sliceLines) Lines() int        { return len(s) }
func (s sliceLines) Line(i int) string { return s[i] }

// runJobs highlights what Want asks for until nothing is left.
func runJobs(t *testing.T, c *Colors, near, budget int) {
	t.Helper()
	for i := 0; ; i++ {
		jobs := c.Want(near, budget)
		if len(jobs) == 0 {
			return
		}
		c.Apply(jobs, RunJobs(c.Path(), jobs, nil))
		if i > 10_000 {
			t.Fatal("jobs never finished")
		}
	}
}

// checkChunks: the chunks tile the text with true hashes, and until an
// edit has had to snap to an old boundary (bounded work) they are exactly
// what chunking the whole text gives.
func checkChunks(t *testing.T, c *Colors, lines []string, when string) []Chunk {
	t.Helper()
	got := c.chunkList()
	at := 0
	for _, ch := range got {
		if ch.Start != at || ch.End <= ch.Start || ch.Hash != chunkOf(sliceLines(lines), ch.Start, ch.End).Hash {
			t.Fatalf("%s: bad chunk %+v after line %d", when, ch, at)
		}
		at = ch.End
	}
	if at != len(lines) {
		t.Fatalf("%s: chunks end at %d of %d", when, at, len(lines))
	}
	if c.snaps == 0 && !reflect.DeepEqual(got, Chunks(lines)) {
		t.Fatalf("%s: chunks differ from chunking the whole text", when)
	}
	return got
}

func checkColors(t *testing.T, c *Colors, lines []string, when string) {
	t.Helper()
	want := checkChunks(t, c, lines, when)
	for _, ch := range want {
		ref, _ := Highlight("x.go", lines[ch.Start:ch.End])
		for i := ch.Start; i < ch.End; i++ {
			if !reflect.DeepEqual(c.Line(i), ref.Lines[i-ch.Start]) {
				t.Fatalf("%s: line %d colors %v, want %v", when, i, c.Line(i), ref.Lines[i-ch.Start])
			}
		}
	}
}

// Re-chunking near each edit gives exactly the chunks of the whole new
// text, and after the jobs run every line has its chunk's colors.
func TestColorsFollowEditsExactly(t *testing.T) {
	r := rand.New(rand.NewSource(13))
	lines := goLines(400) // 3.2k lines: ~25 chunks
	c := NewColors("x.go", sliceLines(lines))
	runJobs(t, c, 0, 1<<30)
	checkColors(t, c, lines, "initial")
	for round := range 400 {
		from := r.Intn(len(lines))
		if r.Intn(2) == 0 { // at, or just before, a chunk boundary
			cs := c.chunkList()
			from = max(cs[r.Intn(len(cs))].Start-r.Intn(2), 0)
		}
		oldEnd := min(from+r.Intn(4), len(lines))
		var repl []string
		switch r.Intn(6) {
		case 4: // paste many functions: the edit spans several chunks
			repl = goLines(20 + r.Intn(60))[2:]
		case 5: // delete a long stretch
			oldEnd = min(from+r.Intn(900), len(lines))
		case 0: // type into a line
			repl = []string{lines[from] + " x"}
			oldEnd = from + 1
		case 1: // delete lines
		case 2: // insert a function (new boundary candidates)
			repl = []string{"", "// added" + strconv.Itoa(round), "func added() {}", ""}
		default: // break a blank line (removes a candidate)
			repl = []string{"x"}
			oldEnd = from + 1
		}
		if len(lines)-(oldEnd-from)+len(repl) == 0 {
			continue
		}
		lines = slices.Concat(lines[:from], repl, lines[oldEnd:])
		c.Edit(sliceLines(lines), from, oldEnd, from+len(repl))
		checkChunks(t, c, lines, "round "+strconv.Itoa(round))
		if c.lastMade > 2*resyncChunks+(len(repl)+oldEnd-from)/chunkMinLines+2 {
			t.Fatalf("round %d: an edit rebuilt %d chunks", round, c.lastMade)
		}
		if round%200 == 199 {
			runJobs(t, c, from, 1<<30)
			checkColors(t, c, lines, "round "+strconv.Itoa(round))
		}
	}
}

// Edited lines show no stale colors; lines around them keep theirs until
// their chunk is highlighted again.
func TestColorsKeepNeighborsWhileStale(t *testing.T) {
	lines := goLines(400)
	c := NewColors("x.go", sliceLines(lines))
	runJobs(t, c, 0, 1<<30)
	before := slices.Clone(lines)
	at := 1603 // inside some function
	lines = slices.Concat(lines[:at], []string{"\tx := 1"}, lines[at:])
	c.Edit(sliceLines(lines), at, at, at+1)
	if c.Line(at) != nil {
		t.Fatalf("the new line has colors before highlighting: %v", c.Line(at))
	}
	ref := NewColors("x.go", sliceLines(before))
	runJobs(t, ref, 0, 1<<30)
	if !reflect.DeepEqual(c.Line(at-1), ref.Line(at-1)) || !reflect.DeepEqual(c.Line(at+1), ref.Line(at)) {
		t.Fatal("neighbors lost their colors while stale")
	}
}

// Small files are one chunk, highlighted exactly as a whole.
func TestColorsSmallFileIsWhole(t *testing.T) {
	lines := goLines(20)
	c := NewColors("x.go", sliceLines(lines))
	runJobs(t, c, 0, 1<<30)
	ref, _ := Highlight("x.go", lines)
	for i := range lines {
		if !reflect.DeepEqual(c.Line(i), ref.Lines[i]) {
			t.Fatalf("line %d", i)
		}
	}
	// Growing past the threshold re-chunks the whole file.
	big := goLines(1200)
	c.Edit(sliceLines(big), 0, len(lines), len(big))
	if !reflect.DeepEqual(c.chunkList(), Chunks(big)) {
		t.Fatal("growing a small file did not chunk it")
	}
}

// For huge files only chunks near the view are wanted, and colors far
// from it are dropped, so memory follows the view, not the file.
func TestColorsAreLazyForHugeFiles(t *testing.T) {
	old := hugeLines
	hugeLines = 5000
	t.Cleanup(func() { hugeLines = old })
	lines := goLines(2500) // 20k lines: "huge" here
	c := NewColors("x.go", sliceLines(lines))
	runJobs(t, c, 10_000, 1<<30)
	for i := range lines {
		near := i >= 10_000-hugeRadius-chunkMaxLines && i < 10_000+hugeRadius+chunkMaxLines
		if !near && c.Line(i) != nil {
			t.Fatalf("line %d colored though far from the view", i)
		}
	}
	if c.Line(10_000) == nil && lines[10_000] != "" && lines[10_000] != "}" {
		t.Fatal("the view was not colored")
	}
	// Moving the view colors there and forgets the old place.
	runJobs(t, c, 1_000, 1<<30)
	c.Forget(1_000)
	if got := c.Line(10_003); got != nil {
		t.Fatalf("old view still holds colors: %v", got)
	}
	if c.held() > 2*(2*hugeRadius+4*chunkMaxLines) {
		t.Fatalf("holding colors for %d lines", c.held())
	}
}

// Want hands out jobs nearest the view first, within the line budget.
func TestColorsWantNearestFirst(t *testing.T) {
	lines := goLines(1200)
	c := NewColors("x.go", sliceLines(lines))
	jobs := c.Want(6000, 1)
	if len(jobs) != 1 {
		t.Fatalf("%d jobs for a 1-line budget", len(jobs))
	}
	var holder Chunk
	for _, ch := range Chunks(lines) {
		if ch.Start <= 6000 && 6000 < ch.End {
			holder = ch
		}
	}
	if jobs[0].Hash != holder.Hash {
		t.Fatal("the first job is not the view's chunk")
	}
	// Asked-for chunks are not handed out twice while in flight.
	if again := c.Want(6000, 1); len(again) == 1 && again[0].Hash == holder.Hash {
		t.Fatal("an in-flight chunk was handed out again")
	}
}

// Whatever the text, an edit rebuilds a bounded number of chunks: here no
// candidate's hash ever picks a boundary (all are the same line), so every
// boundary is a forced, start-dependent one that would otherwise cascade
// to the end of the file.
func TestColorsEditWorkIsBounded(t *testing.T) {
	never := func(format string, mods ...uint64) string { // a line no rule picks
		for i := 0; ; i++ {
			l := strings.ReplaceAll(format, "N", strconv.Itoa(i))
			ok := true
			for _, m := range mods {
				ok = ok && !pick(lineHash(l), m)
			}
			if ok {
				return l
			}
		}
	}
	blank := never("", chunkModulus*8)
	if blank != "" {
		blank = never(strings.Repeat(" ", 1)+"N"[:0], chunkModulus*8)
	}
	decl := never("var xN = 1", chunkModulus, chunkModulus*8)
	body := never("\t// bodyN", chunkModulus*8)
	if pick(lineHash(""), chunkModulus*8) {
		t.Skip("the empty line is picked; the test needs a blank line that is not")
	}
	var lines []string
	for range 20_000 {
		lines = append(lines, "", decl, body)
	}
	c := NewColors("x.go", sliceLines(lines))
	runJobs(t, c, 0, 1<<30)
	// An insertion that pulls a forced boundary back onto an earlier
	// candidate (a chunk ending at its third candidate past the limit)
	// would leave every later forced boundary out of step.
	at := -1
	for _, ch := range c.chunkList() {
		if ch.End-ch.Start == chunkMaxLines+2 {
			at = ch.Start + 10
			break
		}
	}
	if at < 0 {
		t.Fatal("no chunk to edit")
	}
	lines = slices.Concat(lines[:at], []string{never("yN", chunkModulus*8)}, lines[at:])
	before := len(c.ents)
	c.Edit(sliceLines(lines), at, at, at+1)
	if c.lastMade > 2*resyncChunks {
		t.Fatalf("one edit rebuilt %d chunks", c.lastMade)
	}
	if len(c.ents) < before-2*resyncChunks {
		t.Fatalf("chunks %d → %d", before, len(c.ents))
	}
	// Coverage stays exact, and the jobs color every line by its chunk.
	at2 := 0
	for _, ch := range c.chunkList() {
		if ch.Start != at2 || ch.End <= ch.Start {
			t.Fatalf("chunk %+v after %d", ch, at2)
		}
		at2 = ch.End
	}
	if at2 != len(lines) {
		t.Fatalf("chunks end at %d of %d", at2, len(lines))
	}
	runJobs(t, c, at, 1<<30)
	for _, ch := range c.chunkList() {
		ref, _ := Highlight("x.go", lines[ch.Start:ch.End])
		for i := ch.Start; i < ch.End; i++ {
			if !reflect.DeepEqual(c.Line(i), ref.Lines[i-ch.Start]) {
				t.Fatalf("line %d", i)
			}
		}
	}
}

// Boundary picks use well-mixed bits: similar lines (numbered handlers)
// still get picked about 1 in chunkModulus times.
func TestBoundaryPicksAreSpread(t *testing.T) {
	picked := 0
	const n = 8000
	for i := range n {
		if pick(lineHash("// handler"+strconv.Itoa(i)+" answers request "+strconv.Itoa(i)+"."), chunkModulus) {
			picked++
		}
	}
	if want := n / chunkModulus; picked < want*3/4 || picked > want*5/4 {
		t.Fatalf("picked %d of %d, want about %d", picked, n, want)
	}
}
