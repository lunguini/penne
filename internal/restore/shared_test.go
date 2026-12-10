package restore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A workspace file keeps folders inside its own folder relative ("." the
// folder itself) and others absolute, and reads back the same.
func TestSharedFileRoundTrip(t *testing.T) {
	t.Parallel()
	repo, elsewhere := realDir(t), realDir(t)
	sub := filepath.Join(repo, "tools")
	path := filepath.Join(repo, "team"+FileExt)
	sh := Shared{Name: "Team", Folders: []string{repo, sub, elsewhere}, Settings: json.RawMessage(`{"editor": {"tabSize": 2}}`)}
	if err := WriteShared(path, sh); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw sharedFile
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(raw.Folders, []string{".", "tools", elsewhere}) || raw.Version != 1 || raw.Name != "Team" {
		t.Fatalf("file: %s", data)
	}
	got, err := ReadShared(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Team" || !slices.Equal(got.Folders, sh.Folders) || string(got.Settings) != `{"editor":{"tabSize":2}}` {
		t.Fatalf("read back %+v (%s)", got, got.Settings)
	}
	// Moved with its folder, the relative folders follow it.
	moved := realDir(t)
	copied := filepath.Join(moved, "team"+FileExt)
	if err := os.WriteFile(copied, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := ReadShared(copied); !slices.Equal(got.Folders, []string{moved, filepath.Join(moved, "tools"), elsewhere}) {
		t.Fatalf("copied file's folders %v", got.Folders)
	}
}

func TestSharedFileReadsCommentsAndRefusesBadOnes(t *testing.T) {
	t.Parallel()
	dir := realDir(t)
	write := func(text string) string {
		p := filepath.Join(dir, "w"+FileExt)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	got, err := ReadShared(write("{\n // ours\n \"folders\": [\".\", \"../x\",],\n}"))
	if err != nil || !slices.Equal(got.Folders, []string{dir, filepath.Join(filepath.Dir(dir), "x")}) {
		t.Fatalf("with comments: %+v %v", got, err)
	}
	for _, bad := range []string{`{"folders": []}`, `{"version": 9, "folders": ["."]}`, `{"folders": ["."], "settings": 3}`, `{`} {
		if _, err := ReadShared(write(bad)); err == nil || !strings.Contains(err.Error(), "w"+FileExt) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if !IsWorkspaceFile("a/B.Penne-Workspace") || IsWorkspaceFile("a.json") {
		t.Fatal("IsWorkspaceFile")
	}
}
