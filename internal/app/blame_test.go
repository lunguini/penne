package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/vcs"
)

// blameRepo is a repository whose a.txt has its first line from "init"
// (by t) and its second from a commit by Ada Lovelace.
func blameRepo(t *testing.T) string {
	t.Helper()
	root := commitRepo(t, map[string]string{"a.txt": "one\ntwo\nthree\n", "b.txt": "b\n"}, nil)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("one\nTWO\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-C", root, "commit", "-qam", "Shout the second line\n\nIt was too quiet.", "--author=Ada Lovelace <ada@example.test>")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("commit: %v %s", err, out)
	}
	return root
}

// openBlamed opens a.txt with its annotate gutter, its blame read.
func openBlamed(t *testing.T, d *flatest.Driver[State]) *openFile {
	t.Helper()
	openAll(t, d, "a.txt")
	d.Send(flatte.MenuEvent{ID: mAnnotate})
	f := d.State().currentFile().openFile
	waitFor(t, d, "the blame", func(*State) bool { return len(f.blame.lines) == 3 })
	return f
}

func TestAnnotateGutter(t *testing.T) {
	t.Parallel()
	root := blameRepo(t)
	d := launch(t, root)
	d.Resize(160, 40)
	f := openBlamed(t, d)
	text := frameText(d.Frame())
	if !strings.Contains(text, "-09 Ada ") && !strings.Contains(text, " Ada ") || !strings.Contains(text, " t ") {
		t.Fatalf("gutter:\n%s", text)
	}
	if c, ok := f.blame.commitAt(1); !ok || c.Summary != "Shout the second line" {
		t.Fatalf("line 2's commit %+v", c)
	}

	// Hovering line 2's annotation names its commit with the whole message.
	r := frameLayout(d).Rects[idBlameGutter]
	_, y := textPos(t, d, "TWO", 0, 0, 160)
	d.Send(flatte.MouseEvent{X: r.X + 2, Y: y, Action: flatte.MouseMotion})
	d.Settle()
	if h := d.State().blameHover; h.file != f || h.line != 1 {
		t.Fatalf("hover %+v", h)
	}
	if text := frameText(d.Frame()); !strings.Contains(text, "It was too quiet.") || !strings.Contains(text, "Ada Lovelace") {
		t.Fatalf("hover popover:\n%s", text)
	}
	// Leaving it closes the popover.
	d.Send(flatte.MouseEvent{X: r.X + r.W + 10, Y: y, Action: flatte.MouseMotion, Target: ""})
	d.Settle()
	if d.State().blameHover.file != nil {
		t.Fatal("the hover stayed")
	}

	// A press opens the commit's change to the file.
	clickXY(d, r.X+2, y)
	dv := d.State().shownDiff()
	if dv == nil || commitOf(dv.rev) == "" {
		t.Fatalf("no commit diff: %+v", dv)
	}
	waitFor(t, d, "the commit diff", func(*State) bool { return dv.computed })
	if text := frameText(d.Frame()); !strings.Contains(text, "Changes in ") || !strings.Contains(text, "a.txt @ ") {
		t.Fatalf("commit diff:\n%s", text)
	}
}

func TestBlameFollowsEdits(t *testing.T) {
	t.Parallel()
	root := blameRepo(t)
	d := launch(t, root)
	d.Resize(160, 40)
	f := openBlamed(t, d)
	s := d.State()
	s.focus.Select(int(PaneEditor))
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 0, Col: 3}, false)
	d.Send(key(flatte.KeyEnter)) // a new line 2: the working copy's own
	typeText(d, "new")
	if got := len(f.blame.lines); got != 4 || f.blame.lines[1] != -1 {
		t.Fatalf("after the edit %v", f.blame.lines)
	}
	if c, ok := f.blame.commitAt(2); !ok || c.Summary != "Shout the second line" {
		t.Fatalf("the moved line's commit %+v", c)
	}
	d.Send(flatte.MenuEvent{ID: mSave})
	waitFor(t, d, "a blame of the saved text", func(*State) bool {
		c, ok := f.blame.commitAt(1)
		return ok && c.Uncommitted() && !f.saving
	})
	d.Send(flatte.MenuEvent{ID: mAnnotate})
	if f.blame.annotate || strings.Contains(frameText(d.Frame()), "Ada Lovelace") {
		t.Fatal("the gutter stayed")
	}
}

func TestCurrentLineBlame(t *testing.T) {
	t.Parallel()
	root := blameRepo(t)
	d := launch(t, root)
	d.Resize(160, 40)
	s := d.State()
	s.settings.cfg.Files.LineBlame = true
	openAll(t, d, "a.txt")
	s.focus.Select(int(PaneEditor))
	f := s.currentFile().openFile
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 1}, false)
	waitFor(t, d, "the blame", func(*State) bool { return len(f.blame.lines) == 3 })
	if text := frameText(d.Frame()); !strings.Contains(text, "TWO    Ada Lovelace, ") || !strings.Contains(text, "· Shout the second line") {
		t.Fatalf("no hint on the caret's line:\n%s", text)
	}
	d.Send(key(flatte.KeyDown))
	if text := frameText(d.Frame()); strings.Contains(text, "Ada Lovelace") || !strings.Contains(text, "three    t, ") {
		t.Fatalf("the hint did not follow the caret:\n%s", text)
	}
}

