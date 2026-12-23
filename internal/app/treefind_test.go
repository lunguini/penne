package app

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/layout"
)

func treeFindWorkspace(t *testing.T) (*flatest.Driver[State], string) {
	t.Helper()
	root := gitWorkspace(t, map[string]string{
		".gitignore":         "ignored/\n",
		"docs/deep/other.md": "other\n",
		"docs/implement.md":  "docs\n",
		"docs/other.txt":     "other\n",
		"pkg/plain.go":       "plain\n",
		"pkg/simple.go":      "simple\n",
	}, map[string]string{"ignored/important.go": "ignored\n"})
	d := openWorkspace(t, root, 120)
	d.Resize(120, 40)
	return d, root
}

func TestFilesTreeSearchNarrowsAllFilesAndRestoresTree(t *testing.T) {
	t.Parallel()
	d, _ := treeFindWorkspace(t)
	s := d.State()
	s.expand("docs")
	s.expand("docs/deep")
	s.tree.Toggle("docs") // the expanded descendant is now hidden
	s.tree.Toggle("docs")
	if !s.expanded("docs/deep") {
		t.Fatalf("fixture lost nested expansion before search: %v", rowIDs(s))
	}
	s.tree.Toggle("docs")
	s.selectTreeID("docs")
	before := rowIDs(s)
	cursor := s.tree.CursorID()
	if s.expanded("docs") {
		t.Fatal("fixture docs folder is not collapsed")
	}

	s.focus.Select(int(PaneTree))
	d.Send(char('/'))
	d.Send(char('i'))
	d.Send(char('m'))
	d.Settle()
	rows := s.filesTree().VisibleRows()
	got := make([]string, len(rows))
	for i, row := range rows {
		got[i] = row.ID
	}
	for _, want := range []string{"docs", "docs/implement.md", "pkg", "pkg/simple.go"} {
		if !slices.Contains(got, want) {
			t.Errorf("search rows %v do not contain %q", got, want)
		}
	}
	for _, unwanted := range []string{"docs/other.txt", "pkg/plain.go", filepath.Join(s.rootAbs(), "ignored/important.go")} {
		if slices.Contains(got, unwanted) {
			t.Errorf("search rows %v contain non-match %q", got, unwanted)
		}
	}
	if s.filesTree().CursorID() != "docs/implement.md" {
		t.Fatalf("initial selection %q, want first matching file", s.filesTree().CursorID())
	}
	if !strings.Contains(frameText(d.Frame()), "2 matches") {
		t.Fatalf("search count is missing:\n%s", frameText(d.Frame()))
	}
	if got := treeTitleRuns(t, s, "docs/implement.md"); !slices.Contains(got, layout.Run{Text: "im", Style: matchStyle()}) {
		t.Fatalf("matching substring is not highlighted: %+v", got)
	}
	s.tree.Toggle("docs")
	if !s.expanded("docs/deep") {
		t.Fatalf("search changed the base tree's hidden expansion: %v", rowIDs(s))
	}
	s.tree.Toggle("docs")

	d.Send(key(flatte.KeyDown))
	if s.filesTree().CursorID() != "pkg/simple.go" {
		t.Fatalf("down selected %q, want the next matching file", s.filesTree().CursorID())
	}
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().path != "docs/implement.md" || s.focused() != PaneTree {
		t.Fatalf("Enter opened %q with focus %v, want docs/implement.md with Files focused", s.currentFile().path, s.focused())
	}
	d.Send(key(flatte.KeyEscape))
	if got := rowIDs(s); !slices.Equal(got, before) {
		t.Fatalf("clearing search changed the tree: got %v, want %v", got, before)
	}
	if s.tree.CursorID() != cursor || s.expanded("docs") {
		t.Fatalf("clearing search restored cursor %q (want %q), docs expanded=%v", s.tree.CursorID(), cursor, s.expanded("docs"))
	}
	s.expand("docs")
	if !s.expanded("docs/deep") {
		t.Fatalf("clearing search lost expansion under collapsed docs: %v", rowIDs(s))
	}
}

