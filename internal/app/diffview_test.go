package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/vcs"
)

// gitWorkspace is a repository with files committed, then rewritten on
// disk as changed says (a nil value deletes the file).
func gitWorkspace(t *testing.T, committed, changed map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write := func(files map[string]string) {
		for name, text := range files {
			p := filepath.Join(root, filepath.FromSlash(name))
			os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	run("init", "-q", "-b", "main")
	write(committed)
	run("add", ".")
	run("commit", "-q", "-m", "init")
	write(changed)
	return root
}

// numbered is n lines "line 1" … "line n", each replaced where edits says.
func numbered(n int, edits map[int]string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		if e, ok := edits[i]; ok {
			b.WriteString(e)
		} else {
			fmt.Fprintf(&b, "line %d", i)
		}
		b.WriteString("\n")
	}
	return b.String()
}

var showChangesKey = flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'd', Mod: flatte.ModSuper | flatte.ModShift}

func openWorkspace(t *testing.T, root string, width int) *flatest.Driver[State] {
	t.Helper()
	d := flatest.Start(App(New(root)), width)
	t.Cleanup(d.Close)
	d.Settle()
	return d
}

func openForDiff(t *testing.T, d *flatest.Driver[State], path string) *diffView {
	t.Helper()
	selectPath(t, d, path)
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(showChangesKey)
	d.Settle()
	s := d.State()
	dv := s.shownDiff()
	if s.file.path != diffTab(path) || dv == nil || dv.loading {
		t.Fatalf("⇧⌘D showed %q (diff %v)", s.file.path, dv)
	}
	return dv
}

func TestShowChangesDiffsAgainstHead(t *testing.T) {
	root := gitWorkspace(t,
		map[string]string{"a.txt": numbered(40, nil)},
		map[string]string{"a.txt": numbered(40, map[int]string{20: "changed twenty\nextra line"})})
	d := openWorkspace(t, root, 200)
	dv := openForDiff(t, d, "a.txt")
	if dv.err != nil {
		t.Fatal(dv.err)
	}
	if del, ins := diffStats(dv.ops); del != 1 || ins != 2 {
		t.Fatalf("stats −%d +%d, want −1 +2", del, ins)
	}
	text := frameText(d.Frame())
	for _, want := range []string{"HEAD ↔ Working copy", "−1", "+2", "line 20", "changed twenty", "extra line", "16 unchanged lines", "a.txt (changes)"} {
		if !strings.Contains(text, want) {
			t.Fatalf("frame lacks %q:\n%s", want, text)
		}
	}
	// Side by side: the old and new line share a row.
	for _, l := range strings.Split(text, "\n") {
		if strings.Contains(l, "changed twenty") && !strings.Contains(l, "line 20") {
			t.Fatalf("the changed line is not beside the old one: %q", l)
		}
	}
	if !d.State().sideBySide() {
		t.Fatal("a wide view is not side by side")
	}
}

func TestDiffFollowsTheBufferAndGoesBackToTheFile(t *testing.T) {
	root := gitWorkspace(t, map[string]string{"a.txt": numbered(10, nil)}, nil)
	d := openWorkspace(t, root, 140)
	dv := openForDiff(t, d, "a.txt")
	if len(dv.ops) != 1 || !strings.Contains(frameText(d.Frame()), "No changes") {
		t.Fatalf("an unchanged file: ops %v\n%s", dv.ops, frameText(d.Frame()))
	}
	d.Send(showChangesKey) // back to the file
	s := d.State()
	if s.file.path != "a.txt" || !s.file.ready() {
		t.Fatalf("⇧⌘D on a diff showed %q", s.file.path)
	}
	typeText(d, "zzz")
	d.Send(showChangesKey)
	d.Settle()
	if del, ins := diffStats(s.shownDiff().ops); del != 1 || ins != 1 {
		t.Fatalf("after typing: −%d +%d, want −1 +1", del, ins)
	}
	if !strings.Contains(frameText(d.Frame()), "zzzline 1") {
		t.Fatalf("the diff does not show the unsaved edit:\n%s", frameText(d.Frame()))
	}
	// The diff tab closes like any tab, and forgets its view.
	d.Send(cmdKey('w'))
	if _, ok := s.diffs["a.txt"]; ok || s.file.path != "a.txt" {
		t.Fatalf("after ⌘W: diffs %v, shown %q", s.diffs, s.file.path)
	}
}

