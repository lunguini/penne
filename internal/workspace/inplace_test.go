package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSaveInPlaceKeepsTheFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "crontab.x")
	if err := os.WriteFile(path, []byte("a much longer first line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := ReadPath(path)
	if err != nil {
		t.Fatal(err)
	}
	was, _ := os.Stat(path)
	saved, err := SaveInPlace(path, "b\n", f.Version, f.Target)
	if err != nil {
		t.Fatal(err)
	}
	now, _ := os.Stat(path)
	if b, _ := os.ReadFile(path); string(b) != "b\n" || !os.SameFile(was, now) || now.Mode() != was.Mode() {
		t.Fatalf("%q, the same file %v, mode %v", b, os.SameFile(was, now), now.Mode())
	}
	if v, err := Current(path, saved.Version); err != nil || !v.Same(saved.Version) {
		t.Fatalf("version %+v %v", v, err)
	}
	// Changed since it was read: left alone.
	if _, err := SaveInPlace(path, "c\n", f.Version, f.Target); !errors.Is(err, ErrChangedOnDisk) {
		t.Fatalf("saved over another version: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "b\n" {
		t.Fatalf("wrote %q", b)
	}
	made := filepath.Join(filepath.Dir(path), "new")
	if _, err := SaveInPlace(made, "n\n", Version{Gone: true}, FileTarget{}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(made); string(b) != "n\n" {
		t.Fatalf("made %q", b)
	}
}
