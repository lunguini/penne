package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/symbols"
	"github.com/lunguini/penne/internal/syntax"
)

// The latency gate (d01): keystroke → frame p99 under 16 ms on a
// 100k-line file. A keystroke here is the whole loop step a host runs:
// Handle, then View and the cell composition of the frame.
const (
	gateLines  = 100_000
	gateBudget = 16 * time.Millisecond
)

// gateDriver opens a generated file of n lines with the cursor in the
// middle, the way a person would be editing it.
func gateDriver(tb testing.TB, n int, graphical bool, options ...testOption) *flatest.Driver[State] {
	tb.Helper()
	root := tb.TempDir()
	src := genLines(n)
	if err := os.WriteFile(filepath.Join(root, "big.go"), []byte(src), 0o644); err != nil {
		tb.Fatal(err)
	}
	d := flatest.StartWith(App(testState(tb, root, options...)), flatest.Options{Width: 160, Height: 50, Graphical: graphical})
	tb.Cleanup(d.Close)
	d.Settle()
	d.Send(cmdKey('p'))
	typeText(d, "big.go")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	s := d.State()
	if !s.currentFile().ready() || s.currentFile().doc.Lines() < n {
		tb.Fatalf("file not open: ready=%v lines=%d err=%v", s.currentFile().ready(), s.currentFile().doc.Lines(), s.currentFile().err)
	}
	s.currentFile().doc.SetCursor(buffer.Pos{Line: n / 2, Col: 1}, false)
	s.ensureVisible()
	d.Send(key(flatte.KeyEnd))
	return d
}

// genLines is exactly n lines of plausible Go (functions with bodies,
// comments, strings), so highlighting has real work.
func genLines(n int) string {
	var b strings.Builder
	b.WriteString("package big\n\nimport (\n\t\"fmt\"\n\t\"strconv\"\n)\n")
	lines := 6
	for i := 0; lines < n; i++ {
		block := []string{
			"",
			"// handler" + strconv.Itoa(i) + " answers request " + strconv.Itoa(i) + ".",
			"func handler" + strconv.Itoa(i) + "(x int) (string, error) {",
			"\tif x > " + strconv.Itoa(i) + " {",
			"\t\treturn \"\", fmt.Errorf(\"too big: %d\", x)",
			"\t}",
			"\treturn strconv.Itoa(x * " + strconv.Itoa(i) + "), nil",
			"}",
		}
		for _, l := range block {
			if lines == n {
				break
			}
			b.WriteString(l)
			b.WriteByte('\n')
			lines++
		}
	}
	return b.String()
}

// keystrokes is a typing session: words, a newline, backspaces, moves.
func keystrokes() []flatte.KeyEvent {
	var ks []flatte.KeyEvent
	for range 4 {
		for _, r := range " // note" {
			ks = append(ks, char(r))
		}
		ks = append(ks, key(flatte.KeyBackspace), key(flatte.KeyBackspace), key(flatte.KeyEnter))
		ks = append(ks, key(flatte.KeyDown), key(flatte.KeyUp), key(flatte.KeyEnd))
		for _, r := range "x := 1" {
			ks = append(ks, char(r))
		}
	}
	return ks
}

type latencies []time.Duration

func (l latencies) pct(p float64) time.Duration {
	s := slices.Clone(l)
	slices.Sort(s)
	return s[min(int(float64(len(s))*p), len(s)-1)]
}

func measure(d *flatest.Driver[State], rounds int) latencies {
	return measureWith(d, rounds, nil)
}

// measureWith is measure with before run ahead of each key.
func measureWith(d *flatest.Driver[State], rounds int, before func()) latencies {
	var out latencies
	for r := range rounds {
		for i, k := range keystrokes() {
			if before != nil {
				before()
			}
			var m0, m1 runtime.MemStats
			if os.Getenv("PENNE_LATENCY_SLOW") != "" {
				runtime.ReadMemStats(&m0)
			}
			t0 := time.Now()
			d.Send(k)
			el := time.Since(t0)
			out = append(out, el)
			if os.Getenv("PENNE_LATENCY_SLOW") != "" && el > gateBudget {
				runtime.ReadMemStats(&m1)
				fmt.Printf("slow key round %d #%d %+v: %v (GCs %d, pause %v)\n", r, i, k, el, m1.NumGC-m0.NumGC, time.Duration(m1.PauseTotalNs-m0.PauseTotalNs))
			}
		}
	}
	return out
}