func TestLargeDiffFollowsLatestBufferOffLoop(t *testing.T) {
	const path = "a.txt"
	s := New(t.TempDir())
	old := strings.Split(numbered(10_000, nil), "\n")
	f := &openFile{path: path, doc: editor.New(buffer.New(old))}
	s.files[path] = f
	dv := &diffView{path: path, rev: "HEAD", base: vcs.Base{Lines: old}}
	s.diffs[path] = dv
	s.file = &openFile{path: diffTab(path)}
	d := flatest.Start(flatte.App[State]{
		State: s,
		Handle: func(s *State, ev flatte.Event, fx flatte.Effects[State]) {
			if key, ok := ev.(flatte.KeyEvent); ok {
				f.doc.Insert(string(key.Rune))
				s.refreshDiffs(fx)
			}
		},
		View: func(*State, flatte.RenderContext) flatte.Frame { return flatte.Frame{} },
	}, 140)
	t.Cleanup(d.Close)
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'x'})
	if len(dv.ops) != 0 {
		t.Fatal("large diff was computed on the loop")
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'y'})
	d.Settle()
	if len(dv.work) == 0 || dv.work[0] != "xyline 1" {
		t.Fatalf("diff did not pick up the latest edit: %q", dv.work[:min(1, len(dv.work))])
	}
	if dv.opsVersion != 1 {
		t.Fatalf("applied %d comparisons, want one", dv.opsVersion)
	}
	if del, ins := diffStats(dv.ops); del != 1 || ins != 1 {
		t.Fatalf("after typing: −%d +%d, want −1 +1", del, ins)
	}
}

func TestStepBetweenChanges(t *testing.T) {
	root := gitWorkspace(t,
		map[string]string{"a.txt": numbered(300, nil)},
		map[string]string{"a.txt": numbered(300, map[int]string{5: "c1", 50: "c2", 100: "c3", 150: "c4", 200: "c5", 290: "c6"})})
	d := openWorkspace(t, root, 140)
	dv := openForDiff(t, d, "a.txt")
	s := d.State()
	stops := diff.Changes(s.diffRows(dv))
	if len(stops) != 6 {
		t.Fatalf("stops %v", stops)
	}
	if dv.pos != float64(max(stops[0]-diffContext, 0)) {
		t.Fatalf("opened at row %v, want the first change", dv.pos)
	}
	d.Send(key(flatte.KeyF7))
	if dv.pos != float64(stops[1]-diffContext) {
		t.Fatalf("F7: row %v, want %d", dv.pos, stops[1]-diffContext)
	}
	d.Send(cmdKey(']', flatte.ModAlt))
	if dv.pos != float64(stops[2]-diffContext) {
		t.Fatalf("⌥⌘]: row %v, want %d", dv.pos, stops[2]-diffContext)
	}
	// Onward until the view can go no further.
	for range 6 {
		d.Send(key(flatte.KeyF7))
	}
	limit := float64(len(s.diffRows(dv)) - s.editorRows)
	if dv.pos != limit || !strings.Contains(s.notice, "No more changes below") {
		t.Fatalf("F7 past the last change: row %v (limit %v), notice %q", dv.pos, limit, s.notice)
	}
	for range 6 {
		d.Send(flatte.KeyEvent{Key: flatte.KeyF7, Mod: flatte.ModShift})
	}
	if first := float64(max(stops[0]-diffContext, 0)); dv.pos != first {
		t.Fatalf("back to the first change: row %v, want %v", dv.pos, first)
	}
	d.Send(cmdKey('[', flatte.ModAlt))
	if !strings.Contains(s.notice, "No more changes above") {
		t.Fatalf("notice %q", s.notice)
	}
	// Keys and the wheel scroll, within the rows.
	d.Send(key(flatte.KeyEnd))
	if dv.pos != limit {
		t.Fatalf("End: row %v, want %v", dv.pos, limit)
	}
	d.Send(key(flatte.KeyDown))
	if dv.pos != limit {
		t.Fatalf("Down past the end: row %v", dv.pos)
	}
	b := s.editorBody
	d.Send(flatte.MouseEvent{X: b.X + 2, Y: b.Y + 2, Button: flatte.MouseWheelUp, Action: flatte.MousePress, Target: idEditorBody})
	if dv.pos >= limit {
		t.Fatalf("the wheel did not scroll: row %v", dv.pos)
	}
	d.Send(key(flatte.KeyHome))
	if dv.pos != 0 {
		t.Fatalf("Home: row %v", dv.pos)
	}
}

