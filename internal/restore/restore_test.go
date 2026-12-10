package restore

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// realDir is a new temporary folder, its symlinks resolved (on macOS the
// temporary folder is under a link).
func realDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	t.Parallel()
	dir, root, second, project := t.TempDir(), realDir(t), realDir(t), realDir(t)
	w := Workspace{
		Panes: []Pane{
			{Tabs: []Tab{{Path: "a.go"}, {Path: "b.md", Preview: true, Source: true}}, Shown: 1, View: View{Line: 3}},
			{Tabs: []Tab{{Terminal: 1}}},
		},
		Layout:            &Split{Down: true, Kids: []Split{{Pane: 0, Weight: 0.7}, {Pane: 1, Weight: 0.3}}},
		Path:              "b.md",
		Views:             map[string]View{"a.go": {Line: 3, Col: 4, AnchorLine: 3, AnchorCol: 1, Scroll: 2}},
		Unsaved:           map[string]string{"a.go": "package a\n"},
		Bases:             map[string]string{"a.go": "abc"},
		Folders:           []string{project},
		CollapsedProjects: []string{project},
		Sizes:             Sizes{TreeW: 30, TermRows: 9},
		Window:            &Sizes{TreeW: 41, SessionsW: 52},
		Terms:             []Term{{Dir: "/x", Label: "agent"}},
		TermOpen:          true,
		Recent:            []string{"a.go"},
		Languages:         map[string]string{"a.go": "go"},
		Bookmarks:         []Bookmark{{Path: "a.go", Line: 2, Key: "A"}, {Path: "b.md", Line: 4}},
	}
	if err := Save(dir, root, w); err != nil {
		t.Fatal(err)
	}
	got, ok, err := Load(dir, root)
	if err != nil || !ok {
		t.Fatalf("Load: %v %v", ok, err)
	}
	w.Root, w.Version = root, version
	if !reflect.DeepEqual(got, w) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", got, w)
	}

	// Another workspace shares the editor, drafts and projects, with
	// absolute paths, but not the terminals, sizes or history.
	a, b := filepath.Join(root, "a.go"), filepath.Join(root, "b.md")
	other, ok, err := Load(dir, second)
	if err != nil || !ok {
		t.Fatalf("Load another workspace: %v %v", ok, err)
	}
	want := []Pane{{Tabs: []Tab{{Path: a}, {Path: b, Preview: true, Source: true}}, Shown: 1, View: View{Line: 3}}}
	if !reflect.DeepEqual(other.Panes, want) || other.Path != b || other.Layout != nil || other.Splits != nil {
		t.Fatalf("another workspace's panes %+v path %q layout %+v splits %+v", other.Panes, other.Path, other.Layout, other.Splits)
	}
	if other.Views[a].Line != 3 || other.Unsaved[a] != "package a\n" || other.Bases[a] != "abc" ||
		!reflect.DeepEqual(other.Folders, []string{project}) || !reflect.DeepEqual(other.CollapsedProjects, []string{project}) {
		t.Fatalf("another workspace's shared state: %+v", other)
	}
	if other.Sizes != (Sizes{}) || other.Window != nil || len(other.Terms) != 0 || len(other.Recent) != 0 || len(other.Languages) != 0 || len(other.Bookmarks) != 0 || other.TermOpen {
		t.Fatalf("another workspace took this one's own state: %+v", other)
	}
	if entries, _ := filepath.Glob(filepath.Join(dir, ".state-*")); len(entries) != 0 {
		t.Fatalf("temporary state files remain: %v", entries)
	}
	if _, err := os.Stat(SessionFile(dir)); err != nil {
		t.Fatal(err)
	}
}