// TestLatencyGate is the P1 gate. It is timing-sensitive, so it runs only
// when asked: PENNE_LATENCY=1 go test ./internal/app -run LatencyGate -v
// (no -race: the race detector slows everything several times over).
// Kept serial: it measures keystroke latency.
func TestLatencyGate(t *testing.T) {
	if os.Getenv("PENNE_LATENCY") == "" {
		t.Skip("set PENNE_LATENCY=1 to run the latency gate")
	}
	n := gateLines
	if v, err := strconv.Atoi(os.Getenv("PENNE_LATENCY_LINES")); err == nil && v > 0 {
		n = v
	}
	for _, c := range []struct {
		name      string
		graphical bool
		find      bool
		outline   bool // the Outline pane open and every range folded
	}{
		{"terminal", false, false, false},
		{"window-tree", true, false, false},
		{"terminal+find", false, true, false},
		{"window-tree+find", true, true, false},
		{"window-tree+outline+folds", true, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := gateDriver(t, n, c.graphical)
			if c.outline {
				d.Send(flatte.MenuEvent{ID: mToggleOutline})
				d.Settle()
				d.Send(flatte.MenuEvent{ID: mFoldAll})
				f := d.State().currentFile()
				parses := len(f.doc.Text().String()) <= symbols.MaxBytes // a larger file has no outline or folds
				if !d.State().toolOn(toolOutline) || parses && len(f.doc.Folds()) == 0 {
					t.Fatalf("outline hidden=%v folds %d structure loaded=%v ready=%v pending=%v ranges %d syms %d", !d.State().toolOn(toolOutline), len(f.doc.Folds()), f.structure.loaded, f.structure.ready, f.structure.pending, len(f.structure.folds), len(f.structure.symbols))
				}
			}
			if c.find {
				s := d.State()
				d.Send(cmdKey('f'))
				typeText(d, "handler")
				d.Settle()             // the first search of a long file runs off the loop
				s.find.focused = false // keep typing in the code, bar open
				if len(s.find.matches) == 0 {
					t.Fatal("find found nothing")
				}
			}
			measure(d, 1) // warm up
			l := measure(d, 5)
			report(t, n, l)
			if c.find && d.State().find.searching {
				t.Error("editing with the bar open fell back to a full search")
			}
		})
	}
	// Typing with the language server on: gopls when it is installed (the
	// server the app runs), else the fake. Each key hands the server a
	// snapshot; telling it the change, its diagnostics and the semantic
	// tokens after the debounce all land between keys, as they would.
	t.Run("terminal+language-server", func(t *testing.T) {
		server := realLanguageServer
		if _, _, ok := lsp.FindServer("go"); !ok || os.Getenv("PENNE_LATENCY_FAKE_LSP") != "" {
			server = withLanguageServer(lsptest.New())
		}
		d := gateDriver(t, n, false, server)
		waitFor(t, d, "the server's diagnostics", func(s *State) bool { return s.currentFile().lspVersion > 0 && s.currentFile().diagnostics.version > 0 })
		measure(d, 1)
		var l latencies
		for range 5 {
			l = append(l, measure(d, 1)...)
			d.Advance(tokensDelay + 1) // the visible range's tokens are asked for
			d.Settle()
		}
		f := d.State().currentFile()
		t.Logf("synced version %d; %d diagnostics", f.lspVersion, len(f.diagnostics.items))
		report(t, n, l)
	})

	// Typing while the background highlights the whole file (as right after
	// opening it): its allocations and CPU compete with the loop.
	// Typing while Find in Files searches a large tree over and over: its
	// reads and matching compete with the loop, its results stream in.
	t.Run("terminal+find-in-files", func(t *testing.T) {
		d := gateDriver(t, n, false)
		corpus := t.TempDir()
		var files []search.File
		for i := range 400 {
			rel := fmt.Sprintf("pkg%d/file%d.go", i%20, i)
			p := filepath.Join(corpus, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(genLines(500)), 0o644); err != nil {
				t.Fatal(err)
			}
			files = append(files, search.File{Root: rootID, Rel: rel, Path: p})
		}
		stop, done := make(chan struct{}), make(chan struct{})
		searches := 0
		go func() {
			defer close(done)
			for {
				ctx, cancel := context.WithCancel(context.Background())
				go func() { <-stop; cancel() }()
				search.Run(ctx, files, search.Query{Text: "no such text"}, searchLimit, func(search.Batch) {}) // every file read through
				cancel()
				select {
				case <-stop:
					return
				default:
					searches++
				}
			}
		}()
		// The pane is open with its own search running too.
		d.Send(flatte.MenuEvent{ID: mFindInFiles})
		typeText(d, "handler")
		d.Send(key(flatte.KeyEscape))
		measure(d, 1)
		l := measure(d, 5)
		close(stop)
		<-done
		t.Logf("%d background searches of %d files", searches, len(files))
		report(t, n, l)
	})

	t.Run("terminal+background-highlight", func(t *testing.T) {
		d := gateDriver(t, n, false)
		text := d.State().currentFile().doc.Text()
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() { // the whole file, over and over, on its own Colors
			defer close(done)
			for {
				c := syntax.NewColors("big.go", text)
				for near := 0; near < n; near += 1000 {
					select {
					case <-stop:
						return
					default:
					}
					jobs := c.Want(near, passLines)
					c.Apply(jobs, syntax.RunJobs("big.go", jobs, nil))
				}
			}
		}()
		measure(d, 1)
		l := measure(d, 5)
		close(stop)
		<-done
		report(t, n, l)
	})

	// Colors after a keystroke: the background pass that re-highlights the
	// edited chunk (run here on the test goroutine by Settle). Not on the
	// loop, so not gated at 16 ms, but it is how long colors lag typing.
	t.Run("colors-after-key", func(t *testing.T) {
		d := gateDriver(t, n, false)
		// Settle waits for every request, so suggestions are off here: a
		// word's request scans the whole file's words off the loop (200 ms
		// at 20k lines), which is not the colors' lag this measures.
		d.State().settings.cfg.Editor.Suggest = config.SuggestAsked
		d.Settle() // the move to mid-file asked for the chunks there
		if len(d.State().currentFile().colors.Line(n/2+2)) == 0 {
			t.Fatal("the middle of the file has no colors")
		}
		var l latencies
		for _, k := range keystrokes() {
			d.Send(k)
			t0 := time.Now()
			d.Settle()
			l = append(l, time.Since(t0))
		}
		t.Logf("color lag after a key: p50 %v  p99 %v  max %v", l.pct(0.5), l.pct(0.99), l.pct(1))
		if p99 := l.pct(0.99); p99 > 100*time.Millisecond {
			t.Errorf("colors lag %v behind typing", p99)
		}
	})
	t.Run("open", func(t *testing.T) {
		root := t.TempDir()
		src := genLines(n)
		os.WriteFile(filepath.Join(root, "big.go"), []byte(src), 0o644)
		t0 := time.Now()
		l, err := loadFile(context.Background(), root, "big.go", "go", 0)
		first := time.Since(t0)
		if err != nil {
			t.Fatal(err)
		}
		t0 = time.Now()
		passes := 0
		for jobs := l.colors.Want(0, passLines); len(jobs) > 0; jobs = l.colors.Want(0, passLines) {
			l.colors.Apply(jobs, syntax.RunJobs("big.go", jobs, nil))
			passes++
		}
		t.Logf("open: first screen colored in %v; background coloring (%d passes) a further %v", first, passes, time.Since(t0))
		if first > 250*time.Millisecond && n <= 1_000_000 {
			t.Errorf("opening takes %v before the first frame", first)
		}
	})

	// Typing the query re-searches the whole file on every key.
	for _, c := range []struct {
		name  string
		regex bool
	}{{"find-typing", false}, {"find-typing-regex", true}} {
		t.Run(c.name, func(t *testing.T) {
			d := gateDriver(t, n, false)
			d.Send(cmdKey('f'))
			if c.regex {
				d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'r', Mod: flatte.ModAlt | flatte.ModSuper})
			}
			var l latencies
			for range 5 {
				for _, k := range append(keyRunes("handler1"), repeat(key(flatte.KeyBackspace), 8)...) {
					t0 := time.Now()
					d.Send(k)
					l = append(l, time.Since(t0))
				}
			}
			report(t, n, l)
		})
	}
}