func TestUnifiedDiff(t *testing.T) {
	root := gitWorkspace(t,
		map[string]string{"a.txt": numbered(10, nil)},
		map[string]string{"a.txt": numbered(10, map[int]string{5: "five"})})
	d := openWorkspace(t, root, 200)
	openForDiff(t, d, "a.txt")
	s := d.State()
	if !s.sideBySide() {
		t.Fatal("a wide view is not side by side")
	}
	// Click the bar's "Unified" where the frame shows it.
	x, y := -1, -1
	for i, l := range strings.Split(frameText(d.Frame()), "\n") {
		if c := strings.Index(l, "Unified"); c >= 0 {
			x, y = len([]rune(l[:c]))+1, i
		}
	}
	if y < 0 {
		t.Fatalf("no mode button:\n%s", frameText(d.Frame()))
	}
	d.Send(click(x, y))
	if !s.diffUnified || s.sideBySide() {
		t.Fatal("the mode button did not switch to unified")
	}
	text := frameText(d.Frame())
	removed, added := -1, -1
	for i, l := range strings.Split(text, "\n") {
		switch {
		case strings.Contains(l, "−") && strings.Contains(l, "line 5"):
			removed = i
		case strings.Contains(l, "+") && strings.Contains(l, "five"):
			added = i
		}
	}
	if removed < 0 || added != removed+1 {
		t.Fatalf("unified rows: removed at %d, added at %d:\n%s", removed, added, text)
	}
	if !strings.Contains(text, "Side by side") {
		t.Fatal("the mode button does not offer side by side back")
	}

	// A narrow view is unified whatever the choice.
	narrow := openWorkspace(t, root, 80)
	openForDiff(t, narrow, "a.txt")
	if narrow.State().sideBySide() {
		t.Fatal("an 80-cell view is side by side")
	}
}

func TestDiffOfNewFileAndFromTheTree(t *testing.T) {
	root := gitWorkspace(t,
		map[string]string{"a.txt": "a\n"},
		map[string]string{"new.txt": "one\ntwo\n"})
	d := openWorkspace(t, root, 140)
	selectPath(t, d, "new.txt")
	d.Send(showChangesKey) // from the files pane: the file is not opened
	d.Settle()
	s := d.State()
	dv := s.shownDiff()
	if dv == nil || !dv.base.New {
		t.Fatalf("diff %+v", dv)
	}
	if _, open := s.files["new.txt"]; open {
		t.Fatal("showing the changes opened the file")
	}
	if del, ins := diffStats(dv.ops); del != 0 || ins != 2 {
		t.Fatalf("−%d +%d, want −0 +2", del, ins)
	}
	if !strings.Contains(frameText(d.Frame()), "New file (not in HEAD)") {
		t.Fatalf("frame:\n%s", frameText(d.Frame()))
	}
}

func TestDiffOutsideARepository(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("a\n"), 0o644)
	d := openWorkspace(t, root, 140)
	selectPath(t, d, "a.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(showChangesKey)
	d.Settle()
	if dv := d.State().shownDiff(); dv == nil || dv.err == nil {
		t.Fatalf("diff %+v, want an error", dv)
	}
	if !strings.Contains(frameText(d.Frame()), "not in a git repository") {
		t.Fatalf("frame:\n%s", frameText(d.Frame()))
	}
}

