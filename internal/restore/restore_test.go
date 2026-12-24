package restore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/anchor"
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

	// Another folder's workspace shares none of it.
	other, ok, err := Load(dir, second)
	if err != nil || ok || len(other.Panes) != 0 || len(other.Unsaved) != 0 || len(other.Folders) != 0 || len(other.Terms) != 0 {
		t.Fatalf("another workspace: %+v, %v, %v", other, ok, err)
	}
	_ = project
	if entries, _ := filepath.Glob(filepath.Join(dir, ".state-*")); len(entries) != 0 {
		t.Fatalf("temporary state files remain: %v", entries)
	}
	if _, err := os.Stat(StoreFile(dir)); err != nil {
		t.Fatal(err)
	}
}

// A workspace's terminals keep their places among its file tabs.
func TestTerminalsKeepTheirPlaces(t *testing.T) {
	t.Parallel()
	dir, a := t.TempDir(), realDir(t)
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
	got, _, err := Load(dir, a)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Layout, mixed.Layout) || len(got.Panes) != 2 || got.Panes[0].Tabs[1].Terminal != 1 ||
		got.Panes[0].Shown != 1 || got.Panes[0].View.Line != 1 || got.Pane != 1 || len(got.Terms) != 1 {
		t.Fatalf("the workspace's own panes did not come back: %+v", got)
	}
}

func TestLoadIgnoresDamagedOrForeignFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := File(dir, "/work/p")
	if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A damaged file from before the session file is left as it is.
	if _, ok, err := Load(dir, "/work/p"); ok || err != nil {
		t.Fatalf("damaged file: ok %v err %v", ok, err)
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

// Files from before the session file become workspaces: each folder's
// own state, the newest tabs and every added folder in each, and each
// draft in the workspace of its folder only.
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
	if err != nil || !ok || w.Path != file || len(w.Panes) != 1 || w.Panes[0].Tabs[0].Path != file || w.Views[file].Line != 4 || len(w.Unsaved) != 0 || !reflect.DeepEqual(w.Folders, []string{project}) || !reflect.DeepEqual(w.CollapsedProjects, []string{project}) {
		t.Fatalf("migration: %+v, %t, %v", w, ok, err)
	}
	if w.TreeW != 40 || len(w.Recent) != 0 {
		t.Fatalf("foreign workspace state: %+v", w)
	}
	w, ok, err = Load(dir, a)
	if err != nil || !ok || w.Unsaved["a.go"] != "saved in Penne" || w.Bases["a.go"] != "base" || !reflect.DeepEqual(w.Recent, []string{"a.go"}) {
		t.Fatalf("the draft's own workspace: %+v, %t, %v", w, ok, err)
	}

	// A saved workspace is authoritative even when old files remain.
	if err := Save(dir, a, Workspace{}); err != nil {
		t.Fatal(err)
	}
	w, ok, err = Load(dir, a)
	if err != nil || !ok || len(w.Panes) != 0 || len(w.Folders) != 0 || len(w.Unsaved) != 0 {
		t.Fatalf("reopening source: %+v, %t, %v", w, ok, err)
	}
	if _, err := os.Stat(File(dir, a)); err != nil {
		t.Fatalf("migration changed the legacy file: %v", err)
	}
}

