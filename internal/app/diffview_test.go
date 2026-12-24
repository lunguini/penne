package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/vcs"
)

var showChangesKey = flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'd', Mod: flatte.ModSuper}

func TestShowChangesDiffsAgainstHead(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.txt": numbered(10, nil)}, nil)
	d := openWorkspace(t, root, 140)
	dv := openForDiff(t, d, "a.txt")
	if len(dv.ops) != 1 || !strings.Contains(frameText(d.Frame()), "No changes") {
		t.Fatalf("an unchanged file: ops %v\n%s", dv.ops, frameText(d.Frame()))
	}
	d.Send(showChangesKey) // back to the file
	s := d.State()
	if s.currentFile().path != "a.txt" || !s.currentFile().ready() {
		t.Fatalf("⇧⌘D on a diff showed %q", s.currentFile().path)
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
	if _, ok := s.diffs["a.txt"]; ok || s.currentFile().path != "a.txt" {
		t.Fatalf("after ⌘W: diffs %v, shown %q", s.diffs, s.currentFile().path)
	}
}

func TestLargeDiffFollowsLatestBufferOffLoop(t *testing.T) {
	t.Parallel()
	const path = "a.txt"
	s := testState(t, t.TempDir())
	old := strings.Split(numbered(10_000, nil), "\n")
	f := fileAt(path)
	f.doc = editor.New(buffer.New(old))
	s.files[path] = f
	dv := &diffView{path: path, rev: "HEAD", base: vcs.Base{Lines: old}}
	s.diffs[path] = dv
	s.setCurrentFile(fileAt(diffTab(path)))
	d := flatest.Start(flatte.App[State]{
		State: s,
		Handle: func(s *State, ev flatte.Event, fx flatte.Effects[State]) {
			if key, ok := ev.(flatte.KeyEvent); ok {
				f.doc.View(editor.UnshownView).Insert(string(key.Rune))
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
	t.Parallel()
	root := gitWorkspace(t,
		map[string]string{"a.txt": numbered(300, nil)},
		map[string]string{"a.txt": numbered(300, map[int]string{5: "c1", 50: "c2", 100: "c3", 150: "c4", 200: "c5", 290: "c6"})})
	d := openWorkspace(t, root, 140)
	dv := openForDiff(t, d, "a.txt")
	s := d.State()
	rows := func() []diff.Row { return s.diffRows(dv) }
	stops := diff.Changes(rows())
	if len(stops) != 6 {
		t.Fatalf("stops %v", stops)
	}
	start := float64(max(stops[0]-diffContext, 0))
	if dv.pos != start {
		t.Fatalf("opened at row %v, want the first change", dv.pos)
	}
	// at checks the change stepped to: marked alone, all in view, the view
	// where it was unless it had to move.
	at := func(n int, was float64) {
		t.Helper()
		if hs := dv.hunks(); dv.at != n+1 || !dv.hunkPicked(hs[n]) || dv.pickCount() != 2 {
			t.Fatalf("at change %d (picked %v %v), want %d", dv.at, dv.pickA, dv.pickB, n+1)
		}
		top, bottom := float64(stops[n]), float64(stops[n]+1)
		if dv.pos > top || dv.pos+float64(s.editorRows) < bottom {
			t.Fatalf("change %d at row %v is out of view from %v", n+1, top, dv.pos)
		}
		if top >= was && bottom <= was+float64(s.editorRows) && dv.pos != was {
			t.Fatalf("scrolled from %v to %v for a change in view", was, dv.pos)
		}
		if !strings.Contains(frameText(d.Frame()), "▌") {
			t.Fatal("the current change is not marked")
		}
	}
	next, prev := flatte.Event(key(flatte.KeyF7)), flatte.Event(flatte.KeyEvent{Key: flatte.KeyF7, Mod: flatte.ModShift})
	for n := range stops {
		was := dv.pos
		if n == 2 {
			next = cmdKey(']', flatte.ModAlt, flatte.ModShift)
		}
		d.Send(next)
		if s.notice != "" {
			t.Fatalf("change %d of 6: %q", n+1, s.notice)
		}
		at(n, was)
	}
	limit := float64(max(len(rows())-s.editorRows, 0))
	d.Send(next)
	if at(5, dv.pos); !strings.Contains(s.notice, "No more changes below") {
		t.Fatalf("past the last change: notice %q", s.notice)
	}
	for n := 4; n >= 0; n-- {
		was := dv.pos
		d.Send(prev)
		at(n, was)
	}
	d.Send(cmdKey('[', flatte.ModAlt, flatte.ModShift))
	if at(0, dv.pos); !strings.Contains(s.notice, "No more changes above") {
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, nil)
	d := openWorkspace(t, root, 140)
	d.Send(key(flatte.KeyTab)) // to the editor, which has nothing open
	d.Send(showChangesKey)
	s := d.State()
	if s.shownDiff() != nil || !strings.Contains(s.notice, "Open a file") {
		t.Fatalf("shown %q, notice %q", s.currentFile().path, s.notice)
	}
}

// A saved buffer that closes leaves the diff on its last lines (the file's
// now), not on what the disk held when the diff opened.
func TestDiffKeepsSavedEditsWhenTheBufferCloses(t *testing.T) {
	t.Parallel()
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
	if _, open := s.files["a.txt"]; open || s.currentFile().path != diffTab("a.txt") {
		t.Fatalf("after closing the file: open %v, shown %q", open, s.currentFile().path)
	}
	dv := s.shownDiff()
	if del, ins := diffStats(dv.ops); del != 1 || ins != 1 || dv.from != nil || dv.work[0] != "zzzline 1" {
		t.Fatalf("−%d +%d from %v, first line %q", del, ins, dv.from, dv.work[0])
	}
}

func TestDiffUsesTheDiskAfterDiscardingEdits(t *testing.T) {
	t.Parallel()
	for _, disk := range []string{"base", "changed externally", ""} {
		t.Run(fmt.Sprintf("disk=%q", disk), func(t *testing.T) {
			t.Parallel()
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
				t.Fatalf("after closing the file: shown %q, buffer %v, diff error %v", s.currentFile().path, dv.from != nil, dv.err)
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, map[string]string{"a.txt": "b\n"})
	d := openWorkspace(t, root, 140)
	selectPath(t, d, "a.txt")
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'd', Mod: flatte.ModAlt})
	d.Settle()
	if d.State().shownDiff() == nil {
		t.Fatalf("Alt+D showed %q", d.State().currentFile().path)
	}
}

// A diff in a background tab is not recomputed per keystroke, and catches
// up — edits saved and the buffer closed meanwhile included — when shown.
func TestBackgroundDiffCatchesUpWhenShown(t *testing.T) {
	t.Parallel()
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
		t.Fatalf("shown %q, first line %q", s.currentFile().path, dv.work[0])
	}
}

// A diff steps between changes with the keymap's chords only: rebound, the
// old ⌥⌘] and F7 no longer step.
func TestDiffStepsFollowTheKeymap(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t,
		map[string]string{"a.txt": numbered(300, nil)},
		map[string]string{"a.txt": numbered(300, map[int]string{5: "c1", 50: "c2", 100: "c3", 150: "c4"})})
	d := openWorkspace(t, root, 140)
	dv := openForDiff(t, d, "a.txt")
	s := d.State()
	s.settings.cfg.Keymap.Bindings = map[string][]string{mNextChange: {"f8"}, mPrevChange: {"shift+f8"}}
	s.resolveKeys()
	d.Send(cmdKey(']', flatte.ModAlt))
	d.Send(key(flatte.KeyF7))
	if dv.at != 0 {
		t.Fatalf("an unbound chord stepped to change %d", dv.at)
	}
	d.Send(key(flatte.KeyF8))
	d.Send(key(flatte.KeyF8))
	if dv.at != 2 {
		t.Fatalf("F8 twice: change %d", dv.at)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyF8, Mod: flatte.ModShift})
	if dv.at != 1 {
		t.Fatalf("⇧F8: change %d", dv.at)
	}
}

// Lines that differ only in their endings are a change: both sides are
// read with the endings stripped, so the diff says what changed instead of
// "No changes".
func TestDiffSaysWhenOnlyLineEndingsChanged(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t,
		map[string]string{"a.txt": "one\r\ntwo\r\n", "b.txt": "one\ntwo", "c.txt": "c\r\n"},
		map[string]string{"a.txt": "one\ntwo\n", "b.txt": "one\ntwo\n"})
	os.Remove(filepath.Join(root, "c.txt"))
	d := openWorkspace(t, root, 140)
	dv := openForDiff(t, d, "a.txt")
	text := frameText(d.Frame())
	if strings.Contains(text, "No changes") || !strings.Contains(text, "CRLF → LF") {
		t.Fatalf("CRLF → LF reads as no change:\n%s", text)
	}
	if del, ins := diffStats(dv.ops); dv.endings != "CRLF → LF" || del != 0 || ins != 0 {
		t.Fatalf("endings %q ops %v", dv.endings, dv.ops)
	}
	// The other way round: a final newline added, with the file open.
	openAll(t, d, "b.txt")
	d.Send(showChangesKey)
	d.Settle()
	if dv := d.State().shownDiff(); dv == nil || dv.path != "b.txt" || dv.endings != "final newline added" || strings.Contains(frameText(d.Frame()), "No changes") {
		t.Fatalf("a final newline added: %+v\n%s", dv, frameText(d.Frame()))
	}
	// A deleted file has no endings to compare.
	d.Send(changedFilesKey)
	d.Settle()
	clickText(t, d, "c.txt", 20, 140, flatte.MouseLeft, 1)
	d.Settle()
	if dv := d.State().shownDiff(); dv == nil || dv.path != "c.txt" || !dv.gone || dv.endings != "" {
		t.Fatalf("a deleted file's endings: %+v", dv)
	}
}

// A diff whose file is not open follows the disk: an agent still writing
// the file shows in it at the next look.
func TestDiffOfAFileNotOpenFollowsTheDisk(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t,
		map[string]string{"a.txt": numbered(10, nil)},
		map[string]string{"a.txt": numbered(10, map[int]string{3: "three"})})
	d := openWorkspace(t, root, 160)
	d.Send(changedFilesKey)
	d.Settle()
	clickText(t, d, "a.txt", 20, 160, flatte.MouseLeft, 1)
	d.Settle()
	dv := d.State().shownDiff()
	if dv == nil || dv.from != nil || dv.added != 1 {
		t.Fatalf("the diff from Changes: %+v", dv)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(numbered(10, map[int]string{3: "three", 7: "seven"})), 0o644); err != nil {
		t.Fatal(err)
	}
	tick(d)
	d.Settle()
	if dv := d.State().shownDiff(); dv.added != 2 || !strings.Contains(frameText(d.Frame()), "seven") {
		t.Fatalf("after the agent wrote again: +%d\n%s", dv.added, frameText(d.Frame()))
	}
	// Deleted under it: the diff says so.
	os.Remove(filepath.Join(root, "a.txt"))
	tick(d)
	d.Settle()
	if dv := d.State().shownDiff(); !dv.gone || !strings.Contains(frameText(d.Frame()), "HEAD ↔ Deleted") {
		t.Fatalf("after the file was deleted: %+v\n%s", dv, frameText(d.Frame()))
	}
}

