package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/perf"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/testwait"
	"github.com/lunguini/penne/internal/workspace"
)

// The performance budgets: what Penne takes to start, to open a large
// project or file, to type in a busy window, and to find in files, held to
// numbers measured on the reference Mac (the median of five runs) with
// room above them. They run when asked (make perf, or PENNE_PERF=1 go test
// ./internal/app -run Perf -v), never under -short or -race, one at a time:
// they time real work. Every case logs a PERF line with its median, its
// budget and its samples; when the code gets honestly slower or faster,
// move the budget with it and the table in the status tracker.
//
// Everything runs in process, through the same flatest driver the other
// tests use: Init and the first frame as a host runs them, async work
// landing in Settle. Terminals, language servers, git and settings are the
// test doubles of testState; the files and folders are real.
const (
	// A project of everyday size: cold start.
	midFiles = 2_000
	// A large one for its size: idle memory.
	memFiles = 10_000
	// The large repository of the open, scan and find budgets.
	bigFiles = 100_000
	// The file the typing budget edits, and the one the open budget reads.
	typingLines = 20_000
	hugeLines   = 200_000
)

// budgets, per case: the number to stay under, about twice the median
// measured on the reference Mac (an M-series, with other work running), more
// where a case is quick enough for noise to matter. Measured medians sit in
// the status tracker beside them; PENNE_PERF_SCALE stretches them for a
// slower machine (the CI job).
const (
	budgetColdProjectFrame = 20 * time.Millisecond
	budgetColdProjectReady = 1200 * time.Millisecond
	budgetColdFileFrame    = 10 * time.Millisecond
	budgetColdFileShown    = 40 * time.Millisecond
	budgetBigTree          = 300 * time.Millisecond
	budgetBigFrame         = 30 * time.Millisecond
	budgetBigSettled       = 7 * time.Second
	budgetHugeShown        = 100 * time.Millisecond
	budgetHugeOpen         = 40 * time.Millisecond
	budgetHugeFrame        = 30 * time.Millisecond
	budgetHugeScroll       = 20 * time.Millisecond
	budgetFullShown        = 6 * time.Second
	budgetFullOpen         = 80 * time.Millisecond
	budgetFullFrame        = 50 * time.Millisecond
	budgetFullScroll       = 20 * time.Millisecond
	budgetTypingP99        = 14 * time.Millisecond
	budgetTypingEnter      = gateBudget
	budgetFindFirst        = 150 * time.Millisecond
	budgetReviewFrame      = 16 * time.Millisecond
	budgetReviewScroll     = 20 * time.Millisecond // the slowest of ten
	budgetIdleHeap         = 32 << 20
)

// perfDriver starts the app on a path (as Penne's launch does: a folder is
// a project, a file the light editor) and returns the time the first frame
// took.
func perfDriver(t *testing.T, path string, options ...testOption) (*flatest.Driver[State], time.Duration) {
	t.Helper()
	s := testStateAt(t, path, options...)
	t0 := time.Now()
	d := flatest.StartWith(App(s), flatest.Options{Width: 160, Height: 50, Graphical: true})
	first := time.Since(t0)
	t.Cleanup(d.Close)
	return d, first
}

// TestPerfColdStart is the time to the first frame and to a settled window,
// for a project and for a single file opened on its own.
func TestPerfColdStart(t *testing.T) {
	perf.Require(t)
	root := perf.Project(t, midFiles)
	file := filepath.Join(root, "pkg000", "sub0", "file00000.go")

	var frames, readies []time.Duration
	for range perf.Rounds() {
		d, first := perfDriver(t, root)
		frames = append(frames, first)
		t0 := time.Now()
		d.Settle()
		readies = append(readies, first+time.Since(t0))
		if !d.State().scanned() {
			t.Fatal("the project did not scan")
		}
		d.Close()
	}
	perf.Within(t, "cold start, project: first frame", perf.Median(frames), budgetColdProjectFrame, frames)
	perf.Within(t, "cold start, project: settled", perf.Median(readies), budgetColdProjectReady, readies)

	frames, readies = nil, nil
	for range perf.Rounds() {
		d, first := perfDriver(t, file)
		frames = append(frames, first)
		t0 := time.Now()
		d.Settle()
		readies = append(readies, first+time.Since(t0))
		if f := d.State().currentFile(); f == nil || !f.ready() {
			t.Fatal("the file did not open")
		}
		d.Close()
	}
	perf.Within(t, "cold start, file: first frame", perf.Median(frames), budgetColdFileFrame, frames)
	perf.Within(t, "cold start, file: shown", perf.Median(readies), budgetColdFileShown, readies)
}

