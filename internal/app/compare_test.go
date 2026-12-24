package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

func comparing(t *testing.T) (*flatest.Driver[State], string) {
	t.Helper()
	root := restoreRoot(t, map[string]string{"a.txt": "one\ntwo\nthree\n", "b.txt": "one\n2\nthree\n", "c.txt": "c\n", "sub/d.txt": "d\n"})
	d := launch(t, root)
	d.Resize(160, 40)
	return d, root
}

// sides fails unless the shown diff has these texts, and names.
func sides(t *testing.T, d *flatest.Driver[State], left, right, header string) {
	t.Helper()
	dv := d.State().shownDiff()
	if dv == nil || !dv.computed {
		t.Fatalf("no diff: %q %q\n%s", d.State().currentFile().path, d.State().notice, frameText(d.Frame()))
	}
	if l, r := strings.Join(dv.base.Lines, "|"), strings.Join(dv.work, "|"); l != left || r != right {
		t.Errorf("compared %q with %q, want %q with %q", l, r, left, right)
	}
	if !strings.Contains(frameText(d.Frame()), header) {
		t.Errorf("no %q in\n%s", header, frameText(d.Frame()))
	}
}

func clickFile(d *flatest.Driver[State], id string, mod flatte.Mod) {
	r := frameLayout(d).Rects[treeRowPrefix+id]
	d.Send(flatte.MouseEvent{X: r.X + r.W/2, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1, Mod: mod})
	d.Settle()
}

func TestCompareWithAFilePickedByName(t *testing.T) {
	t.Parallel()
	d, _ := comparing(t)
	s := d.State()
	openAll(t, d, "c.txt", "b.txt")
	d.Send(flatte.MenuEvent{ID: mCompareWith})
	d.Settle()
	var order []string
	for _, e := range s.quick.entries {
		order = append(order, e.group+" "+e.label)
	}
	if len(order) != 3 || order[0] != "Open tabs c.txt" || slices.ContainsFunc(order, func(e string) bool { return strings.HasSuffix(e, " b.txt") }) {
		t.Fatalf("offered %q", order)
	}
	typeText(d, "a.txt")
	d.Settle()
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	sides(t, d, "one|two|three", "one|2|three", "a.txt ↔ b.txt")
	diff := s.currentFile().path

	d.Send(flatte.MenuEvent{ID: mShowChanges}) // the file that is edited
	d.Settle()
	if s.currentFile().path != "b.txt" {
		t.Fatalf("Show File showed %q", s.currentFile().path)
	}
	d.Send(cmdKey('['))
	d.Settle()
	if s.currentFile().path != diff {
		t.Fatalf("Go Back showed %q", s.currentFile().path)
	}
}

func TestCompareTwoSelectedFiles(t *testing.T) {
	t.Parallel()
	for name, preset := range map[string]string{"menu": "", "chord": "intellij"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, _ := comparing(t)
			s := d.State()
			s.settings.cfg.Keymap.Preset = preset
			s.resolveKeys()
			clickFile(d, "a.txt", 0)
			clickFile(d, "c.txt", flatte.ModSuper)
			clickFile(d, "c.txt", flatte.ModSuper) // taken back
			if _, ok := s.treePair(); ok || s.tree.CursorID() != "a.txt" {
				t.Fatalf("still a pair, or the cursor on %q", s.tree.CursorID())
			}
			clickFile(d, "sub", flatte.ModSuper) // a folder is not compared
			if _, ok := s.treePair(); ok {
				t.Fatal("a folder in a pair")
			}
			clickFile(d, "a.txt", 0)
			clickFile(d, "b.txt", flatte.ModSuper)
			if s.currentFile().path == "b.txt" {
				t.Fatal("⌘-click opened the file")
			}
			if preset == "" {
				if got := labels(s, treeRowPrefix+"a.txt"); !slices.Equal(got, []string{"Compare"}) {
					t.Fatalf("the pair's menu: %q", got)
				}
				pick(t, d, treeRowPrefix+"a.txt", "Compare")
			} else {
				d.Send(cmdKey('d'))
			}
			d.Settle()
			sides(t, d, "one|two|three", "one|2|three", "a.txt ↔ b.txt")
		})
	}
}