func TestFilesTreeSearchUsesRebuildSnapshot(t *testing.T) {
	t.Parallel()
	d, _ := treeFindWorkspace(t)
	s := d.State()
	s.ignored["docs/implement.md"] = true // only the next rebuild may change the search scope
	s.focus.Select(int(PaneTree))
	typeText(d, "/im")
	d.Settle()
	if !slices.ContainsFunc(s.treeFind.matches, func(m treeFindMatch) bool { return m.id == "docs/implement.md" }) {
		t.Fatalf("search read the mutable tree maps: %+v", s.treeFind.matches)
	}
}

func TestFilesTreeSearchBackspaceClearsAndMouseStillOpens(t *testing.T) {
	t.Parallel()
	d, _ := treeFindWorkspace(t)
	s := d.State()
	s.focus.Select(int(PaneTree))
	typeText(d, "/im")
	d.Settle()
	d.Send(key(flatte.KeyBackspace))
	if !strings.Contains(frameText(d.Frame()), "i") {
		t.Fatalf("backspace did not edit the query:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyBackspace))
	if s.filesTree() != &s.tree {
		t.Fatal("clearing the query did not restore the original tree")
	}
	typeText(d, "/im")
	d.Settle()
	clickText(t, d, "implement.md", 0, treeCols, flatte.MouseLeft, 1)
	if s.currentFile().path != "docs/implement.md" || s.focused() != PaneTree {
		t.Fatalf("mouse opened %q with focus %v, want docs/implement.md with Files focused", s.currentFile().path, s.focused())
	}
	d.Send(key(flatte.KeyBackspace))
	if s.treeFind.query.Value != "i" {
		t.Fatalf("Backspace after mouse open left query %q, want i", s.treeFind.query.Value)
	}
}

func TestFilesTreeSearchRevealsFilesOutsideItsMatches(t *testing.T) {
	d, _ := treeFindWorkspace(t)
	s := d.State()
	s.focus.Select(int(PaneTree))
	typeText(d, "/im")
	d.Settle()
	s.reveal("pkg/plain.go")
	if s.treeFind.active {
		t.Fatal("revealing a non-matching file kept the tree filter active")
	}
	if s.tree.CursorID() != "pkg/plain.go" || !s.expanded("pkg") {
		t.Fatalf("revealed cursor %q, pkg expanded=%v", s.tree.CursorID(), s.expanded("pkg"))
	}
}

func TestFilesTreeSearchScansLargeTree(t *testing.T) {
	d, _ := treeFindWorkspace(t)
	s := d.State()
	const files = 50_000
	s.treeSource = make([]flatui.TreeNode, files)
	for i := 0; i < files-1; i++ {
		name := "file-" + strconv.Itoa(i) + ".go"
		s.treeSource[i] = flatui.TreeNode{ID: name, Label: name}
	}
	s.treeSource[files-1] = flatui.TreeNode{ID: "needle.go", Label: "needle.go"}
	s.dirs, s.ignored = map[string]bool{}, map[string]bool{}
	s.treeFindData = treeFindSnapshot{source: s.treeSource, dirs: s.dirs, ignored: s.ignored}
	s.tree.SetNodes(s.treeSource)
	s.focus.Select(int(PaneTree))

	start := time.Now()
	for _, r := range "/needle" {
		d.Send(char(r))
	}
	d.Settle()
	if got := s.treeFind.matches; len(got) != 1 || got[0].id != "needle.go" {
		t.Fatalf("50k-file search matches %v", got)
	}
	t.Logf("50k-file query keystrokes: %s", time.Since(start))
	d.Send(key(flatte.KeyEscape))
	start = time.Now()
	d.Send(char('/'))
	d.Send(char('f'))
	keyTime := time.Since(start)
	start = time.Now()
	d.Settle()
	t.Logf("50k-file broad query key: %s; settle: %s", keyTime, time.Since(start))
	if got := len(s.treeFind.matches); got != files-1 {
		t.Fatalf("broad search found %d files, want %d", got, files-1)
	}
	if got := len(s.filesTree().VisibleRows()); got > treeFindPageSize {
		t.Fatalf("broad search materialized %d visible rows, page limit %d", got, treeFindPageSize)
	}
	s.treeFind.cursor = treeFindPageSize - 1
	s.buildTreeFindPage()
	s.moveTreeFind(1)
	if s.treeFind.cursor != treeFindPageSize || s.filesTree().CursorID() != s.treeFind.matches[treeFindPageSize].id {
		t.Fatalf("page boundary selected %q at match %d", s.filesTree().CursorID(), s.treeFind.cursor)
	}
}

func treeTitleRuns(t *testing.T, s *State, id string) []layout.Run {
	t.Helper()
	for _, row := range s.filesTree().VisibleRows() {
		if row.ID != id {
			continue
		}
		n := s.treeRowNode(row, treeRowPrefix, s.filesTree().CursorID(), false, true)
		var find func(layout.Node) []layout.Run
		find = func(node layout.Node) []layout.Run {
			switch n := node.(type) {
			case layout.Label:
				if n.Text == row.Label {
					return n.Runs
				}
			case layout.Row:
				for _, child := range n.Children {
					if runs := find(child); runs != nil {
						return runs
					}
				}
			}
			return nil
		}
		return find(n)
	}
	t.Fatalf("no tree row %q", id)
	return nil
}

func TestTreeFindRangeUsesCaseInsensitiveSubstring(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		from, to    int
		ok          bool
	}{
		{name: "simple.go", query: "IM", from: 1, to: 3, ok: true},
		{name: "implement.md", query: "ment", from: 5, to: 9, ok: true},
		{name: "plain.go", query: "im", ok: false},
	} {
		t.Run(tc.name+"/"+tc.query, func(t *testing.T) {
			from, to, ok := treeFindRange(tc.name, tc.query)
			if from != tc.from || to != tc.to || ok != tc.ok {
				t.Fatalf("treeFindRange(%q, %q) = %d, %d, %v", tc.name, tc.query, from, to, ok)
			}
		})
	}
}

func TestFilesTreeSearchIgnoresModifiers(t *testing.T) {
	d, _ := treeFindWorkspace(t)
	s := d.State()
	s.focus.Select(int(PaneTree))
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'p', Mod: flatte.ModAlt})
	if s.treeFind.active {
		t.Fatal("Command+P started file search")
	}
	d.Send(char('/'))
	if !s.treeFind.active {
		t.Fatal("slash did not start file search")
	}
}