func keyRunes(s string) []flatte.KeyEvent {
	var ks []flatte.KeyEvent
	for _, r := range s {
		ks = append(ks, char(r))
	}
	return ks
}

func repeat(k flatte.KeyEvent, n int) []flatte.KeyEvent {
	ks := make([]flatte.KeyEvent, n)
	for i := range ks {
		ks[i] = k
	}
	return ks
}

func report(t *testing.T, n int, l latencies) {
	t.Helper()
	p50, p99, worst := l.pct(0.5), l.pct(0.99), l.pct(1)
	t.Logf("%d lines, %d keys: p50 %v  p99 %v  max %v", n, len(l), p50, p99, worst)
	if p99 > gateBudget {
		t.Errorf("p99 %v over the %v budget", p99, gateBudget)
	}
}

// realLanguageServer runs the language servers the app would.
func realLanguageServer(d *deps) {
	d.lspServer, d.lspFind, d.lspFactory = builtinLanguageServer, lsp.FindExecutable, lsp.StartProcess
}

// markdownGateLines is the live Markdown gate's file: 10k lines.
const markdownGateLines = 10_000

// genMarkdown is exactly n lines of plausible Markdown (headings,
// paragraphs with emphasis and links, task lists, quotes, pictures, fenced
// code), so
// a live parse and drawing have real work.
func genMarkdown(n int) string {
	var b strings.Builder
	b.WriteString("# Big notes\n\n")
	lines := 2
	for i := 0; lines < n; i++ {
		block := []string{
			"## Section " + strconv.Itoa(i),
			"",
			"A paragraph with **bold** and *italic* words, `code`, a [link](https://example.com/" + strconv.Itoa(i) + ") and some ~~struck~~ text.",
			"The second line of prose mentions _emphasis_ again and a bare https://example.com/x address.",
			"",
			"- item one with **bold**",
			"- [ ] a task to do",
			"- [x] a task done",
			"",
			"> A quote with *emphasis* and `code` in it.",
			"",
			"![a picture](pic.png)",
			"",
			"| Name | Value |",
			"| --- | ---: |",
			"| row " + strconv.Itoa(i) + " | **" + strconv.Itoa(i*7) + "** |",
			"",
			"```go",
			"x := " + strconv.Itoa(i) + " // a comment",
			"```",
			"",
		}
		for _, l := range block {
			if lines == n {
				break
			}
			b.WriteString(l)
			b.WriteByte('\n')
			lines++
		}
	}
	return b.String()
}