// A workspace's terminals keep their places while the shared editor has
// the shape it saved; once another workspace changes the tabs, the shared
// editor comes back and the terminals go below it.
func TestTerminalsKeepTheirPlacesWhileTheEditorKeepsItsShape(t *testing.T) {
	t.Parallel()
	dir, a, b := t.TempDir(), realDir(t), realDir(t)
	mixed := Workspace{
		Panes: []Pane{
			{Tabs: []Tab{{Path: "x.go"}, {Terminal: 1}}, Shown: 1, View: View{Line: 1}},
			{Tabs: []Tab{{Path: "y.go"}}},
		},
		Pane:   1,
		Layout: &Split{Kids: []Split{{Pane: 0, Weight: 1}, {Pane: 1, Weight: 2}}},
		Terms:  []Term{{Dir: a}},
	}
	if err := Save(dir, a, mixed); err != nil {
		t.Fatal(err)
	}
	// Another workspace moves the cursor and shows the other pane's tab.
	w, _, err := Load(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	w.Panes[0].View, w.Pane = View{Line: 9}, 0
	if err := Save(dir, b, w); err != nil {
		t.Fatal(err)
	}
	got, _, err := Load(dir, a)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Layout, mixed.Layout) || len(got.Panes) != 2 || got.Panes[0].Tabs[1].Terminal != 1 ||
		got.Panes[0].Shown != 1 || got.Panes[0].View.Line != 9 || got.Pane != 0 {
		t.Fatalf("the workspace's own panes did not come back: %+v", got)
	}

	// Another workspace opens a tab: the shared editor comes back.
	w.Panes[1].Tabs = append(w.Panes[1].Tabs, Tab{Path: filepath.Join(b, "z.go")})
	if err := Save(dir, b, w); err != nil {
		t.Fatal(err)
	}
	got, _, err = Load(dir, a)
	if err != nil {
		t.Fatal(err)
	}
	if got.Layout != nil || got.Splits == nil || len(got.Splits.Kids) != 2 || len(got.Panes) != 2 || len(got.Panes[1].Tabs) != 2 || len(got.Terms) != 1 {
		t.Fatalf("the shared editor did not come back: %+v", got)
	}
	for _, p := range got.Panes {
		for _, tab := range p.Tabs {
			if tab.Terminal != 0 {
				t.Fatalf("a terminal tab stayed among the shared panes: %+v", got.Panes)
			}
		}
	}
}

func TestLoadIgnoresDamagedOrForeignFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := File(dir, "/work/p")
	if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := Load(dir, "/work/p"); ok || !errors.Is(err, ErrDamaged) {
		t.Fatalf("damaged file: ok %v err %v", ok, err)
	}
	// Another workspace's damaged file does not stop this one.
	if _, _, err := Load(dir, "/work/q"); err != nil {
		t.Fatalf("another workspace's damaged file: %v", err)
	}
	// A file naming another root (a hash collision, a copied file) is not used.
	os.WriteFile(p, []byte(`{"version":1,"root":"/elsewhere"}`), 0o600)
	if _, ok, _ := Load(dir, "/work/p"); ok {
		t.Fatal("a file for another root was used")
	}
	if filepath.Dir(p) != dir {
		t.Fatalf("File %q is not in %q", p, dir)
	}
}

// A size or share that cannot be one reads as the default; the rest of the
// file is still restored.
func TestLoadReadsBadSizesAsDefaults(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := File(dir, "/work/p")
	os.WriteFile(p, []byte(`{"version":1,"root":"/work/p","path":"a.go",
		"panes":[{"tabs":[{"path":"a.go"}]},{"tabs":[{"path":"b.go"}]},{"tabs":[{"path":"c.go"}]},{"tabs":[{"path":"d.go"}]}],
		"TreeW":"wide","SessionsW":-3,"TermRows":12.5,
		"window":{"TreeW":1e9,"SessionsW":null,"TermRows":7},
		"splits":{"kids":[{"pane":0,"weight":"x"},{"pane":1,"weight":-2},{"pane":2,"weight":1e400},{"pane":3,"weight":0.25}]}}`), 0o600)
	w, ok, err := Load(dir, "/work/p")
	if err != nil || !ok {
		t.Fatalf("Load: %v %v", ok, err)
	}
	if w.Sizes != (Sizes{}) || w.Window == nil || *w.Window != (Sizes{TermRows: 7}) || w.Path != "a.go" {
		t.Fatalf("sizes %+v window %+v path %q", w.Sizes, w.Window, w.Path)
	}
	var shares []Share
	for _, k := range w.Splits.Kids {
		shares = append(shares, k.Weight)
	}
	if !reflect.DeepEqual(shares, []Share{0, 0, 0, 0.25}) {
		t.Fatalf("shares %v", shares)
	}
}

