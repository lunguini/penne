package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

func quickPaths(s *State) []string {
	var out []string
	for _, h := range s.quick.hits {
		out = append(out, h.path)
	}
	return out
}

func started(t *testing.T) *flatest.Driver[State] {
	t.Helper()
	d := flatest.Start(App(New(fixture)), 120)
	t.Cleanup(d.Close)
	d.Settle()
	return d
}

func TestQuickOpenFindsAndOpensAFile(t *testing.T) {
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p'))
	if !s.quick.open {
		t.Fatal("⌘P did not open the finder")
	}
	// Empty query: every known file, ignored ones last.
	got := quickPaths(s)
	if len(got) != 6 || got[len(got)-1] != "logo.bin" || !s.quick.hits[len(got)-1].ignored {
		t.Fatalf("empty query lists %v", got)
	}
	if !strings.Contains(frameText(d.Frame()), "Go to file") {
		t.Fatalf("panel not drawn:\n%s", frameText(d.Frame()))
	}
	typeText(d, "mgo")
	d.Settle()
	if got := quickPaths(s); len(got) == 0 || got[0] != "cmd/demo/main.go" {
		t.Fatalf("mgo → %v", got)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.quick.open || s.file.path != "cmd/demo/main.go" || !s.file.ready() || s.focused() != PaneEditor {
		t.Fatalf("enter: open=%v file=%q focus=%v", s.quick.open, s.file.path, s.focused())
	}
	if s.tree.CursorID() != "cmd/demo/main.go" {
		t.Fatalf("tree cursor = %q, want the opened file revealed", s.tree.CursorID())
	}
}

func TestQuickOpenEnterBeforeRankingLandsUsesTheTypedQuery(t *testing.T) {
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "notes")
	d.Send(key(flatte.KeyEnter)) // no Settle: the background rank has not landed
	d.Settle()
	if s.file.path != "docs/notes.md" {
		t.Fatalf("opened %q", s.file.path)
	}
}

func TestQuickOpenChoosesTheFileInTheSelectedRow(t *testing.T) {
	root := restoreRoot(t, nil)
	projects := t.TempDir()
	d := launch(t, root)
	var files []string
	for _, name := range []string{"one", "two"} {
		project := filepath.Join(projects, name, "parent", "project")
		if err := os.MkdirAll(project, 0o755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(realPath(project), "README.md")
		if err := os.WriteFile(path, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, path)
		d.Send(flatte.MenuEvent{ID: mAddFolder})
		d.Answer(flatte.DialogResult{Paths: []string{project}})
		d.Settle()
	}

	for _, want := range files {
		d.Send(cmdKey('p'))
		if got := strings.Count(frameText(d.Frame()), "project · parent: README.md"); got != 2 {
			t.Fatalf("want two identical labels, got %d:\n%s", got, frameText(d.Frame()))
		}
		d.Send(key(flatte.KeyEnter))
		d.Settle()
		if got := d.State().file.path; got != want {
			t.Fatalf("opened %q, want %q", got, want)
		}
	}
}

func TestQuickOpenRecentFirstAndPreviousFileOnEnter(t *testing.T) {
	d, _ := editing(t, "README.md")
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "long")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.file.path != "long.txt" {
		t.Fatalf("opened %q", s.file.path)
	}
	// Recent files lead, most recent first; Enter goes back to the previous one.
	d.Send(cmdKey('p'))
	if got := quickPaths(s); got[0] != "long.txt" || got[1] != "README.md" || s.quick.cursor != 1 {
		t.Fatalf("recent order %v, cursor %d", got[:2], s.quick.cursor)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.file.path != "README.md" {
		t.Fatalf("enter on empty query opened %q", s.file.path)
	}
	// Edits survive the round trip (open files are kept).
	if s.file.doc.Dirty() {
		t.Fatal("unexpected dirty file")
	}
}

func TestQuickOpenKeysAndMouse(t *testing.T) {
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p'))
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyUp))
	if s.quick.cursor != 1 {
		t.Fatalf("cursor = %d", s.quick.cursor)
	}
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyUp)) // clamps at the top
	if s.quick.cursor != 0 {
		t.Fatalf("cursor = %d", s.quick.cursor)
	}
	d.Send(cmdKey('p')) // ⌘P again steps down
	if s.quick.cursor != 1 {
		t.Fatalf("⌘P again: cursor = %d", s.quick.cursor)
	}
	d.Send(flatte.PasteEvent{Text: "READ\nME"})
	d.Settle()
	if s.quick.query.Value != "README" || quickPaths(s)[0] != "README.md" {
		t.Fatalf("paste: %q → %v", s.quick.query.Value, quickPaths(s))
	}
	// Typing never reaches the editor or the tree while the finder is open.
	typeText(d, "zzzz")
	d.Settle()
	if len(s.quick.hits) != 0 || !strings.Contains(frameText(d.Frame()), "No matching files") {
		t.Fatalf("no-match state: %v\n%s", quickPaths(s), frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEnter)) // nothing to open: stays open
	if !s.quick.open {
		t.Fatal("enter with no hits closed the finder")
	}
	d.Send(key(flatte.KeyEscape))
	if s.quick.open {
		t.Fatal("esc did not close")
	}
	// A click on a row opens it; a click outside closes.
	d.Send(cmdKey('p'))
	x, y := textAt(t, d, "main.go  cmd")
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if s.quick.open || s.file.path != "cmd/demo/main.go" {
		t.Fatalf("row click: open=%v file=%q", s.quick.open, s.file.path)
	}
	d.Send(cmdKey('p'))
	x, y = textAt(t, d, "FILES")
	d.Send(flatte.MouseEvent{X: x, Y: y + 2, Button: flatte.MouseLeft, Action: flatte.MousePress})
	if s.quick.open {
		t.Fatal("outside click did not close")
	}
}

func TestQuickOpenScrollsWithTheCursor(t *testing.T) {
	q := quickOpen{}
	for range 30 {
		q.hits = append(q.hits, quickHit{})
	}
	q.move(quickRows) // to row 12: just past the window
	if q.cursor != quickRows || q.top != 1 {
		t.Fatalf("cursor %d top %d", q.cursor, q.top)
	}
	q.move(100)
	if q.cursor != 29 || q.top != 30-quickRows {
		t.Fatalf("end: cursor %d top %d", q.cursor, q.top)
	}
	q.move(-100)
	if q.cursor != 0 || q.top != 0 {
		t.Fatalf("start: cursor %d top %d", q.cursor, q.top)
	}
}

func TestHighlightRuns(t *testing.T) {
	st, hl := body, strong
	runs := highlightRuns("main.go", 9, []int{1, 9, 10, 14}, st, hl) // path "cmd/demo/main.go"
	var b strings.Builder
	for _, r := range runs {
		if r.Style.Bold {
			b.WriteString("[" + r.Text + "]")
		} else {
			b.WriteString(r.Text)
		}
	}
	if got := b.String(); got != "[ma]in.[g]o" {
		t.Fatalf("runs = %s", got)
	}
}

// textAt is the cell where text first appears in the frame.
func textAt(t *testing.T, d *flatest.Driver[State], text string) (x, y int) {
	t.Helper()
	for y, line := range strings.Split(frameText(d.Frame()), "\n") {
		if i := strings.Index(line, text); i >= 0 {
			return len([]rune(line[:i])), y
		}
	}
	t.Fatalf("%q not in frame:\n%s", text, frameText(d.Frame()))
	return 0, 0
}