// gateMarkdownDriver opens a generated Markdown file of n lines live, with
// the cursor in the middle of a paragraph.
func gateMarkdownDriver(tb testing.TB, n int, graphical bool) *flatest.Driver[State] {
	tb.Helper()
	return markdownDriver(tb, genMarkdown(n), graphical)
}

// markdownDriver opens src as big.md live, beside the picture it shows,
// with the cursor in the middle of the file.
func markdownDriver(tb testing.TB, src string, graphical bool) *flatest.Driver[State] {
	tb.Helper()
	root := tb.TempDir()
	if err := os.WriteFile(filepath.Join(root, "big.md"), []byte(src), 0o644); err != nil {
		tb.Fatal(err)
	}
	var pic bytes.Buffer
	if err := pngEncode(&pic, 320, 160); err != nil { // every section shows it
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pic.png"), pic.Bytes(), 0o644); err != nil {
		tb.Fatal(err)
	}
	d := flatest.StartWith(App(testState(tb, root)), flatest.Options{Width: 160, Height: 50, Graphical: graphical})
	tb.Cleanup(d.Close)
	d.Settle()
	d.Send(cmdKey('p'))
	typeText(d, "big.md")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	s := d.State()
	for range 100 { // the off-loop parse of a large file
		if s.currentFile().decoration() != nil {
			break
		}
		d.Settle()
		time.Sleep(5 * time.Millisecond)
	}
	if !s.currentFile().ready() || !s.liveShown() || s.currentFile().decoration() == nil {
		tb.Fatalf("file not open live: ready=%v live=%v lines=%d err=%v", s.currentFile().ready(), s.liveShown(), s.currentFile().doc.Lines(), s.currentFile().err)
	}
	s.currentFile().doc.SetCursor(buffer.Pos{Line: s.currentFile().doc.Lines() / 2, Col: 4}, false)
	s.ensureVisible()
	d.Settle()
	d.Send(key(flatte.KeyEnd))
	return d
}

// TestLatencyGateMarkdown is the gate on a 10k-line Markdown file shown
// live: the decoration parses off the loop on every edit while the loop
// draws decorated lines. Like TestLatencyGate, it runs when asked:
// PENNE_LATENCY=1 go test ./internal/app -run LatencyGateMarkdown -v
func TestLatencyGateMarkdown(t *testing.T) {
	if os.Getenv("PENNE_LATENCY") == "" {
		t.Skip("set PENNE_LATENCY=1 to run the latency gate")
	}
	n := markdownGateLines
	if v, err := strconv.Atoi(os.Getenv("PENNE_LATENCY_LINES")); err == nil && v > 0 {
		n = v
	}
	for _, c := range []struct {
		name      string
		graphical bool
	}{
		{"terminal", false},
		{"window-tree", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := gateMarkdownDriver(t, n, c.graphical)
			var window func()
			if c.graphical {
				// A cell driver has no points: give the app a window's line
				// and body, as its layout would, so headings are tall and
				// pictures load, lay out and count in scrolling.
				s := d.State()
				body := s.editorBody
				window = func() {
					s.line = 17
					if s.pointRects == nil {
						s.pointRects = map[string]layout.PointRect{}
					}
					s.pointRects[idEditorBody] = layout.PointRect{W: float64(body.W) * 7, H: float64(body.H) * 17}
				}
				window()
				d.Settle()
			}
			measureWith(d, 1, window) // warm up
			l := measureWith(d, 5, window)
			report(t, n, l)
			if f := d.State().currentFile().openFile; f.decoration() == nil {
				t.Error("the decoration did not keep up with the edits")
			}
			if c.graphical && len(d.State().mdImages) == 0 {
				t.Error("a window loaded no pictures")
			}
		})
	}
}