func TestShowChangesNeedsAFile(t *testing.T) {
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, nil)
	d := openWorkspace(t, root, 140)
	d.Send(key(flatte.KeyTab)) // to the editor, which has nothing open
	d.Send(showChangesKey)
	s := d.State()
	if s.shownDiff() != nil || !strings.Contains(s.notice, "Open a file") {
		t.Fatalf("shown %q, notice %q", s.file.path, s.notice)
	}
}

// A saved buffer that closes leaves the diff on its last lines (the file's
// now), not on what the disk held when the diff opened.
func TestDiffKeepsSavedEditsWhenTheBufferCloses(t *testing.T) {
	root := gitWorkspace(t, map[string]string{"a.txt": numbered(10, nil)}, nil)
	d := openWorkspace(t, root, 140)
	openForDiff(t, d, "a.txt")
	s := d.State()
	d.Send(showChangesKey) // to the file
	typeText(d, "zzz")
	d.Send(cmdKey('s'))
	d.Settle()
	d.Send(cmdKey('w')) // close the file; the diff tab stays
	d.Settle()
	if _, open := s.files["a.txt"]; open || s.file.path != diffTab("a.txt") {
		t.Fatalf("after closing the file: open %v, shown %q", open, s.file.path)
	}
	dv := s.shownDiff()
	if del, ins := diffStats(dv.ops); del != 1 || ins != 1 || dv.from != nil || dv.work[0] != "zzzline 1" {
		t.Fatalf("−%d +%d from %v, first line %q", del, ins, dv.from, dv.work[0])
	}
}