// A commit made outside Penne moves HEAD: a HEAD ↔ Working copy diff
// compares with the new commit, and the Changes list drops what it holds.
func TestDiffFollowsAnOutsideCommit(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t,
		map[string]string{"a.txt": numbered(10, nil), "b.txt": "b\n"},
		map[string]string{"a.txt": numbered(10, map[int]string{3: "three"}), "b.txt": "B\n"})
	d := openWorkspace(t, root, 160)
	d.Advance(2 * time.Second) // the branch watch knows HEAD
	d.Settle()
	dv := openForDiff(t, d, "a.txt")
	if dv.added != 1 {
		t.Fatalf("before the commit: %+v", dv)
	}
	pos := dv.pos
	d.Send(changedFilesKey)
	d.Settle()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("commit", "-q", "-am", "agent")
	d.Advance(2 * time.Second)
	d.Settle()
	if cl := d.State().shownChanges(); cl == nil || len(cl.rows) != 0 {
		t.Fatalf("the Changes list after the commit: %+v\n%s", cl, frameText(d.Frame()))
	}
	clickText(t, d, "a.txt (changes)", 0, 160, flatte.MouseLeft, 1)
	d.Settle()
	if dv := d.State().shownDiff(); dv == nil || dv.added != 0 || dv.removed != 0 || dv.pos != pos || !strings.Contains(frameText(d.Frame()), "No changes") {
		t.Fatalf("after an outside commit: %+v\n%s", dv, frameText(d.Frame()))
	}
}