// The session file migrates once: every root becomes its folder's own
// workspace as it showed (the shared tabs and folders), drafts go to the
// workspace whose folder holds them (else the last one), and a root with
// only its own older file comes too. The session file is not written.
func TestSessionFileMigratesToWorkspaces(t *testing.T) {
	t.Parallel()
	dir, a, b, c, outside := t.TempDir(), realDir(t), realDir(t), realDir(t), realDir(t)
	s := session{
		Version: sessionVersion,
		Editor:  editorState{Panes: []Pane{{Tabs: []Tab{{Path: filepath.Join(a, "a.go")}, {Path: filepath.Join(b, "b.go")}}}}},
		Drafts: map[string]draft{
			filepath.Join(a, "a.go"):       {Text: "draft a"},
			filepath.Join(b, "b.go"):       {Text: "draft b"},
			filepath.Join(outside, "o.go"): {Text: "draft o"},
		},
		Projects:   projectsState{Folders: []string{outside}},
		Workspaces: map[string]Workspace{a: {Sizes: Sizes{TreeW: 30}}, b: {Recent: []string{"b.go"}}},
		Last:       b,
		Recent:     []string{b, a},
	}
	if err := writeSession(dir, s); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(SessionFile(dir))
	writeLegacy(t, dir, c, Workspace{Sizes: Sizes{TreeW: 33}, Unsaved: map[string]string{"c.go": "draft c"}})

	wa, ok, err := Load(dir, a)
	if err != nil || !ok || wa.TreeW != 30 || len(wa.Panes) != 1 || len(wa.Panes[0].Tabs) != 2 || !reflect.DeepEqual(wa.Folders, []string{outside}) {
		t.Fatalf("a: %+v, %t, %v", wa, ok, err)
	}
	if !reflect.DeepEqual(wa.Unsaved, map[string]string{"a.go": "draft a"}) {
		t.Fatalf("a's drafts: %v", wa.Unsaved)
	}
	wb, _, _ := Load(dir, b)
	if !reflect.DeepEqual(wb.Unsaved, map[string]string{"b.go": "draft b", filepath.Join(outside, "o.go"): "draft o"}) || !reflect.DeepEqual(wb.Recent, []string{"b.go"}) {
		t.Fatalf("b (last): %+v", wb)
	}
	wc, ok, _ := Load(dir, c)
	if !ok || wc.TreeW != 33 || wc.Unsaved["c.go"] != "draft c" {
		t.Fatalf("c, from its own file: %+v %t", wc, ok)
	}
	if last, ok := Last(dir); !ok || last.ID != b || last.Root != b {
		t.Fatalf("Last = %+v %t", last, ok)
	}
	if got := List(dir); len(got) != 3 || got[0].ID != b || got[1].ID != a || got[2].ID != c {
		t.Fatalf("List = %+v", got)
	}
	// Saving writes the workspaces file; the session file stays as it was.
	if err := Save(dir, a, wa); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(SessionFile(dir)); !bytes.Equal(before, after) {
		t.Fatal("the session file was written")
	}
	if wb, _, _ := Load(dir, b); wb.Unsaved["b.go"] != "draft b" {
		t.Fatalf("b after a saved: %+v", wb)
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
	dir, a := t.TempDir(), realDir(t)
	var first, second Checkpoint
	id := FolderID(a)
	w, _, err := first.Load(dir, id, a)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := second.Load(dir, id, a)
	if err != nil {
		t.Fatal(err)
	}
	w.Panes = []Pane{{Tabs: []Tab{{Path: "draft.txt"}}}}
	w.Unsaved = map[string]string{"draft.txt": "kept"}
	if err := first.Save(dir, id, a, w); err != nil {
		t.Fatal(err)
	}
	// The second window changed only the history and a draft of its own:
	// the first window's tabs and draft stay.
	other.Recent = []string{"local.txt"}
	other.Unsaved = map[string]string{"local.txt": "mine"}
	if err := second.Save(dir, id, a, other); err != nil {
		t.Fatal(err)
	}
	got, _, err := Load(dir, a)
	if err != nil || got.Unsaved["draft.txt"] != "kept" || got.Unsaved["local.txt"] != "mine" || len(got.Panes) != 1 {
		t.Fatalf("a stale window overwrote the first's state: %+v, %v", got, err)
	}
	// Both change the tabs: the last to change them wins.
	other.Panes = []Pane{{Tabs: []Tab{{Path: "new.txt"}}}}
	if err := second.Save(dir, id, a, other); err != nil {
		t.Fatal(err)
	}
	got, _, err = Load(dir, a)
	if err != nil || len(got.Panes) != 1 || got.Panes[0].Tabs[0].Path != "new.txt" || got.Unsaved["draft.txt"] != "kept" {
		t.Fatalf("the last change to the tabs: %+v, %v", got, err)
	}
	// Both change one draft: the second is refused, so neither is lost.
	w.Unsaved = map[string]string{"draft.txt": "first"}
	if err := first.Save(dir, id, a, w); err != nil {
		t.Fatal(err)
	}
	other.Unsaved = map[string]string{"local.txt": "mine", "draft.txt": "second"}
	if err := second.Save(dir, id, a, other); err == nil {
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
	id := FolderID(root)
	a, _, err := first.Load(dir, id, root)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := second.Load(dir, id, root)
	if err != nil {
		t.Fatal(err)
	}
	a.Bookmarks = []Bookmark{{Path: "a.go", Line: 2, Key: "A"}}
	if err := first.Save(dir, id, root, a); err != nil {
		t.Fatal(err)
	}
	b.HideTree = true
	b.Bookmarks = []Bookmark{{Path: "b.go", Line: 4, Key: "B"}}
	if err := second.Save(dir, id, root, b); err != nil {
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

// Two windows on one workspace each keep their comments: added, reworded or
// deleted in one, only looked at (which moves a place) in the other.
func TestConcurrentCommentsMerge(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), realDir(t)
	id := FolderID(root)
	on := func(id, session, body string, line int) Comment {
		return Comment{ID: id, Session: session, Path: "a.go", Body: body, Now: anchor.Span{Line: line, N: 1}}
	}
	sessions := []agent.Session{{ID: "s"}}
	if err := new(Checkpoint).Save(dir, id, root, Workspace{Sessions: sessions, Comments: []Comment{on("1", "s", "one", 1), on("2", "s", "two", 2), on("3", "s", "three", 3)}}); err != nil {
		t.Fatal(err)
	}
	var first, second Checkpoint
	a, _, _ := first.Load(dir, id, root)
	b, _, _ := second.Load(dir, id, root)
	a.Comments = []Comment{on("1", "s", "ONE", 1), on("3", "s", "three", 3), on("4", "s", "four", 4)} // 2 deleted
	if err := first.Save(dir, id, root, a); err != nil {
		t.Fatal(err)
	}
	b.Sessions = append(b.Sessions, agent.Session{ID: "t"})
	b.Comments = []Comment{on("1", "s", "one", 11), on("2", "s", "two", 12), on("3", "s", "three", 13), on("5", "t", "five", 5), on("6", "gone", "six", 6)}
	if err := second.Save(dir, id, root, b); err != nil {
		t.Fatal(err)
	}
	// The first window saves again, not knowing session t.
	a.HideTree = true
	if err := first.Save(dir, id, root, a); err != nil {
		t.Fatal(err)
	}
	got, _, err := Load(dir, root)
	if err != nil {
		t.Fatal(err)
	}
	words := map[string]string{}
	for _, c := range got.Comments {
		words[c.ID] = c.Body
	}
	if want := map[string]string{"1": "ONE", "3": "three", "4": "four", "5": "five", "6": "six"}; !maps.Equal(words, want) {
		t.Fatalf("merged %v, want %v", words, want)
	}
	if !slices.ContainsFunc(got.Sessions, func(s agent.Session) bool { return s.ID == "t" }) {
		t.Fatal("a comment's session was lost")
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
	aside, err := SetAside(dir)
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

// Windows on one workspace saving at once, each with a draft of its own,
// all keep theirs: the lock makes each read-merge-write whole.
func TestSimultaneousSavesKeepEveryDraft(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), realDir(t)
	const windows = 8
	errs := make(chan error, windows)
	for i := range windows {
		go func() {
			var c Checkpoint
			w, _, err := c.Load(dir, FolderID(root), root)
			if err == nil {
				// A window keeps the drafts it loaded (another window's,
				// when that one saved first) and adds its own.
				if w.Unsaved == nil {
					w.Unsaved = map[string]string{}
				}
				w.Unsaved[fmt.Sprintf("mine%d.txt", i)] = "x"
				err = c.Save(dir, FolderID(root), root, w)
			}
			errs <- err
		}()
	}
	for range windows {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	w, _, err := Load(dir, root)
	if err != nil {
		t.Fatal(err)
	}
	for i := range windows {
		if w.Unsaved[fmt.Sprintf("mine%d.txt", i)] != "x" {
			t.Fatalf("a window's draft was lost: %v", w.Unsaved)
		}
	}
}

// Windows that load before and after others save each keep their own
// draft and every other window's: the order the test above leaves to the
// scheduler, fixed.
func TestInterleavedSavesKeepEveryDraft(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), realDir(t)
	id := FolderID(root)
	var ca, cb, cc Checkpoint
	load := func(c *Checkpoint, name string) Workspace {
		w, _, err := c.Load(dir, id, root)
		if err != nil {
			t.Fatal(err)
		}
		if w.Unsaved == nil {
			w.Unsaved = map[string]string{}
		}
		w.Unsaved[name] = name
		return w
	}
	save := func(c *Checkpoint, w Workspace) {
		if err := c.Save(dir, id, root, w); err != nil {
			t.Fatal(err)
		}
	}
	wa, wb := load(&ca, "a"), load(&cb, "b")
	save(&ca, wa)
	wc := load(&cc, "c") // sees a's draft
	save(&cb, wb)
	save(&cc, wc)
	w, _, err := Load(dir, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c"} {
		if w.Unsaved[name] != name {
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

func TestLastIsTheWorkspaceSavedLast(t *testing.T) {
	t.Parallel()
	dir, a, b := t.TempDir(), realDir(t), realDir(t)
	if got, ok := Last(dir); ok {
		t.Fatalf("Last with no state = %+v", got)
	}
	var c Checkpoint
	for _, root := range []string{a, b, a} {
		if err := c.Save(dir, FolderID(root), root, Workspace{}); err != nil {
			t.Fatal(err)
		}
		if got, ok := Last(dir); !ok || got.Root != root || got.ID != root {
			t.Fatalf("Last = %+v, want %q", got, root)
		}
	}
	if err := os.WriteFile(StoreFile(dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := Last(dir); ok {
		t.Fatalf("Last of a damaged file = %+v", got)
	}
}

func TestListMostRecentFirst(t *testing.T) {
	t.Parallel()
	dir, a, b, c := t.TempDir(), realDir(t), realDir(t), realDir(t)
	if got := List(dir); got != nil {
		t.Fatalf("no state: %+v", got)
	}
	var cp Checkpoint
	for _, root := range []string{a, b, a} {
		if err := cp.Save(dir, FolderID(root), root, Workspace{}); err != nil {
			t.Fatal(err)
		}
	}
	named := NewID()
	if err := cp.Save(dir, named, c, Workspace{Name: "Both", Folders: []string{a}}); err != nil {
		t.Fatal(err)
	}
	got := List(dir)
	if len(got) != 3 || got[0].ID != named || got[0].Title() != "Both" || got[0].Root != c || !slices.Equal(got[0].Folders, []string{a}) ||
		got[1].ID != a || got[1].Title() != filepath.Base(a) || got[2].ID != b {
		t.Fatalf("List = %+v", got)
	}
	roots := []string{}
	for range recentKept + 2 {
		roots = touched(roots, realDir(t))
	}
	if len(roots) != recentKept {
		t.Fatalf("kept %d roots, want %d", len(roots), recentKept)
	}
}

// Rename names a workspace, Move gives it another ID (saved as a file),
// Remove forgets it.
func TestRenameMoveRemove(t *testing.T) {
	t.Parallel()
	dir, a, b := t.TempDir(), realDir(t), realDir(t)
	for _, root := range []string{a, b} {
		if err := Save(dir, root, Workspace{Recent: []string{"x.go"}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := Rename(dir, a, "  Work "); err != nil {
		t.Fatal(err)
	}
	if err := Rename(dir, "nope", "x"); !errors.Is(err, ErrNoWorkspace) {
		t.Fatalf("rename of no workspace: %v", err)
	}
	file := filepath.Join(a, "work"+FileExt)
	if err := Move(dir, a, file); err != nil {
		t.Fatal(err)
	}
	got := List(dir)
	if len(got) != 2 || got[1].ID != file || got[1].Name != "Work" {
		t.Fatalf("after rename and move: %+v", got)
	}
	if w, ok, _ := (*Checkpoint)(nil).Load(dir, file, a); !ok || !slices.Equal(w.Recent, []string{"x.go"}) || w.Name != "Work" {
		t.Fatalf("moved workspace: %+v %t", w, ok)
	}
	if err := Remove(dir, b); err != nil {
		t.Fatal(err)
	}
	if got := List(dir); len(got) != 1 || got[0].ID != file {
		t.Fatalf("after remove: %+v", got)
	}
	if last, ok := Last(dir); !ok || last.ID != file {
		t.Fatalf("Last after removing it: %+v", last)
	}
}

// Create keeps a new workspace without making it the last; Touch does,
// keeping one not kept yet.
func TestCreateThenTouch(t *testing.T) {
	t.Parallel()
	dir, a, b, c := t.TempDir(), realDir(t), realDir(t), realDir(t)
	if err := Save(dir, a, Workspace{}); err != nil {
		t.Fatal(err)
	}
	id := NewID()
	if err := Create(dir, id, b, Workspace{Name: "New", Folders: []string{c}}); err != nil {
		t.Fatal(err)
	}
	if last, _ := Last(dir); last.ID != a {
		t.Fatalf("Create made %+v the last", last)
	}
	if err := Touch(dir, id); err != nil {
		t.Fatal(err)
	}
	if last, _ := Last(dir); last.ID != id || last.Name != "New" || !slices.Equal(last.Folders, []string{c}) {
		t.Fatalf("Last after Touch %+v", last)
	}
	// One opened and not saved yet is the last, found by its ID; nothing
	// is kept for it.
	if err := Touch(dir, FolderID(c)); err != nil {
		t.Fatal(err)
	}
	if last, ok := Last(dir); !ok || last.ID != c || last.Root != c {
		t.Fatalf("Last of an unkept folder %+v", last)
	}
	if _, ok, _ := Load(dir, c); ok {
		t.Fatal("Touch kept state")
	}
	if got := List(dir); len(got) != 2 || got[0].ID != id || got[1].ID != a {
		t.Fatalf("List %+v", got)
	}
}

func TestOpenWindows(t *testing.T) {
	dir := t.TempDir()
	want := []Window{{Open: []string{"/a", "/b"}, Shown: "/b"}, {Open: []string{"/c"}, Shown: "/c"}}
	if err := SetOpen(dir, want); err != nil {
		t.Fatal(err)
	}
	if got := OpenWindows(dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("windows %+v", got)
	}
	if got := Opened(dir); len(got) != 3 || got[2].Root != "/c" { // what an older Penne reads
		t.Fatalf("opened %+v", got)
	}
	// Open written without Windows, or since: all in one, the last opened
	// showing.
	if err := change(dir, func(st *store) (bool, error) {
		st.Open, st.Last = []string{"/a", "/c"}, "/c"
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := OpenWindows(dir); !reflect.DeepEqual(got, []Window{{Open: []string{"/a", "/c"}, Shown: "/c"}}) {
		t.Fatalf("windows %+v", got)
	}
}
