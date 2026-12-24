package app

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/symbols"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// The tests here count what a quiet window does, so that it does not come
// to do more unseen: files looked at, git runs, updates (each one a frame).

// lookCounts are what a window's looks did.
type lookCounts struct {
	files    map[string]int
	statuses int
	updates  int
}

func (c *lookCounts) reset() { c.statuses, c.updates = 0, 0; clear(c.files) }

func (c *lookCounts) all() (n int) {
	for _, k := range c.files {
		n += k
	}
	return n
}

func counting(c *lookCounts) testOption {
	c.files = map[string]int{}
	return func(d *deps) {
		statuses := d.readStatuses
		d.readStatuses = func(ctx context.Context, dir string) (string, map[string]vcs.FileState, error) {
			c.statuses++
			return statuses(ctx, dir)
		}
		d.statFile = func(path string) workspace.FileStamp {
			c.files[filepath.Base(path)]++
			return workspace.StatFile(path)
		}
	}
}

const quietFiles = 50

// quietWindow is a repository of quietFiles sources, one of them (f00.go)
// changed since HEAD, in a window whose looks are counted.
func quietWindow(t *testing.T, options ...testOption) (*flatest.Driver[State], string, *lookCounts) {
	t.Helper()
	files := map[string]string{".gitignore": "made.go\n"}
	for i := range quietFiles {
		files[fmt.Sprintf("f%02d.go", i)] = "package a\n"
	}
	root := commitRepo(t, files, map[string]string{"f00.go": "package a // changed\n", "made.go": "package a\n"})
	c := &lookCounts{}
	a := App(testState(t, root, append(options, counting(c))...))
	a.Tracer = flatte.UpdateTracer(func(string) { c.updates++ })
	d := flatest.Start(a, 120)
	t.Cleanup(d.Close)
	d.Settle()
	for range 3 * wholeLookEvery {
		d.Advance(treeWatchEvery)
	}
	return d, root, c
}

// minute advances the clock as time passes, a second at a time.
func minute(d *flatest.Driver[State]) {
	for range 60 {
		d.Advance(time.Second)
	}
}

func TestAQuietWindowLooksAtFewFiles(t *testing.T) {
	t.Parallel()
	d, _, c := quietWindow(t)
	files := d.State().treeWatch.symbols.files
	c.reset()
	minute(d)
	looks := int(time.Minute / treeWatchEvery)
	if whole := c.files["f01.go"]; whole == 0 || whole > looks/wholeLookEvery {
		t.Errorf("a file as in HEAD was looked at %d times in %d looks", whole, looks)
	}
	if n := c.files["f00.go"]; n != looks {
		t.Errorf("the changed file was looked at %d times in %d looks", n, looks)
	}
	if reflect.ValueOf(files).Pointer() != reflect.ValueOf(d.State().treeWatch.symbols.files).Pointer() {
		t.Error("the project's files were worked out again, on the loop, though nothing changed")
	}
	if c.updates > 200 { // ticks and what they found; each is a frame
		t.Errorf("%d updates in a quiet minute", c.updates)
	}
}

// Behind another app a window does what it does in front a fifth as often,
// and all of it at once when it comes back.
func TestAWindowBehindLooksLessOften(t *testing.T) {
	t.Parallel()
	d, root, c := quietWindow(t)
	c.reset()
	minute(d)
	front := *c
	files := c.all()
	d.Send(flatte.FocusEvent{Focused: false})
	d.Settle()
	c.reset()
	minute(d)
	if c.statuses > int(time.Minute/behindEvery) || c.updates*4 > front.updates || c.all()*2 > files {
		t.Errorf("behind: %d statuses, %d updates, %d files; in front %d, %d, %d", c.statuses, c.updates, c.all(), front.statuses, front.updates, files)
	}

	putFile(t, filepath.Join(root, "f01.go"), "package a\n\nfunc Fresh() {}\n")
	putFile(t, filepath.Join(root, "new.go"), "package a\n")
	d.Send(flatte.FocusEvent{Focused: true})
	d.Settle()
	s := d.State()
	if s.gitStates["f01.go"] != vcs.FileModified || !hasRow(s, "new.go") || !indexed(s, "f01.go", "Fresh") {
		t.Errorf("back in front, it has not caught up: %v, new.go listed %v", s.gitStates, hasRow(s, "new.go"))
	}
	c.reset()
	minute(d)
	if c.statuses != int(time.Minute/gitStatusEvery) {
		t.Errorf("%d statuses in a minute in front again", c.statuses)
	}
}

