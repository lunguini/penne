package workspace

import (
	"path/filepath"
	"testing"
)

// Within takes the root itself and what is inside it, a name that only
// starts with ".." included, and refuses what is outside.
func TestWithin(t *testing.T) {
	t.Parallel()
	root := filepath.Join(string(filepath.Separator), "r", "proj")
	for _, c := range []struct {
		path, rel string
		ok        bool
	}{
		{root, ".", true},
		{filepath.Join(root, "a", "b.go"), filepath.Join("a", "b.go"), true},
		{filepath.Join(root, "..foo"), "..foo", true},
		{filepath.Join(root, "a", "..", "c"), "c", true},
		{filepath.Dir(root), "", false},
		{filepath.Join(filepath.Dir(root), "proj2", "x"), "", false},
		{filepath.Join(root, "..", "x"), "", false},
		{"rel", "", false},
	} {
		if rel, ok := Within(root, c.path); rel != c.rel || ok != c.ok {
			t.Errorf("Within(%q, %q) = %q, %v; want %q, %v", root, c.path, rel, ok, c.rel, c.ok)
		}
	}
	if rel, ok := Within("a", filepath.Join("a", "b")); rel != "b" || !ok {
		t.Errorf("relative paths: %q, %v", rel, ok)
	}
}