// TestPerfIdleMemory is the heap a window holds once a mid-size project is
// open and quiet: the live heap after a collection, less what the process
// held before the window existed.
func TestPerfIdleMemory(t *testing.T) {
	perf.Require(t)
	root := perf.Project(t, memFiles)
	var held []uint64
	for range perf.Rounds() {
		before := heapInUse()
		d, _ := perfDriver(t, root)
		d.Settle()
		for _, name := range []string{"file00000.go", "file00001.go", "file00100.go"} {
			d.Send(cmdKey('p'))
			typeText(d, name)
			d.Send(key(flatte.KeyEnter))
			d.Settle()
		}
		if len(d.State().files) < 3 {
			t.Fatalf("only %d files open", len(d.State().files))
		}
		after := heapInUse()
		runtime.KeepAlive(d)
		d.Close()
		held = append(held, after-min(after, before))
	}
	perf.WithinBytes(t, fmt.Sprintf("idle heap, %d-file project", memFiles), perf.MedianBytes(held), budgetIdleHeap, held)
}

// heapInUse is the heap in use after the collector has run twice (the
// second frees what the first's finalizers released).
func heapInUse() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapInuse
}

// TestPerfBigRepo is opening a 100k-file repository: the scan and the frame
// the tree is first drawn in, then everything the open starts in the
// background (the symbol index reads each file) to the end. The scan stops
// at workspace.DefaultBudget, leaving the rest unread, and the file index
// lists every file in the background; that budget is what bounds all of
// it.
func TestPerfBigRepo(t *testing.T) {
	perf.Require(t)
	root := perf.Project(t, bigFiles)
	var trees, frames, settled []time.Duration
	for range perf.Rounds() {
		d, first := perfDriver(t, root)
		t0 := time.Now()
		tree, err := workspace.Scan(root, 0)
		if err != nil || !hasUnread(tree.Root) {
			t.Fatalf("scan: unread %v, %v", hasUnread(tree.Root), err)
		}
		d.State().applyScan(tree, nil) // the update the scan sends, as the loop applies it
		if !strings.Contains(frameText(d.Frame()), "pkg000") {
			t.Fatal("the tree is not drawn")
		}
		trees = append(trees, first+time.Since(t0))
		t0 = time.Now()
		d.Resize(161, 50) // a frame the tree is laid out and drawn again in
		frames = append(frames, time.Since(t0))
		d.Close()

		d, first = perfDriver(t, root)
		t0 = time.Now()
		d.Settle()
		settled = append(settled, first+time.Since(t0))
		if !d.State().scanned() {
			t.Fatal("the repository did not scan")
		}
		d.Close()
	}
	perf.Within(t, "100k-file repo: scan to tree frame", perf.Median(trees), budgetBigTree, trees)
	perf.Within(t, "100k-file repo: a tree frame", perf.Median(frames), budgetBigFrame, frames)
	perf.Within(t, "100k-file repo: background work done", perf.Median(settled), budgetBigSettled, settled)
}

// TestPerfHugeFile is a 200k-line file (past the limit of large-file mode,
// so it opens plain) and the largest file below that limit (every feature
// on): launching on it, opening it, its first frame, and the frames of
// scrolls.
func TestPerfHugeFile(t *testing.T) {
	perf.Require(t)
	for _, c := range []struct {
		name    string
		lines   int
		budgets [4]time.Duration // launch to settled, open, first frame, a scroll
	}{
		{"200k-line file", hugeLines, [4]time.Duration{budgetHugeShown, budgetHugeOpen, budgetHugeFrame, budgetHugeScroll}},
		{"largest full-featured file", largeLines - 1, [4]time.Duration{budgetFullShown, budgetFullOpen, budgetFullFrame, budgetFullScroll}},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "huge.go")
			if err := os.WriteFile(path, []byte(genLines(c.lines)), 0o644); err != nil {
				t.Fatal(err)
			}
			var opens, firsts, scrolls, shown []time.Duration
			for range perf.Rounds() {
				d, launched := perfDriver(t, path) // as Penne starts on it: the load off the loop, the coloring after it
				t0 := time.Now()
				d.Settle()
				shown = append(shown, launched+time.Since(t0))
				d.Close()

				t0 = time.Now()
				s := NewLightLoaded(path) // the file read and its first screen colored
				opens = append(opens, time.Since(t0))
				applyTestDeps(t, s)
				t0 = time.Now()
				d = flatest.StartWith(App(s), flatest.Options{Width: 160, Height: 50, Graphical: true})
				firsts = append(firsts, time.Since(t0))
				if f := d.State().currentFile(); f == nil || f.doc.Lines() < c.lines {
					t.Fatal("the file is not open")
				}
				var worst time.Duration
				for range 10 {
					t0 = time.Now()
					d.Send(key(flatte.KeyPageDown))
					worst = max(worst, time.Since(t0))
				}
				scrolls = append(scrolls, worst)
				d.Close()
			}
			perf.Within(t, c.name+": launch to settled", perf.Median(shown), c.budgets[0], shown)
			perf.Within(t, c.name+": open", perf.Median(opens), c.budgets[1], opens)
			perf.Within(t, c.name+": first frame", perf.Median(firsts), c.budgets[2], firsts)
			perf.Within(t, c.name+": slowest of 10 scrolls", perf.Median(scrolls), c.budgets[3], scrolls)
		})
	}
}