func TestMigratePopulatedSessionFromEmptyWorkspace(t *testing.T) {
	t.Parallel()
	dir, a, b, project := t.TempDir(), realDir(t), realDir(t), realDir(t)
	file := filepath.Join(a, "a.go")
	writeLegacy(t, dir, a, Workspace{
		Tabs: []Tab{{Path: "a.go"}}, Path: "a.go",
		Views:   map[string]View{"a.go": {Line: 4}},
		Unsaved: map[string]string{"a.go": "saved in Penne"},
		Bases:   map[string]string{"a.go": "base"},
		Folders: []string{project}, CollapsedProjects: []string{".", project},
		Recent: []string{"a.go"},
	})
	writeLegacy(t, dir, b, Workspace{Sizes: Sizes{TreeW: 40}})

	w, ok, err := Load(dir, b)
	if err != nil || !ok || w.Path != file || len(w.Panes) != 1 || w.Panes[0].Tabs[0].Path != file || w.Views[file].Line != 4 || w.Unsaved[file] != "saved in Penne" || w.Bases[file] != "base" || !reflect.DeepEqual(w.Folders, []string{project}) || !reflect.DeepEqual(w.CollapsedProjects, []string{project}) {
		t.Fatalf("migration: %+v, %t, %v", w, ok, err)
	}
	if w.TreeW != 40 || len(w.Recent) != 0 {
		t.Fatalf("foreign workspace state: %+v", w)
	}

	// A saved empty app session is authoritative even when old files remain.
	if err := Save(dir, b, Workspace{}); err != nil {
		t.Fatal(err)
	}
	w, ok, err = Load(dir, a)
	if err != nil || !ok || len(w.Panes) != 0 || len(w.Folders) != 0 || len(w.Unsaved) != 0 || !reflect.DeepEqual(w.Recent, []string{"a.go"}) || !reflect.DeepEqual(w.CollapsedProjects, []string{"."}) {
		t.Fatalf("reopening source: %+v, %t, %v", w, ok, err)
	}
	if _, err := os.Stat(File(dir, a)); err != nil {
		t.Fatalf("migration changed the legacy file: %v", err)
	}
}

// A workspace whose own file was written after the session file (by an
// older Penne) still gets its own state and its drafts.
func TestLegacyWorkspaceJoinsAnExistingSession(t *testing.T) {
	t.Parallel()
	dir, a, b := t.TempDir(), realDir(t), realDir(t)
	if err := Save(dir, a, Workspace{Panes: []Pane{{Tabs: []Tab{{Path: "a.go"}}}}}); err != nil {
		t.Fatal(err)
	}
	writeLegacy(t, dir, b, Workspace{Recent: []string{"b.go"}, Sizes: Sizes{TreeW: 33}, Unsaved: map[string]string{"b.go": "draft"}})
	w, ok, err := Load(dir, b)
	if err != nil || !ok || w.TreeW != 33 || !reflect.DeepEqual(w.Recent, []string{"b.go"}) || w.Unsaved["b.go"] != "draft" {
		t.Fatalf("legacy workspace: %+v, %t, %v", w, ok, err)
	}
	if len(w.Panes) != 1 || w.Panes[0].Tabs[0].Path != filepath.Join(a, "a.go") {
		t.Fatalf("the session's editor was not kept: %+v", w.Panes)
	}
	var c Checkpoint
	if _, _, err := c.Load(dir, b); err != nil {
		t.Fatal(err)
	}
	if err := c.Save(dir, b, w); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(File(dir, b)); err != nil {
		t.Fatal(err)
	}
	if w, _, err := Load(dir, b); err != nil || w.TreeW != 33 || w.Unsaved["b.go"] != "draft" {
		t.Fatalf("the migrated workspace was not written to the session: %+v, %v", w, err)
	}
}