func TestDiffUsesTheDiskAfterDiscardingEdits(t *testing.T) {
	for _, disk := range []string{"base", "changed externally", ""} {
		t.Run(fmt.Sprintf("disk=%q", disk), func(t *testing.T) {
			root := gitWorkspace(t, map[string]string{"a.txt": "base\n"}, nil)
			d := openWorkspace(t, root, 140)
			dv := openForDiff(t, d, "a.txt")
			d.Send(showChangesKey)
			typeText(d, "discard me: ")
			d.Send(showChangesKey)
			d.Settle()
			if got := dv.work; len(got) == 0 || got[0] != "discard me: base" {
				t.Fatalf("diff missed the unsaved edit: %q", got)
			}
			d.Send(showChangesKey)
			path := filepath.Join(root, "a.txt")
			if disk == "" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte(disk+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			d.Send(cmdKey('w'))
			d.Answer(flatte.DialogResult{Button: closeDiscard})
			d.Settle()
			s := d.State()
			if s.shownDiff() != dv || s.files["a.txt"] != nil || dv.from != nil || dv.err != nil {
				t.Fatalf("after closing the file: shown %q, buffer %v, diff error %v", s.file.path, dv.from != nil, dv.err)
			}
			if disk == "" {
				if !dv.gone || len(dv.work) != 0 {
					t.Fatalf("the deleted file still shows %q", dv.work)
				}
			} else if dv.gone || len(dv.work) == 0 || dv.work[0] != disk {
				t.Fatalf("working copy %q, want %q", dv.work, disk)
			}
		})
	}
}

func TestFoldsOpenOnClickAndExpandAll(t *testing.T) {
	root := gitWorkspace(t,
		map[string]string{"a.txt": numbered(60, nil)},
		map[string]string{"a.txt": numbered(60, map[int]string{30: "thirty"})})
	d := openWorkspace(t, root, 140)
	dv := openForDiff(t, d, "a.txt")
	s := d.State()
	folded := len(s.diffRows(dv))
	// Click the first fold where the frame shows it.
	y := -1
	for i, l := range strings.Split(frameText(d.Frame()), "\n") {
		if strings.Contains(l, "26 unchanged lines") {
			y = i
			break
		}
	}
	if y < 0 {
		t.Fatalf("no fold:\n%s", frameText(d.Frame()))
	}
	d.Send(click(s.editorBody.X+4, y))
	if got := len(s.diffRows(dv)); got != folded+25 {
		t.Fatalf("rows after opening the fold: %d, want %d", got, folded+25)
	}
	if !strings.Contains(frameText(d.Frame()), "line 1") {
		t.Fatal("the opened fold's lines do not show")
	}
	s.diffClick(idDiffAll)
	if !dv.all || len(s.diffRows(dv)) != 61 || !strings.Contains(frameText(d.Frame()), "Collapse") {
		t.Fatalf("Expand all: all=%v rows=%d", dv.all, len(s.diffRows(dv)))
	}
	s.diffClick(idDiffAll)
	if dv.all || len(s.diffRows(dv)) != folded {
		t.Fatalf("Collapse: all=%v rows=%d, want %d", dv.all, len(s.diffRows(dv)), folded)
	}
}

// Inside a changed line, the changed words carry a stronger band.
func TestChangedWordsAreMarked(t *testing.T) {
	root := gitWorkspace(t,
		map[string]string{"a.txt": "keep\nreturn total + 1\nkeep\n"},
		map[string]string{"a.txt": "keep\nreturn total + 2\nkeep\n"})
	d := openWorkspace(t, root, 200)
	openForDiff(t, d, "a.txt")
	raw := d.Frame().Content
	for name, c := range map[string]string{"removed": "48;2;110;47;55", "added": "48;2;47;100;64"} { // dark delWord, addWord
		if !strings.Contains(raw, c) {
			t.Fatalf("no %s word band in the frame", name)
		}
	}
	if !strings.Contains(raw, "48;2;110;47;55m1") || !strings.Contains(raw, "48;2;47;100;64m2") {
		t.Fatal("the band is not on the changed digit")
	}
}

// Files past one coloring pass color HEAD's side near the view, chunk by
// chunk, like the editor.
func TestBigFilesColorBothSidesNearTheView(t *testing.T) {
	var b strings.Builder
	for i := range 8000 {
		fmt.Fprintf(&b, "func f%d() int {\n\treturn %d\n}\n\n", i, i)
	}
	text := b.String()
	changed := strings.Replace(text, "return 7000\n", "return 7001\n", 1)
	root := gitWorkspace(t, map[string]string{"a.go": text}, map[string]string{"a.go": changed})
	d := openWorkspace(t, root, 200)
	selectPath(t, d, "a.go")
	d.Send(showChangesKey) // from the tree: both sides use the diff's own colors
	d.Settle()
	s := d.State()
	dv := s.shownDiff()
	if dv == nil || dv.colors[0] == nil || dv.colors[1] == nil {
		t.Fatalf("diff %+v", dv)
	}
	line := 7000*4 + 1
	if len(dv.colors[0].Line(line)) == 0 || len(dv.colors[1].Line(line)) == 0 {
		t.Fatalf("line %d is not colored: HEAD %v, disk %v", line, dv.colors[0].Line(line), dv.colors[1].Line(line))
	}
}

func TestAltDShowsChangesInATerminal(t *testing.T) {
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, map[string]string{"a.txt": "b\n"})
	d := openWorkspace(t, root, 140)
	selectPath(t, d, "a.txt")
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'd', Mod: flatte.ModAlt})
	d.Settle()
	if d.State().shownDiff() == nil {
		t.Fatalf("Alt+D showed %q", d.State().file.path)
	}
}

// A diff in a background tab is not recomputed per keystroke, and catches
// up — edits saved and the buffer closed meanwhile included — when shown.
func TestBackgroundDiffCatchesUpWhenShown(t *testing.T) {
	root := gitWorkspace(t, map[string]string{"a.txt": numbered(10, nil)}, nil)
	d := openWorkspace(t, root, 140)
	dv := openForDiff(t, d, "a.txt")
	s := d.State()
	d.Send(showChangesKey) // to the file; the diff tab stays open behind it
	typeText(d, "zzz")
	if len(dv.ops) != 1 {
		t.Fatalf("a background diff was recomputed: %v", dv.ops)
	}
	d.Send(cmdKey('s'))
	d.Settle()
	d.Send(cmdKey('w')) // the file closes; the diff shows
	d.Settle()
	if s.shownDiff() != dv || dv.work[0] != "zzzline 1" {
		t.Fatalf("shown %q, first line %q", s.file.path, dv.work[0])
	}
}