// TestPerfTypingUnderLoad is a keystroke's Handle and View in a 20k-line Go
// file with a language server (the fake, over pipes) and a terminal in the
// panel printing a screenful of output ahead of every key, as a build does:
// the key is timed together with the chunk of output it queues behind. The
// number held to the budget is the p99 of the session, as the latency gate's.
func TestPerfTypingUnderLoad(t *testing.T) {
	perf.Require(t)
	d := gateDriver(t, typingLines, true, withLanguageServer(lsptest.New()))
	waitFor(t, d, "the server's diagnostics", func(s *State) bool {
		return s.currentFile().lspVersion > 0 && s.currentFile().diagnostics.version > 0
	})
	tm, _ := withTerminal(t, d)
	d.State().activatePane(0)
	d.State().focus.Select(int(PaneEditor)) // typing, with the terminal showing
	d.Settle()
	var chunk strings.Builder
	for i := range 24 {
		fmt.Fprintf(&chunk, "\x1b[32mok\x1b[0m   example.test/pkg%03d  %d.%03ds\r\n", i, i, i*7%1000)
	}
	out := []byte(chunk.String())
	before := d.State().currentFile().doc.Text().String()
	var plain, enters []time.Duration // per round: the p99 of the keys but Enter, the slowest Enter
	var all latencies
	measureWith(d, 1, func() { tm.feed(out) }) // warm up
	for range perf.Rounds() {
		var round, newlines latencies
		for _, k := range keystrokes() {
			t0 := time.Now()
			tm.feed(out)
			d.Send(k)
			el := time.Since(t0)
			if k.Key == flatte.KeyEnter {
				newlines = append(newlines, el)
			} else {
				round = append(round, el)
			}
		}
		d.Advance(tokensDelay + 1)
		plain = append(plain, round.pct(0.99))
		enters = append(enters, newlines.pct(1))
		all = append(all, round...)
	}
	if d.State().currentFile().doc.Text().String() == before {
		t.Fatal("the keys did not reach the editor")
	}
	t.Logf("%d keys but Enter: p50 %v  p99 %v  max %v", len(all), all.pct(0.5), all.pct(0.99), all.pct(1))
	perf.Within(t, "typing under load: p99, all but Enter", perf.Median(plain), budgetTypingP99, plain)
	perf.Within(t, "typing under load: slowest Enter", perf.Median(enters), budgetTypingEnter, enters)
}

// TestPerfFindInFiles is Find in Files over the 100k-file repository: from
// the query to the first batch of results (the search's file list, then the
// reads until the first batch is sent).
func TestPerfFindInFiles(t *testing.T) {
	perf.Require(t)
	root := perf.Project(t, bigFiles)
	d, _ := perfDriver(t, root)
	d.Settle()
	s := d.State()
	var firsts []time.Duration
	for range perf.Rounds() {
		ctx, stop := context.WithCancel(t.Context())
		t0 := time.Now()
		files := s.searchFiles()
		var first time.Duration
		search.Run(ctx, files, search.Query{Text: "perfneedle"}, s.deps.searchLimit, func(b search.Batch) {
			if first == 0 && len(b.Results) > 0 {
				first = time.Since(t0)
				stop() // the rest would only add time
			}
		})
		stop()
		if first == 0 {
			t.Fatalf("no results among %d files", len(files))
		}
		firsts = append(firsts, first)
	}
	perf.Within(t, "find in files, 100k-file repo: first results", perf.Median(firsts), budgetFindFirst, firsts)
}