func writeLegacy(t *testing.T, dir, root string, w Workspace) {
	t.Helper()
	w.Root, w.Version = root, version
	data, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(File(dir, root), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentWorkspaceSessionsKeepNewerEdits(t *testing.T) {
	t.Parallel()
	dir, a, b := t.TempDir(), realDir(t), realDir(t)
	var first, second Checkpoint
	w, _, err := first.Load(dir, a)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := second.Load(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	w.Panes = []Pane{{Tabs: []Tab{{Path: "draft.txt"}}}}
	w.Unsaved = map[string]string{"draft.txt": "kept"}
	if err := first.Save(dir, a, w); err != nil {
		t.Fatal(err)
	}
	// The second window changed only its own history and a draft of its
	// own: the first window's tabs and draft stay.
	other.Recent = []string{"local.txt"}
	other.Unsaved = map[string]string{"local.txt": "mine"}
	if err := second.Save(dir, b, other); err != nil {
		t.Fatal(err)
	}
	got, _, err := Load(dir, a)
	if err != nil || got.Unsaved["draft.txt"] != "kept" || got.Unsaved[filepath.Join(b, "local.txt")] != "mine" || len(got.Panes) != 1 {
		t.Fatalf("a stale window overwrote the first's state: %+v, %v", got, err)
	}
	got, _, err = Load(dir, b)
	if err != nil || len(got.Recent) != 1 {
		t.Fatalf("second workspace lost its history: %+v, %v", got, err)
	}
	// Both change the tabs: the last to change them wins.
	other.Panes = []Pane{{Tabs: []Tab{{Path: "new.txt"}}}}
	if err := second.Save(dir, b, other); err != nil {
		t.Fatal(err)
	}
	got, _, err = Load(dir, a)
	if err != nil || len(got.Panes) != 1 || got.Panes[0].Tabs[0].Path != filepath.Join(b, "new.txt") || got.Unsaved["draft.txt"] != "kept" {
		t.Fatalf("the last change to the tabs: %+v, %v", got, err)
	}
	// Both change one draft: the second is refused, so neither is lost.
	w.Unsaved = map[string]string{"draft.txt": "first"}
	if err := first.Save(dir, a, w); err != nil {
		t.Fatal(err)
	}
	other.Unsaved = map[string]string{"local.txt": "mine", filepath.Join(a, "draft.txt"): "second"}
	if err := second.Save(dir, b, other); err == nil {
		t.Fatal("a draft both windows changed should be reported")
	}
	if got, _, _ := Load(dir, a); got.Unsaved["draft.txt"] != "first" {
		t.Fatalf("the refused save changed the draft: %q", got.Unsaved["draft.txt"])
	}
}

func TestConcurrentBookmarkChangesMergeWithWorkspaceState(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), realDir(t)
	var first, second Checkpoint
	a, _, err := first.Load(dir, root)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := second.Load(dir, root)
	if err != nil {
		t.Fatal(err)
	}
	a.Bookmarks = []Bookmark{{Path: "a.go", Line: 2, Key: "A"}}
	if err := first.Save(dir, root, a); err != nil {
		t.Fatal(err)
	}
	b.HideTree = true
	b.Bookmarks = []Bookmark{{Path: "b.go", Line: 4, Key: "B"}}
	if err := second.Save(dir, root, b); err != nil {
		t.Fatal(err)
	}
	got, _, err := Load(dir, root)
	if err != nil || !got.HideTree || len(got.Bookmarks) != 2 {
		t.Fatalf("concurrent workspace update lost bookmarks or fields: %+v, %v", got, err)
	}
	if got.Bookmarks[0].Key != "A" || got.Bookmarks[1].Key != "B" {
		t.Fatalf("merged bookmarks = %+v", got.Bookmarks)
	}
}

func TestDamagedSessionCanBeRecovered(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), t.TempDir()
	if err := os.WriteFile(SessionFile(dir), []byte("{saved draft"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(dir, root); !errors.Is(err, ErrDamaged) {
		t.Fatal(err)
	}
	aside, err := SetAside(dir, root)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(aside)
	if err != nil || string(data) != "{saved draft" {
		t.Fatalf("kept %q, %v", data, err)
	}
	if _, _, err := Load(dir, root); err != nil {
		t.Fatalf("after setting it aside: %v", err)
	}
}

// Windows saving at once, each with a draft of its own, all keep theirs:
// the lock makes each read-merge-write whole.
func TestSimultaneousSavesKeepEveryDraft(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const windows = 8
	roots := make([]string, windows)
	for i := range roots {
		roots[i] = realDir(t)
	}
	errs := make(chan error, windows)
	for _, root := range roots {
		go func() {
			var c Checkpoint
			w, _, err := c.Load(dir, root)
			if err == nil {
				// A window keeps the drafts it loaded (another window's,
				// when that one saved first) and adds its own.
				if w.Unsaved == nil {
					w.Unsaved = map[string]string{}
				}
				w.Unsaved["mine.txt"] = root
				err = c.Save(dir, root, w)
			}
			errs <- err
		}()
	}
	for range windows {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	w, _, err := Load(dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range roots {
		if w.Unsaved[filepath.Join(root, "mine.txt")] != root {
			t.Fatalf("a window's draft was lost: %v", w.Unsaved)
		}
	}
}

// Windows that load before and after others save each keep their own
// draft and every other window's: the order the test above leaves to the
// scheduler, fixed.
func TestInterleavedSavesKeepEveryDraft(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a, b, c := realDir(t), realDir(t), realDir(t)
	var ca, cb, cc Checkpoint
	load := func(c *Checkpoint, root string) Workspace {
		w, _, err := c.Load(dir, root)
		if err != nil {
			t.Fatal(err)
		}
		if w.Unsaved == nil {
			w.Unsaved = map[string]string{}
		}
		w.Unsaved["mine.txt"] = root
		return w
	}
	save := func(c *Checkpoint, root string, w Workspace) {
		if err := c.Save(dir, root, w); err != nil {
			t.Fatal(err)
		}
	}
	wa, wb := load(&ca, a), load(&cb, b)
	save(&ca, a, wa)
	wc := load(&cc, c) // sees a's draft
	save(&cb, b, wb)
	save(&cc, c, wc)
	w, _, err := Load(dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{a, b, c} {
		if w.Unsaved[filepath.Join(root, "mine.txt")] != root {
			t.Fatalf("a window's draft was lost: %v", w.Unsaved)
		}
	}
}

// A version 1 session file (from a build that never shipped, older than
// the per-root files) is read as none: the per-root files are migrated,
// and it is not reported as damaged.
func TestAnOlderSessionFileMigratesThePerRootFiles(t *testing.T) {
	t.Parallel()
	dir, a := t.TempDir(), realDir(t)
	if err := os.WriteFile(SessionFile(dir), []byte(`{"version":1,"editor":{"tabs":[{"path":"/stale.go"}]},"workspaces":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	writeLegacy(t, dir, a, Workspace{Tabs: []Tab{{Path: "a.go"}}, Path: "a.go"})
	w, _, err := Load(dir, a)
	if err != nil || w.Path != "a.go" || len(w.Panes) != 1 || len(w.Panes[0].Tabs) != 1 || w.Panes[0].Tabs[0].Path != "a.go" {
		t.Fatalf("older session: %+v, %v", w, err)
	}
}

func TestLastRootIsTheWorkspaceSavedLast(t *testing.T) {
	t.Parallel()
	dir, a, b := t.TempDir(), realDir(t), realDir(t)
	if got := LastRoot(dir); got != "" {
		t.Fatalf("LastRoot with no session = %q, want empty", got)
	}
	var c Checkpoint
	for _, root := range []string{a, b, a} {
		if err := c.Save(dir, root, Workspace{}); err != nil {
			t.Fatal(err)
		}
		if got := LastRoot(dir); got != root {
			t.Fatalf("LastRoot = %q, want %q", got, root)
		}
	}
	if err := os.WriteFile(SessionFile(dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LastRoot(dir); got != "" {
		t.Fatalf("LastRoot of a damaged session = %q, want empty", got)
	}
}

func TestRecentRootsMostRecentFirst(t *testing.T) {
	t.Parallel()
	dir, a, b := t.TempDir(), realDir(t), realDir(t)
	if got := RecentRoots(dir); got != nil {
		t.Fatalf("no session: %q", got)
	}
	var c Checkpoint
	for _, root := range []string{a, b, a} {
		if err := c.Save(dir, root, Workspace{}); err != nil {
			t.Fatal(err)
		}
	}
	if got := RecentRoots(dir); !slices.Equal(got, []string{a, b}) {
		t.Fatalf("RecentRoots = %q, want %q", got, []string{a, b})
	}
	roots := []string{}
	for range recentKept + 2 {
		roots = touched(roots, realDir(t))
	}
	if len(roots) != recentKept {
		t.Fatalf("kept %d roots, want %d", len(roots), recentKept)
	}
}

// A session from before Recent lists its last root first, then the others.
func TestRecentRootsOfAnOlderSession(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := session{Version: sessionVersion, Last: "/b", Workspaces: map[string]Workspace{"/c": {}, "/a": {}, "/b": {}}}
	if err := writeSession(dir, s); err != nil {
		t.Fatal(err)
	}
	if got := RecentRoots(dir); !slices.Equal(got, []string{"/b", "/a", "/c"}) {
		t.Fatalf("RecentRoots = %q", got)
	}
}