func TestBothSidesFollowTheirFiles(t *testing.T) {
	t.Parallel()
	d, root := comparing(t)
	s := d.State()
	openAll(t, d, "a.txt")
	pick(t, d, treeRowPrefix+"b.txt", "Compare With…")
	typeText(d, "a.txt")
	d.Settle()
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	diff := s.currentFile().path
	d.Resize(240, 40)
	d.Send(flatte.MenuEvent{ID: mSplit})
	d.Settle()
	openAll(t, d, "a.txt") // the left one, edited beside the diff
	typeText(d, "X")
	d.Settle()
	dv := s.diffs[strings.TrimPrefix(diff, diffPrefix)]
	if dv.base.Lines[0] != "Xone" || !strings.Contains(frameText(d.Frame()), "a.txt (unsaved) ↔ b.txt") {
		t.Fatalf("the left side has %q\n%s", dv.base.Lines, frameText(d.Frame()))
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if dv.base.Lines[0] != "one" || dv.leftFrom != nil {
		t.Fatalf("after Undo the left side has %q", dv.base.Lines)
	}
	for name, side := range map[string]func() []string{"a.txt": func() []string { return dv.base.Lines }, "b.txt": func() []string { return dv.work }} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("from outside\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		d.Advance(2 * checkEvery)
		d.Settle()
		if got := side(); len(got) != 1 || got[0] != "from outside" {
			t.Errorf("%s changed on disk, its side has %q", name, got)
		}
	}
}

func TestARenameTakesTheLeftFileAlong(t *testing.T) {
	t.Parallel()
	left := filepath.Join("/w", "a.txt")
	remap := func(p string) string { return remapTreePath(p, left, "/w/z.txt") }
	for rev, want := range map[string]string{
		fileRevPrefix + left: fileRevPrefix + "/w/z.txt", goneRevPrefix + left: goneRevPrefix + "/w/z.txt",
		fileRevPrefix + os.DevNull: fileRevPrefix + os.DevNull, "HEAD": "HEAD", clipRevPrefix + "1": clipRevPrefix + "1",
	} {
		if got := moveRev(rev, remap); got != want {
			t.Errorf("%q moved to %q, want %q", rev, got, want)
		}
		if got := remapTabPath(diffTab("b.txt\x00"+rev), remap); got != diffTab("b.txt\x00"+want) {
			t.Errorf("its tab moved to %q", got)
		}
	}
}

func TestCompareWithClipboard(t *testing.T) {
	t.Parallel()
	d, _ := comparing(t)
	s := d.State()
	compare := func(text string) {
		d.SetClipboard(text)
		d.Send(flatte.MenuEvent{ID: mCompareClipboard})
		d.Settle()
	}
	d.SetClipboard("one\r\ntwo\r\nthree")
	pick(t, d, treeRowPrefix+"b.txt", "Compare with Clipboard")
	d.Settle()
	sides(t, d, "one|two|three", "one|2|three", "Clipboard ↔ b.txt")
	if dv := s.shownDiff(); dv.endings != "" {
		t.Errorf("line endings of a clipboard: %q", dv.endings)
	}
	tab := s.currentFile().path
	s.focus.Select(int(PaneEditor))
	compare("one\r\ntwo\r\nthree") // the same text again: the same tab
	if s.currentFile().path != tab || len(s.clips) != 1 {
		t.Errorf("%d texts kept, %q shown", len(s.clips), s.currentFile().path)
	}
	if compare(""); s.notice != "The clipboard has no text" {
		t.Errorf("notice %q", s.notice)
	}

	openAll(t, d, "a.txt") // the second line, selected with its end
	d.Send(key(flatte.KeyDown))
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModShift})
	compare("zwei")
	sides(t, d, "one|zwei|three", "one|two|three", "Clipboard ↔ Selection in a.txt")
	openAll(t, d, "c.txt")
	for i := range 2 * heldClips {
		compare(strings.Repeat("x", i+1))
		d.Send(flatte.MenuEvent{ID: mCloseTab})
		d.Settle()
	}
	if len(s.clips) > heldClips {
		t.Errorf("%d texts kept", len(s.clips))
	}
	if s.clips[0].name != "b.txt" {
		t.Errorf("the text of a tab still open went, before %q's", s.clips[0].name)
	}
}

func TestTheLauncherFindsCompare(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	for _, query := range []string{"compare", "diff"} {
		var got []string
		for _, e := range rankQuickEntries(nil, s.quickCatalog(), query, false).entries {
			got = append(got, e.label)
		}
		if !slices.Contains(got, "Compare With") || !slices.Contains(got, "Compare with Clipboard") {
			t.Errorf("%q finds %q", query, got)
		}
	}
}
