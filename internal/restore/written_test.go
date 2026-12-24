package restore

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/penne/internal/agent"
)

func bodies(w Workspace) []string {
	var out []string
	for _, c := range w.Comments {
		out = append(out, c.Body)
	}
	slices.Sort(out)
	return out
}

func noted(session, id, body string) Workspace {
	return Workspace{Sessions: []agent.Session{{ID: session, Goal: "g"}}, Comments: []Comment{{ID: id, Session: session, Body: body}}}
}

// editStore rewrites the workspaces file's entries as another version may.
func editStore(t *testing.T, dir string, edit func(state map[string]any)) {
	t.Helper()
	data, err := os.ReadFile(StoreFile(dir))
	if err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}
	for _, e := range st["workspaces"].(map[string]any) {
		edit(e.(map[string]any)["state"].(map[string]any))
	}
	if data, err = json.Marshal(st); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(StoreFile(dir), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// An older version drops from the workspaces file all it does not know, and
// may forget the sessions.
func TestCommentsOutliveAnOlderVersion(t *testing.T) {
	t.Parallel()
	dir, one, two := t.TempDir(), realDir(t), realDir(t)
	for _, root := range []string{one, two} {
		if err := new(Checkpoint).Save(dir, FolderID(root), root, noted("s", "1", root)); err != nil {
			t.Fatal(err)
		}
	}
	editStore(t, dir, func(state map[string]any) {
		if state["comments"] != nil {
			t.Error("comments are in the workspaces file")
		}
		delete(state, "sessions")
	})
	for _, root := range []string{one, two} {
		got, ok, err := Load(dir, root)
		if err != nil || !ok || !slices.Equal(bodies(got), []string{root}) || len(got.Sessions) != 1 || got.Sessions[0].Goal != "g" {
			t.Fatalf("%+v, %v, %v", got, ok, err)
		}
	}
	// Nor do they go with a workspace it removed, or a damaged file.
	if err := os.WriteFile(StoreFile(dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := SetAside(dir); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := Load(dir, one); ok || err != nil || len(got.Comments) != 1 || len(got.Sessions) != 1 {
		t.Fatalf("%+v, %v, %v", got, ok, err)
	}
}

// Comments a development build kept in the workspaces file are moved, those
// of workspaces not opened too, and once: one deleted stays so.
func TestCommentsMoveOutOfTheWorkspacesFile(t *testing.T) {
	t.Parallel()
	dir, one, two := t.TempDir(), realDir(t), realDir(t)
	for _, root := range []string{one, two} {
		if err := Save(dir, root, Workspace{Sessions: []agent.Session{{ID: "s"}}}); err != nil {
			t.Fatal(err)
		}
	}
	editStore(t, dir, func(state map[string]any) {
		state["comments"] = []any{map[string]any{"id": "1", "session": "s", "body": "from before"}}
	})
	var c Checkpoint
	w, _, err := c.Load(dir, FolderID(one), one)
	if err != nil || !slices.Equal(bodies(w), []string{"from before"}) {
		t.Fatalf("%+v, %v", w, err)
	}
	if data, _ := os.ReadFile(StoreFile(dir)); strings.Contains(string(data), "from before") {
		t.Fatal("they stay in the workspaces file")
	}
	w.Comments = nil
	if err := c.Save(dir, FolderID(one), one, w); err != nil {
		t.Fatal(err)
	}
	if w, _, _ = Load(dir, one); len(w.Comments) != 0 {
		t.Fatalf("deleted, and back: %+v", w.Comments)
	}
	if w, _, _ = Load(dir, two); len(w.Comments) != 1 {
		t.Fatal("the other workspace's are lost")
	}
}

// One comment written differently in two windows is two.
func TestCommentWrittenInTwoWindows(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), realDir(t)
	id := FolderID(root)
	if err := Save(dir, root, noted("s", "1", "why")); err != nil {
		t.Fatal(err)
	}
	var first, second Checkpoint
	a, _, _ := first.Load(dir, id, root)
	b, _, _ := second.Load(dir, id, root)
	a.Comments = noted("s", "1", "why not ten").Comments
	b.Comments = noted("s", "1", "why at all").Comments
	for range 2 { // once, however often they are saved
		if err := first.Save(dir, id, root, a); err != nil {
			t.Fatal(err)
		}
		if err := second.Save(dir, id, root, b); err != nil {
			t.Fatal(err)
		}
	}
	if got, _, _ := Load(dir, root); !slices.Equal(bodies(got), []string{"why at all", "why not ten"}) {
		t.Fatalf("%q", bodies(got))
	}
}

// Another window's unsaved edit keeps this one's from being written, and a
// damaged file the rest: not the comments, nor the edits.
func TestCommentsAndEditsAreSavedApart(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), realDir(t)
	id := FolderID(root)
	var first, second Checkpoint
	_, _, _ = first.Load(dir, id, root)
	_, _, _ = second.Load(dir, id, root)
	if err := first.Save(dir, id, root, Workspace{Unsaved: map[string]string{"a.txt": "a"}}); err != nil {
		t.Fatal(err)
	}
	w := noted("s", "1", "kept")
	w.Unsaved = map[string]string{"a.txt": "b"}
	if err := second.Save(dir, id, root, w); err == nil {
		t.Fatal("the other window's edit was replaced")
	}
	if got, _, _ := Load(dir, root); !slices.Equal(bodies(got), []string{"kept"}) {
		t.Fatalf("%q", bodies(got))
	}
	if err := os.WriteFile(CommentsFile(dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := first.Save(dir, id, root, Workspace{Unsaved: map[string]string{"a.txt": "more"}}); err == nil {
		t.Fatal("a damaged comments file was not told")
	}
	if aside, err := SetAside(dir); err != nil || !strings.Contains(aside, "comments.json.damaged-") {
		t.Fatalf("%q, %v", aside, err)
	}
	if got, _, _ := Load(dir, root); got.Unsaved["a.txt"] != "more" {
		t.Fatalf("%q", got.Unsaved)
	}
}

// Removing a workspace that opening its folder opens again keeps them; one
// that can never be opened says how many go. Saving it as a file moves them.
func TestCommentsOfRemovedAndMovedWorkspaces(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), realDir(t)
	named, file := NewID(), root+"/x"+FileExt
	for _, id := range []string{FolderID(root), named, file} {
		if err := new(Checkpoint).Save(dir, id, root, noted("s", id, id)); err != nil {
			t.Fatal(err)
		}
	}
	if Unsent(dir, root) != 0 || Unsent(dir, named) != 1 {
		t.Fatalf("%d, %d", Unsent(dir, root), Unsent(dir, named))
	}
	if err := Move(dir, named, file); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := new(Checkpoint).Load(dir, file, root); len(got.Comments) != 2 {
		t.Fatalf("%q", bodies(got))
	}
	if err := Remove(dir, FolderID(root)); err != nil {
		t.Fatal(err)
	}
	if got, ok, _ := Load(dir, root); ok || len(got.Comments) != 1 {
		t.Fatalf("%v, %q", ok, bodies(got))
	}
}

// A draft written in one window and an edit of it in another are both kept,
// what they share once.
func TestDraftsInTwoWindows(t *testing.T) {
	t.Parallel()
	ours := Comment{ID: "1", Body: "why ten", Draft: "why ten here"}
	for _, c := range []struct{ theirs, want Comment }{
		{Comment{Body: "why ten", Sent: true}, Comment{}},
		{Comment{Draft: "why"}, Comment{}},
		{Comment{Body: "why ten", Sent: true, Draft: "or two"}, Comment{Draft: "or two"}},
		{Comment{Body: "or two", Draft: "why"}, Comment{Body: "or two"}},
	} {
		got, ok := c.theirs.besides(ours)
		if got.ID = ""; ok != (c.want.Body+c.want.Draft != "") || ok && !sameState(got, c.want) {
			t.Errorf("%+v: %+v, %v", c.theirs, got, ok)
		}
	}
}

// Messages are kept as comments are, their session too.
func TestMessagesAreKept(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), realDir(t)
	id := FolderID(root)
	on := func(text string) Workspace {
		return Workspace{Sessions: []agent.Session{{ID: "s"}}, Messages: []Message{{ID: "1", Session: "s", Text: text}}}
	}
	if err := Save(dir, root, on("begun")); err != nil {
		t.Fatal(err)
	}
	var first, second Checkpoint
	_, _, _ = first.Load(dir, id, root)
	_, _, _ = second.Load(dir, id, root)
	for c, text := range map[*Checkpoint]string{&first: "begun here", &second: "begun there"} {
		if err := c.Save(dir, id, root, on(text)); err != nil {
			t.Fatal(err)
		}
	}
	got, _, _ := Load(dir, root)
	if len(got.Messages) != 2 || len(got.Sessions) != 1 || CountUnsent(nil, got.Messages) != 1 {
		t.Fatalf("%+v", got)
	}
}

// A window that did not see a round of a review begin does not undo it, nor
// what was seen then.
func TestARoundInTwoWindows(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), realDir(t)
	id := FolderID(root)
	w := noted("s", "1", "one")
	w.Looked = map[string]string{"s\x00a.go": "old", "other\x00a.go": "kept"}
	if err := new(Checkpoint).Save(dir, id, root, w); err != nil {
		t.Fatal(err)
	}
	var one, two Checkpoint
	mine, _, err := one.Load(dir, id, root)
	if err != nil {
		t.Fatal(err)
	}
	theirs, _, err := two.Load(dir, id, root)
	if err != nil {
		t.Fatal(err)
	}
	mine.Rounds = map[string]Round{"s": {At: time.Unix(100, 0), Sent: true}}
	mine.Looked = map[string]string{"s\x00a.go": "new", "s\x00b.go": "new", "other\x00a.go": "kept"}
	if err := one.Save(dir, id, root, mine); err != nil {
		t.Fatal(err)
	}
	theirs.Name, theirs.Looked = "renamed", map[string]string{"s\x00a.go": "old", "s\x00gone.go": "old", "other\x00a.go": "later"}
	if err := two.Save(dir, id, root, theirs); err != nil {
		t.Fatal(err)
	}
	got, _, err := new(Checkpoint).Load(dir, id, root)
	want := map[string]string{"s\x00a.go": "new", "s\x00b.go": "new", "other\x00a.go": "later"}
	if err != nil || got.Name != "renamed" || !got.Rounds["s"].Sent || !maps.Equal(got.Looked, want) {
		t.Fatalf("%+v %q %v", got.Rounds, got.Looked, err)
	}
}
