package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
)

// wideTree writes dirs folders of files files each, one level down
// (d0/s/f0_0.txt …), and returns every file's path, sorted.
func wideTree(t *testing.T, dirs, files int) (string, []string) {
	t.Helper()
	root := t.TempDir()
	var all []string
	for i := range dirs {
		for j := range files {
			p := fmt.Sprintf("d%d/s/f%d_%d.txt", i, i, j)
			if err := os.MkdirAll(filepath.Join(root, filepath.Dir(p)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, p), []byte("text\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			all = append(all, p)
		}
	}
	slices.Sort(all)
	return root, all
}

// smallBudget leaves all but the first folder of a wideTree unread.
func smallBudget(d *deps) { d.scanBudget = 6 }

func candidatePaths(s *State) []string {
	var out []string
	for _, c := range s.quickFiles().all()() {
		out = append(out, c.path)
	}
	slices.Sort(out)
	return out
}

// A tree larger than the scan's budget is shown at once and read as it is
// opened: expanding every folder lists every file, none missing.
func TestLazyTreeListsEveryFileAsFoldersOpen(t *testing.T) {
	t.Parallel()
	root, all := wideTree(t, 5, 4)
	d := launch(t, root, smallBudget)
	s := d.State()
	if !s.pending["d1"] || !s.pending["d4"] || s.pending["d0"] {
		t.Fatalf("pending = %v", s.pending)
	}
	if got := frameText(d.Frame()); strings.Contains(got, "not all") || strings.Contains(got, "too many") {
		t.Fatalf("a notice of missing files:\n%s", got)
	}
	s.focus.Select(int(PaneTree))
	for range 40 {
		i := slices.IndexFunc(s.tree.VisibleRows(), func(r flatui.TreeRow) bool { return r.Expandable && !r.Expanded })
		if i < 0 {
			break
		}
		selectPath(t, d, s.tree.VisibleRows()[i].ID)
		d.Send(key(flatte.KeyRight))
		d.Settle()
	}
	var shown []string
	for _, r := range s.tree.VisibleRows() {
		if !r.Expandable && strings.HasSuffix(r.ID, ".txt") {
			shown = append(shown, r.ID)
		}
	}
	slices.Sort(shown)
	if !slices.Equal(shown, all) || len(s.pending) != 0 || len(s.loading) != 0 {
		t.Fatalf("shown %d of %d files: %v (pending %v)", len(shown), len(all), shown, s.pending)
	}
}

// Go to File and Find in Files list the files of folders the tree has not
// read, from the file index; a small project needs no index.
func TestFileIndexListsFilesBeyondTheBudget(t *testing.T) {
	t.Parallel()
	root, all := wideTree(t, 5, 4)
	d := launch(t, root, smallBudget)
	s := d.State()
	if !s.index.ready || !slices.Equal(s.index.roots, []string{rootID}) || s.index.count != len(all) {
		t.Fatalf("index: ready %v roots %v count %d", s.index.ready, s.index.roots, s.index.count)
	}
	if got := candidatePaths(s); !slices.Equal(got, all) {
		t.Fatalf("Go to File lists %v, want %v", got, all)
	}
	var searched []string
	for _, f := range s.searchFiles() {
		searched = append(searched, f.Rel)
	}
	slices.Sort(searched)
	if !slices.Equal(searched, all) {
		t.Fatalf("Find in Files reads %v", searched)
	}
	s.settings.cfg.Files.Hide = []string{"d4"}
	if got := candidatePaths(s); len(got) != len(all)-4 || slices.Contains(got, "d4/s/f4_0.txt") {
		t.Fatalf("a hidden unread folder's files are listed: %v", got)
	}

	small := launch(t, root)
	if len(small.State().pending) != 0 || small.State().index.roots != nil || small.State().index.running {
		t.Fatalf("a small project: pending %v, index %v", small.State().pending, small.State().index.roots)
	}
	if got := candidatePaths(small.State()); !slices.Equal(got, all) {
		t.Fatalf("small project lists %v", got)
	}
}

// Choosing a file in an unread folder from Go to File opens it and shows
// it in Files: the folders above it are read on the way.
func TestGoToFileRevealsAFileInAnUnreadFolder(t *testing.T) {
	t.Parallel()
	root, _ := wideTree(t, 5, 4)
	d := launch(t, root, smallBudget)
	s := d.State()
	const want = "d3/s/f3_2.txt"
	d.Send(cmdKey('p'))
	typeText(d, "f3_2")
	d.Settle()
	if len(s.quick.hits) == 0 || s.quick.hits[0].path != want {
		t.Fatalf("hits = %+v", s.quick.hits)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().path != want {
		t.Fatalf("opened %q", s.currentFile().path)
	}
	if s.pending["d3"] || s.pending["d3/s"] || s.tree.CursorID() != want {
		t.Fatalf("not revealed: cursor %q, pending %v", s.tree.CursorID(), s.pending)
	}
	if entries, ok := s.entriesIn("d3/s"); !ok || len(entries) != 4 {
		t.Fatalf("breadcrumbs' folder: %v %v", entries, ok)
	}
	if !s.pending["d1"] || !s.pending["d4"] {
		t.Fatalf("other folders were read: %v", s.pending)
	}
}

// The tree watch follows the folders that were read and leaves the others
// unread: a change inside one does not load it.
func TestTreeWatchLeavesUnreadFoldersUnread(t *testing.T) {
	t.Parallel()
	root, _ := wideTree(t, 5, 4)
	d := launch(t, root, smallBudget)
	s := d.State()
	look := func() { d.Advance(treeWatchEvery); d.Settle(); d.Advance(treeWatchEvery); d.Settle() }
	look()
	os.WriteFile(filepath.Join(root, "d2", "s", "new.txt"), nil, 0o644)
	os.WriteFile(filepath.Join(root, "top.txt"), nil, 0o644)
	os.WriteFile(filepath.Join(root, "d0", "seen.txt"), nil, 0o644)
	look()
	if !s.pending["d2"] || len(s.loading) != 0 {
		t.Fatalf("the watch read an unread folder: pending %v loading %v", s.pending, s.loading)
	}
	if findEntry(&s.entries, "top.txt") == nil || findEntry(&s.entries, "d0/seen.txt") == nil {
		t.Fatalf("changes in read folders missed: %+v", s.entries.Children)
	}
}

// An index that stops at its limit says what it leaves out.
func TestFileIndexSaysWhatItsLimitLeavesOut(t *testing.T) {
	t.Parallel()
	root, _ := wideTree(t, 5, 4)
	d := launch(t, root, smallBudget, func(d *deps) { d.indexLimit = 3 })
	if got := frameText(d.Frame()); !strings.Contains(got, "Go to File and Find in Files list the first 3 files") {
		t.Fatalf("no word of the limit:\n%s", got)
	}
	ix := fileIndex{running: true, count: 120_000}
	if got := ix.status(); got != "Indexing… 120,000 files" {
		t.Fatalf("progress = %q", got)
	}
	ix.ready = true // listing again: quiet
	if got := ix.status(); got != "" {
		t.Fatalf("a second walk = %q", got)
	}
}