func TestFileHistory(t *testing.T) {
	t.Parallel()
	root := blameRepo(t)
	d := launch(t, root)
	d.Resize(160, 40)
	openAll(t, d, "a.txt")
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mFileHistory})
	waitFor(t, d, "the history", func(s *State) bool { hl := s.shownHistory(); return hl != nil && !hl.loading })
	text := frameText(d.Frame())
	for _, want := range []string{"History · a.txt", "2 commits changed a.txt", "Shout the second line", "init", "Ada Lovelace"} {
		if !strings.Contains(text, want) {
			t.Fatalf("history lacks %q:\n%s", want, text)
		}
	}
	s.focus.Select(int(PaneEditor))
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyHome))
	d.Send(char('i')) // type-to-select the initial commit
	if hl := s.shownHistory(); hl.list.Cursor() != 1 {
		t.Fatalf("type-to-select selected %d", hl.list.Cursor())
	}
	d.Send(key(flatte.KeyEnter))
	dv := s.shownDiff()
	if dv == nil || commitOf(dv.rev) == "" {
		t.Fatal("Enter did not open the commit's diff")
	}
	waitFor(t, d, "the commit diff", func(*State) bool { return dv.computed })
	if !strings.Contains(frameText(d.Frame()), "Added in ") {
		t.Fatalf("the first commit's diff:\n%s", frameText(d.Frame()))
	}

	// The history of the third line has only the first commit.
	openAll(t, d, "a.txt")
	s.focus.Select(int(PaneEditor))
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 2}, false)
	d.Send(flatte.MenuEvent{ID: mSelectionHistory})
	waitFor(t, d, "the lines' history", func(s *State) bool { hl := s.shownHistory(); return hl != nil && !hl.loading })
	if hl := s.shownHistory(); len(hl.commits) != 1 || hl.commits[0].Summary != "init" || !strings.Contains(frameText(d.Frame()), "History · a.txt:3–3") {
		t.Fatalf("line 3's history %+v\n%s", hl.commits, frameText(d.Frame()))
	}
}

// blameSnapshot is a Go file annotated, three commits by two authors, the
// pointer over the newest one's line with its message showing.
func blameSnapshot(t *testing.T) *State {
	t.Helper()
	src := "package parse\n\nimport \"errors\"\n\n// Parse reads a value.\nfunc Parse(in string) (int, error) {\n\tif in == \"\" {\n\t\treturn 0, errors.New(\"empty\")\n\t}\n\treturn len(in), nil\n}\n"
	root := commitRepo(t, map[string]string{"parse.go": src}, nil)
	commit := func(text, msg, author string) {
		if err := os.WriteFile(filepath.Join(root, "parse.go"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("git", "-C", root, "commit", "-qam", msg, "--author="+author).CombinedOutput(); err != nil {
			t.Fatalf("commit: %v %s", err, out)
		}
	}
	src = strings.Replace(src, `errors.New("empty")`, `errors.New("parse: empty input")`, 1)
	commit(src, "Say what input the parser could not read\n\nAn empty value now names the parser, so a log line says where it failed.", "Ada Lovelace <ada@example.test>")
	src = strings.Replace(src, "// Parse reads a value.", "// Parse reads a value: its length,\n// for now.", 1)
	commit(src, "Document what Parse returns", "Grace Hopper <grace@example.test>")
	d := openWorkspace(t, root, 120)
	d.Resize(120, 40)
	openAll(t, d, "parse.go")
	d.Send(flatte.MenuEvent{ID: mAnnotate})
	s := d.State()
	f := s.currentFile().openFile
	waitFor(t, d, "the blame", func(*State) bool { return len(f.blame.lines) >= 12 })
	s.focus.Select(int(PaneEditor))
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 8, Col: 2}, false)
	s.blameHover = blameHover{file: f, pane: s.pane, line: 8}
	s.askCommitMessage(f, 8, flatte.Effects[State]{})
	c, _ := f.blame.commitAt(8)
	s.commitMessages[c.Hash] = "Say what input the parser could not read\n\nAn empty value now names the parser, so a log line says where it failed."
	return s
}

func TestBlameLabels(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	commits := []vcs.CommitInfo{
		{Hash: "a1", Author: "Ada Lovelace", When: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)},
		{Hash: "b2", Author: "Grace", When: time.Date(2024, 3, 2, 10, 0, 0, 0, time.UTC)},
		{Hash: strings.Repeat("0", 40)},
	}
	labels, ages := blameLabels(commits, now)
	if labels[0] != "9 Dec Ada" || labels[1] != "2024-03-02 Grace" || labels[2] != "Not committed" {
		t.Fatalf("labels %q", labels)
	}
	if ages[0] != 1 || ages[1] != 0 {
		t.Fatalf("ages %v", ages)
	}
	if len([]rune(labels[0])) > blameCols-2 { // this year's fits whole; an older one may be cut at its name's end
		t.Fatalf("%q is wider than the gutter", labels[0])
	}
}

func TestWheelOverBlameScrollsCode(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": numbered(200, nil)}, nil)
	d := launch(t, root)
	d.Resize(160, 30)
	openAll(t, d, "a.txt")
	d.Send(flatte.MenuEvent{ID: mAnnotate})
	f := d.State().currentFile().openFile
	waitFor(t, d, "the blame", func(*State) bool { return len(f.blame.lines) >= 200 })
	r := frameLayout(d).Rects[idBlameGutter]
	d.Send(flatte.MouseEvent{X: r.X + 2, Y: r.Y + 2, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	d.Settle()
	if d.State().currentFile().scroll == 0 {
		t.Fatal("the wheel over the annotations did not scroll the code")
	}
}