// reviewLoop is a host's loop for a review: work runs in its own
// goroutines, so what is timed is the loop alone, each turn with its frame.
type reviewLoop struct {
	t       *testing.T
	s       *State
	session *flatte.Session
}

// turn is one pass of the loop: the events or the updates that wait, then
// a frame.
func (l *reviewLoop) turn(updates bool, events ...flatte.Event) time.Duration {
	t0 := time.Now()
	l.session.Step(flatte.StepInput{Events: events, UpdatesPending: updates, FrameDue: true, RenderContext: flatte.RenderContext{Width: 160, Height: 50, Graphical: true}})
	return time.Since(t0)
}

// until turns the loop as updates arrive, until cond, and returns its
// slowest turn.
func (l *reviewLoop) until(what string, cond func(*State) bool) time.Duration {
	l.t.Helper()
	var worst time.Duration
	for !cond(l.s) {
		testwait.Recv(l.t, l.session.Updates(), what)
		worst = max(worst, l.turn(true))
	}
	return worst
}

// Reviewing a session's 100 files with 20k changed lines: a frame of its
// page, a scroll step, and going to the next unreviewed
// change in another file (every turn of the loop until it is picked).
func TestPerfReview(t *testing.T) {
	perf.Require(t)
	files, edits := map[string]string{}, map[string]string{}
	for f := range 100 {
		var a, b strings.Builder
		a.WriteString("package big\n")
		b.WriteString("package big\n")
		for fn := range 50 { // two changed lines in each
			fmt.Fprintf(&a, "\nfunc f%dx%d(n int) int {\n\ttotal := n\n\ttotal += %d\n\ttotal *= %d\n\treturn total\n}\n", f, fn, fn, fn+1)
			fmt.Fprintf(&b, "\nfunc f%dx%d(n int) int {\n\ttotal := n\n\ttotal += %d\n\ttotal *= %d\n\treturn total\n}\n", f, fn, fn+1000, fn+1001)
		}
		name := fmt.Sprintf("pkg/file%03d.go", f)
		files[name], edits[name] = a.String(), b.String()
	}
	root := gitWorkspace(t, files, edits)
	s := testState(t, root)
	sess := &agent.Session{ID: "a", State: agent.Working, Reported: true, Cwd: root}
	for f := range 100 {
		sess.Files = append(sess.Files, filepath.Join(root, fmt.Sprintf("pkg/file%03d.go", f)))
	}
	l := &reviewLoop{t: t, s: s, session: flatte.NewSession(t.Context(), App(s))}
	l.session.UseHostServices(flatte.HostServices{CellSurface: true})
	start := flatte.ResizeEvent{Width: 160, Height: 50}
	l.session.Step(flatte.StepInput{Start: &start, UpdatesPending: true})
	l.until("the project", func(s *State) bool { return s.scanned() })
	s.agents.sessions["a"] = sess
	l.turn(false, flatte.MenuEvent{ID: actReviewAgent + actSep + "a\x00" + root})
	read := func(s *State) bool {
		cl := s.shownChanges()
		return cl != nil && len(cl.reviews) == 100 && !cl.symbolsReading
	}
	l.until("the review", read)
	cl := s.shownChanges()
	added := 0
	for _, r := range cl.rows {
		added += r.Added + r.Deleted
	}
	if added != 20_000 || s.reviewLeft(cl) != "5000 changes left" {
		t.Fatalf("%d changed lines, %s", added, s.reviewLeft(cl))
	}

	var frames, scrolls, hops, sames []time.Duration
	r := s.rects[idChangesView]
	for range perf.Rounds() {
		frames = append(frames, l.turn(false))
		var worst time.Duration
		for range 10 {
			worst = max(worst, l.turn(false, flatte.MouseEvent{X: r.X + 5, Y: r.Y + 5, Button: flatte.MouseWheelDown, Action: flatte.MousePress}))
		}
		scrolls = append(scrolls, worst)
	}
	next := flatte.MenuEvent{ID: mNextUnreviewed}
	landed := func(s *State) bool {
		dv := s.shownDiff()
		return dv != nil && dv.computed && dv.next == nil && dv.pickCount() > 0
	}
	l.turn(false, next)
	l.until("the first change", landed)
	for range perf.Rounds() {
		sames = append(sames, l.turn(false, next))
		dv := s.shownDiff()
		s.acceptChanges(dv, true) // the rest of the file, so the next one is in another
		worst := l.turn(false, next)
		worst = max(worst, l.until("the next file", func(s *State) bool { return s.shownDiff() != dv && landed(s) }))
		hops = append(hops, worst)
	}
	perf.Within(t, "review, 100 files and 20k changed lines: a frame of the page", perf.Median(frames), budgetReviewFrame, frames)
	perf.Within(t, "review: slowest of 10 scroll steps", perf.Median(scrolls), budgetReviewScroll, scrolls)
	perf.Within(t, "review: next change in the file", perf.Median(sames), gateBudget, sames)
	perf.Within(t, "review: next change in another file, slowest turn", perf.Median(hops), gateBudget, hops)
}