func indexed(s *State, path, name string) bool {
	return slices.ContainsFunc(s.projectSymbols.files[path].symbols, func(sym symbols.Symbol) bool { return sym.Name == name })
}

// Of several windows only the one with the keyboard looks as often.
func TestOnlyTheKeyWindowLooksOften(t *testing.T) {
	t.Parallel()
	d, sh := launchShell(t, copyFixture(t), stateOff())
	openFolderIn(t, d, copyFixture(t))
	first, second := sh.windows[""], sh.windows[sh.order[1]]
	want := func(when string, a, b bool) {
		t.Helper()
		if first.s.looks.behind != a || second.s.looks.behind != b {
			t.Fatalf("%s: behind %v and %v", when, first.s.looks.behind, second.s.looks.behind)
		}
	}
	want("opened", true, false)
	focusWindow(d, first)
	want("the first focused", false, true)
	d.Send(flatte.FocusEvent{Focused: false})
	want("another app", true, true)
	d.Send(flatte.FocusEvent{Focused: true})
	want("back", false, true)
	d.Send(flatte.WindowEvent{Window: first.id, Kind: flatte.WindowCloseRequest})
	d.Settle()
	if second.s.looks.behind {
		t.Fatal("the window left is behind")
	}
}

// What the looks leave out is still noticed: a first change, one more, one
// git calls clean, one git does not speak of, and the settings that say
// which files count.
func TestRestingFilesAreNotMissed(t *testing.T) {
	t.Parallel()
	d, root, _ := quietWindow(t)
	s := d.State()
	put := func(name, fn string) { putFile(t, filepath.Join(root, name), "package a\n\nfunc "+fn+"() {}\n") }
	within := func(name, fn string, wait time.Duration) {
		t.Helper()
		for at := time.Duration(0); at < wait; at += time.Second {
			d.Advance(time.Second)
		}
		if !indexed(s, name, fn) {
			t.Errorf("%s: %s is not known after %v", name, fn, wait)
		}
	}
	put("f05.go", "First")
	within("f05.go", "First", gitStatusEvery)
	put("f05.go", "Second")
	within("f05.go", "Second", treeWatchEvery)
	put("f06.go", "Committed")
	gitIn(t, root, "add", "f06.go")
	gitIn(t, root, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "f06")
	within("f06.go", "Committed", 2*treeWatchEvery)
	put("made.go", "Ignored")
	within("made.go", "Ignored", wholeLookEvery*treeWatchEvery)

	s.settings.cfg.Files.Hide = []string{"f07.go"}
	s.rebuildTree()
	d.Advance(treeWatchEvery)
	if _, ok := s.projectSymbols.stamps["f07.go"]; ok {
		t.Error("a hidden file is still in the index")
	}
	s.settings.cfg.Files.Hide = nil
	s.rebuildTree()
	d.Advance(treeWatchEvery)
	if _, ok := s.projectSymbols.stamps["f07.go"]; !ok {
		t.Error("a file shown again is not in the index")
	}
}

// Outside a repository nobody else has looked: every look is at every file.
func TestFilesOutsideGitDoNotRest(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	putFile(t, filepath.Join(root, "a.go"), "package a\n")
	c := &lookCounts{}
	d := launch(t, root, counting(c))
	d.Advance(treeWatchEvery)
	c.reset()
	minute(d)
	if n := c.files["a.go"]; n != int(time.Minute/treeWatchEvery) {
		t.Errorf("looked at %d times in a minute", n)
	}
}

// The language servers' files are the index's: one look serves both.
func TestServersAndIndexShareALook(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Watch = []string{"**/*.go"}
	d, root, c := quietWindow(t, withLanguageServer(fake))
	openAll(t, d, "f02.go")
	fake.WaitFor(t, "registered", 1)
	minute(d)
	c.reset()
	minute(d)
	if n := c.files["f01.go"]; n == 0 || n > int(time.Minute/treeWatchEvery)/wholeLookEvery {
		t.Errorf("a file as in HEAD was looked at %d times", n)
	}
	putFile(t, filepath.Join(root, "f03.go"), "package a // told\n")
	for range gitStatusEvery / time.Second {
		d.Advance(time.Second)
	}
	if m := fake.WaitFor(t, "workspace/didChangeWatchedFiles", 1); !strings.Contains(string(m.Params), "f03.go") {
		t.Errorf("the server heard %s", m.Params)
	}
}
