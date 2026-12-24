package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

func followDisk(t *testing.T) testOption {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	writeSettings(t, path, `{"editor":{"diskChanges":"`+config.DiskChangesFollow+`"}}`)
	return settingsAt(path)
}

func TestFollowTheDisk(t *testing.T) {
	t.Parallel()
	d, s, write, read := onDiskTest(t, followDisk(t))
	var old []string
	for range 120 {
		old = append(old, "line")
	}
	old[40] = "here"
	write(strings.Join(old, "\n") + "\n")
	tick(d)
	if s.currentFile().disk != nil || s.currentFile().doc.Lines() != 120 || s.currentFile().doc.Dirty() {
		t.Fatalf("not followed: %d lines, %+v", s.currentFile().doc.Lines(), s.currentFile().disk)
	}
	if s.notice != "Updated a.txt from disk" {
		t.Fatalf("notice %q", s.notice)
	}
	s.currentFile().doc.SetCursor(at(40, 2), false)
	s.activePane().scroll = 30
	d.Settle()
	// Lines added above, and one changed below: the caret and the view stay
	// on theirs.
	next := append([]string{"new 1", "new 2", "new 3"}, old...)
	next[60] = "changed"
	write(strings.Join(next, "\n") + "\n")
	tick(d)
	if c := s.currentFile().doc.Cursor(); c != at(43, 2) || s.activePane().scroll != 33 {
		t.Fatalf("caret %+v, scroll %d", c, s.activePane().scroll)
	}
	// One undo brings back what it showed, unsaved now, and then it asks.
	d.Send(cmdKey('z'))
	if s.currentFile().doc.Lines() != 120 || s.currentFile().doc.Line(40) != "here" || !s.currentFile().doc.Dirty() {
		t.Fatalf("undo: %d lines", s.currentFile().doc.Lines())
	}
	write("theirs\n")
	tick(d)
	if s.currentFile().disk == nil || s.currentFile().doc.Lines() != 120 || read() != "theirs\n" {
		t.Fatal("unsaved edits did not ask")
	}
	entries, err := s.localStore().History("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	kept := map[string]bool{}
	for _, e := range entries {
		data, _ := s.localStore().Content(e)
		kept[string(data)] = true
	}
	if !kept["one\ntwo\n"] || !kept[strings.Join(old, "\n")+"\n"] {
		t.Fatalf("the local history lacks what was shown: %d versions", len(kept))
	}
}

func TestFollowedFilesAreCounted(t *testing.T) {
	t.Parallel()
	d, s, write, _ := onDiskTest(t, followDisk(t))
	openAll(t, d, "b.txt")
	write("x\n")
	if err := os.WriteFile(filepath.Join(s.root, "b.txt"), []byte("y\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tick(d)
	if s.notice != "Updated 2 files from disk" {
		t.Fatalf("notice %q", s.notice)
	}
	s.notice = "Something else"
	write("z\n")
	tick(d)
	if s.notice != "Something else" || s.files["a.txt"].doc.Line(0) != "z" {
		t.Fatalf("notice %q, text %q", s.notice, s.files["a.txt"].doc.Line(0))
	}
}

// A version that cannot be shown is tried once, then asked about.
func TestFollowingWhatCannotBeShownAsks(t *testing.T) {
	t.Parallel()
	d, s, write, _ := onDiskTest(t, followDisk(t))
	write("a\x00b")
	tick(d)
	tick(d)
	if f := s.currentFile(); f.disk == nil || !f.disk.failed || f.doc.Line(0) != "one" {
		t.Fatalf("disk %+v, text %q", f.disk, f.doc.Line(0))
	}
}

func TestShowAllDiskVersions(t *testing.T) {
	t.Parallel()
	d, s, write, _ := onDiskTest(t)
	other := filepath.Join(s.root, "b.txt")
	write("new a\n")
	tick(d)
	if text := frameText(d.Frame()); strings.Contains(text, "Show All") || !strings.Contains(text, "Older than the file on disk") {
		t.Fatalf("one stale tab:\n%s", text)
	}
	openAll(t, d, "b.txt")
	if err := os.WriteFile(other, []byte("new b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tick(d)
	clickTarget(t, d, idDiskAll)
	d.Settle()
	for path, want := range map[string]string{"a.txt": "new a", "b.txt": "new b"} {
		if f := s.files[path]; f.disk != nil || f.doc.Line(0) != want || f.doc.Dirty() {
			t.Errorf("%s: %q, asked %v", path, f.doc.Line(0), f.disk != nil)
		}
	}
	// One with unsaved edits is left alone.
	typeText(d, "mine ")
	write("newer a\n")
	if err := os.WriteFile(other, []byte("newer b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tick(d)
	if got := s.staleFiles(); len(got) != 1 || got[0].path != "a.txt" {
		t.Fatalf("stale: %d", len(got))
	}
}

// While a tab without edits is older than the disk, its server has the
// disk's text, and what it finds there is not drawn on the tab's lines.
func TestServerGoesByTheDiskWhileATabIsStale(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	root := languageFixture(t)
	d := launch(t, root, withLanguageServer(fake))
	d.Resize(160, 40)
	f := openMain(t, d)
	s := d.State()
	waitFor(t, d, "diagnostics", func(*State) bool { return len(f.diagnostics.items) == 1 })
	was := f.doc.Text().FileString()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("// one\n// two\n"+was), 0o644); err != nil {
		t.Fatal(err)
	}
	tick(d)
	if !f.stale() {
		t.Fatal("not stale")
	}
	change := fake.WaitFor(t, "textDocument/didChange", 1)
	if !strings.Contains(string(change.Params), "// one") {
		t.Fatalf("the server was told %s", change.Params)
	}
	if err := fake.Publish(t.Context(), s.fileURI("main.go"), []protocol.Diagnostic{{
		Range: protocol.Range{Start: protocol.Position{Line: 3}, End: protocol.Position{Line: 3, Character: 3}}, Severity: protocol.DiagnosticSeverityError, Message: protocol.String("on the disk"),
	}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, d, "the disk's problem", func(s *State) bool {
		ps := s.projectProblems()["main.go"]
		return len(ps) == 1 && ps[0].message == "on the disk"
	})
	if len(f.diagnostics.items) != 0 || s.servingService(f) != nil {
		t.Fatalf("the tab has %+v", f.diagnostics.items)
	}
	// Going to it lands on the same code in the older text.
	d.Send(flatte.MenuEvent{ID: mToggleProblems})
	s.problems.sel = s.problemRows()[1].key
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if c := s.currentFile().doc.Cursor(); c.Line != 1 {
		t.Fatalf("the problem on line 4 of the disk went to line %d of the tab", c.Line+1)
	}
	if reason := editStale(f, nil, editBase{}); reason == "" {
		t.Fatal("a server's edit of the disk's text would go into the older one")
	}
	press(t, d, idDiskUse)
	d.Settle()
	waitFor(t, d, "the server's word on the text shown", func(s *State) bool { return !f.stale() && f.diagnostics.answered && s.servingService(f) != nil })

	// Kept instead, the user's version is what the server gets.
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("// three\n"+was), 0o644); err != nil {
		t.Fatal(err)
	}
	tick(d)
	press(t, d, idDiskKeep)
	d.Settle()
	if text, disk := f.serverText(); disk != nil || f.lspDisk != nil || !strings.HasPrefix(text.FileString(), "// one") {
		t.Fatalf("kept, the server has %q", text.FileString()[:20])
	}
}

// With the real gopls: a changed signature on disk makes no false error in
// a file that calls it right.
func TestNoFalseErrorsFromAStaleTab(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls is not installed")
	}
	root := restoreRoot(t, map[string]string{
		"go.mod":     "module shop\n\ngo 1.24\n",
		"cart.go":    "package shop\n\nfunc Total(a int) int { return a }\n",
		"handler.go": "package shop\n\nvar sum = Total(1)\n",
	})
	d := launch(t, root, func(dd *deps) {
		dd.lspServer = builtinLanguageServer
		dd.lspFind = lsp.FindExecutable
	})
	d.Resize(160, 40)
	openAll(t, d, "cart.go")
	s := d.State()
	waitFor(t, d, "gopls", func(s *State) bool { return s.files["cart.go"].diagnostics.answered })
	for name, text := range map[string]string{
		"cart.go":    "package shop\n\nfunc Total(a, b int) int { return a + b }\n",
		"handler.go": "package shop\n\nvar sum = Total(1, 2)\n\nvar broken int = \"\"\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tick(d)
	openAll(t, d, "handler.go")
	waitFor(t, d, "handler.go's problems", func(s *State) bool { return len(s.files["handler.go"].diagnostics.items) > 0 })
	for _, item := range s.files["handler.go"].diagnostics.items {
		if item.line != 4 {
			t.Errorf("false error: %s", item.message)
		}
	}
}

func TestLineHunks(t *testing.T) {
	t.Parallel()
	a := strings.Split("a b c d e f", " ")
	b := strings.Split("x a b C1 C2 d f", " ")
	hs := lineHunks(diff.Lines(a, b))
	for i, want := range []int{1, 2, 3, 5, 6, 6} {
		if got, _ := hs.At(i); got != want {
			t.Errorf("line %d (%s) moved to %d, want %d", i, a[i], got, want)
		}
	}
}

// A line of the disk's text is found in an older tab by what is between the
// changes, not by one block around them all.
func TestALineOfTheDiskInAStaleTab(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": numbered(120, nil)})
	d := launch(t, root)
	d.Resize(160, 40)
	openAll(t, d, "a.txt")
	s := d.State()
	f := s.currentFile().openFile
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("new 1\nnew 2\nnew 3\n"+numbered(120, map[int]string{110: "changed"})), 0o644); err != nil {
		t.Fatal(err)
	}
	tick(d)
	if !f.stale() {
		t.Fatal("not stale")
	}
	for disk, want := range map[int]int{0: 0, 3: 0, 42: 39, 112: 109, 122: 119} {
		if got := f.docLine(disk); got != want {
			t.Errorf("line %d of the disk is line %d of the tab, want %d", disk, got, want)
		}
	}
	// Edited and undone it is stale again, and the lines are the same.
	typeText(d, "x")
	d.Send(cmdKey('z'))
	if got := f.docLine(42); !f.stale() || got != 39 {
		t.Errorf("after an undo: stale %v, line %d", f.stale(), got)
	}
}

// Results kept while the file they are in is stale stand on the disk's
// lines, as those of a new search do, and come back when its text is kept.
func TestSearchResultsOfAStaleTab(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{idDiskUse, idDiskKeep} {
		root := restoreRoot(t, map[string]string{"a.txt": numbered(120, nil)})
		d := launch(t, root)
		d.Resize(160, 40)
		openAll(t, d, "a.txt")
		s := d.State()
		write := func(lines ...string) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(strings.Join(lines, "\n")+"\n"+numbered(120, map[int]string{110: "changed"})), 0o644); err != nil {
				t.Fatal(err)
			}
			tick(d)
		}
		hit := func() int { return s.search.rows[0].hit.Match.From.Line }
		followCases["search results"].tie(s, s.currentFile().openFile, 60)
		for _, more := range [][]string{{"a", "b", "c"}, {"a", "b", "c", "d", "e"}} {
			write(more...)
			d.Send(flatte.LeaveEvent{})
			if hit() != 60+len(more) {
				t.Fatalf("the result is on line %d of the disk, not %d", hit(), 60+len(more))
			}
		}
		s.openHit(s.search.rows[0], flatte.Effects[State]{})
		if c := s.currentFile().doc.Cursor(); c.Line != 60 {
			t.Fatalf("it opened line %d of the tab", c.Line)
		}
		press(t, d, answer)
		d.Settle()
		d.Send(flatte.LeaveEvent{})
		if want := map[string]int{idDiskUse: 65, idDiskKeep: 60}[answer]; hit() != want {
			t.Fatalf("%s: the result is on line %d, not %d", answer, hit(), want)
		}
	}
}

// With the real gopls: what an agent does to files that are not open, a
// changed one, a new one, a deleted one and go.mod, makes no false error in
// the one that is.
func TestNoFalseErrorsAfterClosedFilesChange(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls is not installed")
	}
	root := restoreRoot(t, map[string]string{
		"go.mod":       "module shop\n\ngo 1.20\n",
		"cart.go":      "package shop\n\nfunc Total(a int) int { return a }\n",
		"old.go":       "package shop\n\nfunc Moved() int { return 1 }\n",
		"handler.go":   "package shop\n\nvar sum = Total(1)\n",
		"notes/a.text": "not the server's\n",
	})
	d := launch(t, root, followDisk(t), func(dd *deps) {
		dd.lspServer = builtinLanguageServer
		dd.lspFind = lsp.FindExecutable
	})
	d.Resize(160, 40)
	openAll(t, d, "handler.go")
	s := d.State()
	waitFor(t, d, "gopls", func(s *State) bool { return s.files["handler.go"].diagnostics.answered })
	for range 3 {
		tick(d)
	}
	for name, text := range map[string]string{
		"go.mod":     "module shop\n\ngo 1.24\n",
		"cart.go":    "package shop\n\nfunc Total(a, b int) int { return a + b }\n",
		"new.go":     "package shop\n\nfunc Moved() int { return 2 }\n",
		"handler.go": "package shop\n\nvar sum = Total(1, 2) + Moved()\n\nfunc each() {\n\tfor range 3 {\n\t}\n}\n\nvar broken int = \"\"\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(root, "old.go")); err != nil {
		t.Fatal(err)
	}
	var said []string
	for range 60 {
		tick(d)
		time.Sleep(50 * time.Millisecond) // gopls works in a process of its own
		said = nil
		for _, item := range s.files["handler.go"].diagnostics.items {
			said = append(said, strconv.Itoa(item.line+1)+" "+item.message)
		}
		if len(said) == 1 && strings.HasPrefix(said[0], "10 ") {
			return
		}
	}
	t.Fatalf("handler.go is said to have %q", said)
}
