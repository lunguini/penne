package workspace

import (
	"bytes"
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

// fullDisk is a file on a disk with room for as many bytes as it has.
type fullDisk struct {
	data []byte
	room int
}

func (f *fullDisk) ReadAt(p []byte, at int64) (int, error) {
	return bytes.NewReader(f.data).ReadAt(p, at)
}
func (f *fullDisk) Sync() error            { return nil }
func (f *fullDisk) Truncate(n int64) error { f.data = f.data[:n]; return nil }
func (f *fullDisk) WriteAt(p []byte, at int64) (int, error) {
	n := min(len(p), f.room-int(at))
	if end := int(at) + n; end > len(f.data) {
		f.data = append(f.data, make([]byte, end-len(f.data))...)
	}
	copy(f.data[at:], p[:n])
	if n < len(p) {
		return n, errors.New("no space left on device")
	}
	return n, nil
}

// A file written over in place keeps its text when the disk is full.
func TestOverwriteOnAFullDiskKeepsTheText(t *testing.T) {
	t.Parallel()
	f := &fullDisk{data: []byte("the text before\n"), room: 20}
	if err := overwrite(f, "a text that is longer than the room\n"); err == nil || string(f.data) != "the text before\n" {
		t.Fatalf("%v, %q", err, f.data)
	}
	if err := overwrite(f, "short\n"); err != nil || string(f.data) != "short\n" {
		t.Fatalf("%v, %q", err, f.data)
	}
}

// A read-only file is written in place and stays read-only.
func TestSaveInPlaceOfAReadOnlyFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "a")
	if err := os.WriteFile(path, []byte("a\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	f, err := ReadPath(path)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := SaveInPlace(path, "b\n", f.Version, f.Target)
	if err != nil || !saved.Version.ReadOnly() {
		t.Fatalf("%v, read-only %v", err, saved.Version.ReadOnly())
	}
	if b, _ := os.ReadFile(path); string(b) != "b\n" {
		t.Fatalf("%q", b)
	}
}