func TestTreeFindCountPlural(t *testing.T) {
	t.Parallel()
	for count, want := range map[int]string{0: "0 matches", 1: "1 match", 2: "2 matches"} {
		if got := formatTreeFindCount(count); got != want {
			t.Errorf("formatTreeFindCount(%d) = %q, want %q", count, got, want)
		}
	}
}

func TestFilesTypeAheadAndFilter(t *testing.T) {
	t.Parallel()
	d, _ := treeFindWorkspace(t)
	s := d.State()
	s.focus.Select(int(PaneTree))
	s.selectTreeID("docs")
	typeText(d, "pk")
	if s.treeFind.active || s.tree.CursorID() != "pkg" {
		t.Fatalf("type-ahead: filtering=%v cursor=%q", s.treeFind.active, s.tree.CursorID())
	}
	d.Send(char('/'))
	if !s.treeFind.active || s.treeFind.query.Value != "" || s.filesTree().CursorID() != "pkg" {
		t.Fatal("slash should open an empty filter and leave the visible tree in place")
	}
	typeText(d, "im")
	d.Settle()
	if s.filesTree().CursorID() != "docs/implement.md" {
		t.Fatal("filter didn't search below collapsed folders")
	}
	d.Send(key(flatte.KeyEscape))
	if s.tree.CursorID() != "pkg" || s.treeFind.active {
		t.Fatal("Escape didn't return to the type-ahead selection")
	}
}

// With nothing typed in the filter the whole tree still shows, and the
// arrows move in it.
func TestFilesEmptyFilterMovesInTree(t *testing.T) {
	t.Parallel()
	d, _ := treeFindWorkspace(t)
	s := d.State()
	s.focus.Select(int(PaneTree))
	s.selectTreeID("docs")
	d.Send(char('/'))
	d.Send(key(flatte.KeyDown))
	if !s.treeFind.active || s.tree.CursorID() != "ignored" {
		t.Fatalf("Down: filtering=%v cursor=%q, want the next row, ignored", s.treeFind.active, s.tree.CursorID())
	}
	d.Send(key(flatte.KeyUp))
	if s.tree.CursorID() != "docs" {
		t.Fatalf("Up: cursor=%q, want docs", s.tree.CursorID())
	}
}
