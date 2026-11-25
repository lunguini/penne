package restore

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSaveAndLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	w := Workspace{
		Tabs:      []Tab{{Path: "a.go"}, {Path: "b.go", Preview: true}},
		Panes:     []Pane{{Tabs: []Tab{{Path: "a.go"}}, Path: "a.go"}},
		Views:     map[string]View{"a.go": {Line: 3, Col: 4, AnchorLine: 3, AnchorCol: 1, Scroll: 2}},
		Unsaved:   map[string]string{"a.go": "package a\n"},
		TreeW:     30,
		Terms:     []Term{{Dir: "/x", Label: "agent"}},
		TermOpen:  true,
		Recent:    []string{"a.go"},
		Languages: map[string]string{"a.go": "go"},
	}
	if err := Save(dir, "/work/p", w); err != nil {
		t.Fatal(err)
	}
	got, ok, err := Load(dir, "/work/p")
	if err != nil || !ok {
		t.Fatalf("Load: %v %v", ok, err)
	}
	w.Root, w.Version = "/work/p", version
	if !reflect.DeepEqual(got, w) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", got, w)
	}
	// Another workspace has its own file; none saved means none restored.
	if _, ok, err := Load(dir, "/work/other"); ok || err != nil {
		t.Fatalf("an unsaved workspace: %v %v", ok, err)
	}
	// No temporary files are left behind.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("state dir holds %d files, want 1", len(entries))
	}
}

func TestLoadIgnoresDamagedOrForeignFiles(t *testing.T) {
	dir := t.TempDir()
	if err := Save(dir, "/work/p", Workspace{TreeW: 1}); err != nil {
		t.Fatal(err)
	}
	p := File(dir, "/work/p")
	os.WriteFile(p, []byte("{not json"), 0o600)
	if _, ok, err := Load(dir, "/work/p"); ok || err == nil {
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