// Reviewing a branch of 500 files and 200 commits: a frame of its page with
// every commit listed, a scroll step, and choosing a commit.
func TestPerfBranchReview(t *testing.T) {
	perf.Require(t)
	root := bigBranch(t)
	l := &reviewLoop{t: t, s: testState(t, root)}
	s := l.s
	l.session = flatte.NewSession(t.Context(), App(s))
	l.session.UseHostServices(flatte.HostServices{CellSurface: true})
	start := flatte.ResizeEvent{Width: 160, Height: 50}
	l.session.Step(flatte.StepInput{Start: &start, UpdatesPending: true})
	l.until("the branches", func(s *State) bool { return s.scanned() && s.branches.tree != nil })
	l.turn(false, flatte.MenuEvent{ID: actBranchReview + actSep + "refs/heads/topic"})
	l.until("the branch", func(s *State) bool {
		cl := s.shownChanges()
		return cl != nil && len(cl.reviews) == 500 && !cl.symbolsReading && cl.branch.standing != nil
	})
	cl := s.shownChanges()
	cl.brief.open = map[string]bool{idBriefCommits: true}
	l.turn(false)
	var frames, scrolls, picks []time.Duration
	r := s.rects[idChangesView]
	for i := range perf.Rounds() {
		frames = append(frames, l.turn(false))
		var worst time.Duration
		for range 10 {
			worst = max(worst, l.turn(false, flatte.MouseEvent{X: r.X + 5, Y: r.Y + 5, Button: flatte.MouseWheelDown, Action: flatte.MousePress}))
		}
		scrolls = append(scrolls, worst)
		s.narrowReview(cl, cl.branch.got.Commits[i].Hash)
		picks = append(picks, l.turn(false))
	}
	perf.Within(t, "branch review, 500 files and 200 commits: a frame of the page", perf.Median(frames), budgetReviewFrame, frames)
	perf.Within(t, "branch review: slowest of 10 scroll steps", perf.Median(scrolls), budgetReviewScroll, scrolls)
	perf.Within(t, "branch review: a commit chosen", perf.Median(picks), budgetReviewFrame, picks)
}

// TestPerfTypingWithChangeMarks is a keystroke's Handle and View in a
// 20k-line file with 500 changes since HEAD marked in the gutter: the marks
// move with every key, and the comparison after each pause runs off the
// loop, with only its result timed.
func TestPerfTypingWithChangeMarks(t *testing.T) {
	perf.Require(t)
	was := strings.Split(genLines(typingLines), "\n")
	now := slices.Clone(was)
	for i := 10; i < len(now); i += typingLines / 500 {
		now[i] += " // changed"
	}
	root := commitRepo(t, map[string]string{"big.go": strings.Join(was, "\n")}, map[string]string{"big.go": strings.Join(now, "\n")})
	d := flatest.StartWith(App(testState(t, root)), flatest.Options{Width: 160, Height: 50, Graphical: true})
	t.Cleanup(d.Close)
	d.Settle()
	f := openMarked(t, d, "big.go")
	if len(f.marks.changes) < 500 {
		t.Fatalf("%d changes", len(f.marks.changes))
	}
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: typingLines / 2, Col: 1}, false)
	d.State().ensureVisible()
	d.Send(key(flatte.KeyEnd))
	measure(d, 1) // warm up
	var rounds []time.Duration
	for range perf.Rounds() {
		var round latencies
		for _, k := range keystrokes() {
			if k.Key == flatte.KeyEnter {
				d.Send(k) // budgetTypingEnter is its own
				continue
			}
			t0 := time.Now()
			d.Send(k)
			round = append(round, time.Since(t0))
		}
		rounds = append(rounds, round.pct(0.99))
		d.Advance(changePause + 1)
		d.Settle()
		if f.marks.wait.waiting() || f.marks.version != f.doc.Version() {
			t.Fatal("no comparison after the pause")
		}
	}
	perf.Within(t, "typing with 500 changes marked: p99, all but Enter", perf.Median(rounds), budgetTypingP99, rounds)
}