// A file deleted with its folder is a change to review like any other.
func TestDiffOfAFileDeletedWithItsFolder(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"pkg/old/util.go": "package old\n\nfunc Gone() {}\n", "keep.txt": "k\n"}, nil)
	if err := os.RemoveAll(filepath.Join(root, "pkg")); err != nil {
		t.Fatal(err)
	}
	d := openWorkspace(t, root, 160)
	d.Send(changedFilesKey)
	d.Settle()
	clickText(t, d, "util.go", 20, 160, flatte.MouseLeft, 1)
	d.Settle()
	dv := d.State().shownDiff()
	if dv == nil || dv.err != nil || !dv.gone || dv.removed != 3 || !strings.Contains(frameText(d.Frame()), "HEAD ↔ Deleted") {
		t.Fatalf("the deleted file's diff: %+v\n%s", dv, frameText(d.Frame()))
	}
}

// A diff's tab does not wear Find in Files' magnifier, and in a window its
// bar's text buttons are as wide as their labels, leaving the summary room.
func TestDiffTabAndBarReadAsChanges(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	for _, path := range []string{diffPrefix + "a.txt", changesPrefix + "x"} {
		if got := s.tabIcon(paneTab{path: path}); got == layout.IconSearch {
			t.Errorf("%s wears the search icon", path)
		}
	}
	b := diffBarTextButton("x", diffBarAction{label: "Expand all"}, true).(layout.Button)
	if b.W != layout.Auto() {
		t.Fatalf("a window's text button is %v wide", b.W)
	}
	if b := diffBarTextButton("x", diffBarAction{label: "Expand all"}, false).(layout.Button); b.W != layout.Fixed(14) {
		t.Fatalf("a terminal's text button is %v wide", b.W)
	}
}
