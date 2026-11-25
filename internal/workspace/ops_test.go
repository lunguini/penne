package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestCreateFileCreatesParentsAndDoesNotOverwrite(t *testing.T) {
	root := t.TempDir()
	if err := CreateFile(root, "new/nested.go"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "new", "nested.go")
	if b, err := os.ReadFile(path); err != nil || len(b) != 0 {
		t.Fatalf("created file = %q, %v", b, err)
	}
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CreateFile(root, "new/nested.go"); err == nil {
		t.Fatal("created over an existing file")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "keep" {
		t.Fatalf("existing file = %q, %v", b, err)
	}
}

func TestCreateRejectsEscapeAndSymlinkedParents(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../outside.go", "a/../../outside.go", ".", "link/pwn.go"} {
		if err := CreateFile(root, name); err == nil {
			t.Errorf("CreateFile(%q) succeeded", name)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "pwn.go")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("symlink parent was followed: %v", err)
	}
}

func TestCreateDirAndRejectExistingTarget(t *testing.T) {
	root := t.TempDir()
	if err := CreateDir(root, "a/b"); err != nil {
		t.Fatal(err)
	}
	if err := CreateDir(root, "a/b"); err == nil {
		t.Fatal("created over an existing directory")
	}
	if info, err := os.Stat(filepath.Join(root, "a", "b")); err != nil || !info.IsDir() {
		t.Fatalf("created directory = %v, %v", info, err)
	}
}

func TestRenameDoesNotOverwriteAndMovesSymlink(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	victim := filepath.Join(outside, "victim")
	if err := os.WriteFile(victim, []byte("safe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "exists"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Rename(root, "link", "exists"); err == nil {
		t.Fatal("renamed over an existing target")
	}
	if err := Rename(root, "link", "moved"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(filepath.Join(root, "moved"))
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("moved item is not a symlink: %v, %v", info, err)
	}
	if got, err := os.Readlink(filepath.Join(root, "moved")); err != nil || got != victim {
		t.Fatalf("symlink target = %q, %v", got, err)
	}
	if b, err := os.ReadFile(victim); err != nil || string(b) != "safe" {
		t.Fatalf("target changed: %q, %v", b, err)
	}
}

func TestRenameDirectoryMovesSubtree(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "old", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "old", "sub", "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Rename(root, "old", "new"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(root, "new", "sub", "a.txt")); err != nil || string(b) != "a" {
		t.Fatalf("moved file = %q, %v", b, err)
	}
}

func TestFileOperationsPreserveLiteralBackslash(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("backslash is a path separator")
	}
	root := t.TempDir()
	const name = `a\b.txt`
	write(t, root, name, "selected")
	write(t, root, "a/b.txt", "neighbor")
	t.Run("duplicate", func(t *testing.T) {
		copy, err := Duplicate(root, name)
		if err != nil || copy != `a\b copy.txt` {
			t.Fatalf("duplicate = %q, %v", copy, err)
		}
		if b, err := os.ReadFile(filepath.Join(root, copy)); err != nil || string(b) != "selected" {
			t.Fatalf("copy contains %q, %v", b, err)
		}
	})
	t.Run("rename", func(t *testing.T) {
		if err := Rename(root, name, "renamed.txt"); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(filepath.Join(root, "renamed.txt")); err != nil || string(b) != "selected" {
			t.Errorf("renamed file contains %q, %v", b, err)
		}
		if b, err := os.ReadFile(filepath.Join(root, "a", "b.txt")); err != nil || string(b) != "neighbor" {
			t.Errorf("neighbor contains %q, %v", b, err)
		}
	})
}

func TestRenameCaseOnly(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "lower.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Rename(root, "lower.txt", "LOWER.txt"); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Contains(names, "LOWER.txt") || slices.Contains(names, "lower.txt") {
		t.Fatalf("case-only rename left names %v", names)
	}
}

func TestRenameDoesNotTreatHardlinkAsCaseOnlyAlias(t *testing.T) {
	root := t.TempDir()
	lower, upper := filepath.Join(root, "lower.txt"), filepath.Join(root, "LOWER.txt")
	if err := os.WriteFile(lower, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(lower, upper); err != nil {
		if errors.Is(err, os.ErrExist) {
			return // the filesystem is case-insensitive; the two names alias
		}
		t.Fatal(err)
	}
	if err := Rename(root, "lower.txt", "LOWER.txt"); err == nil {
		t.Fatal("renamed over a distinct hardlink name")
	}
	for _, path := range []string{lower, upper} {
		if b, err := os.ReadFile(path); err != nil || string(b) != "x" {
			t.Fatalf("hardlink %q = %q, %v", path, b, err)
		}
	}
}

func TestDuplicatePicksCopyNamesAndCopiesLinks(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "report.txt"), []byte("report"), 0o640); err != nil {
		t.Fatal(err)
	}
	first, err := Duplicate(root, "report.txt")
	if err != nil || first != "report copy.txt" {
		t.Fatalf("first duplicate = %q, %v", first, err)
	}
	second, err := Duplicate(root, "report.txt")
	if err != nil || second != "report copy 2.txt" {
		t.Fatalf("second duplicate = %q, %v", second, err)
	}
	if b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(second))); err != nil || string(b) != "report" {
		t.Fatalf("duplicate contents = %q, %v", b, err)
	}
	victim := filepath.Join(outside, "victim")
	if err := os.WriteFile(victim, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	copy, err := Duplicate(root, "link")
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(copy)))
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("duplicate link = %v, %v", info, err)
	}
	if got, err := os.Readlink(filepath.Join(root, filepath.FromSlash(copy))); err != nil || got != victim {
		t.Fatalf("duplicate link target = %q, %v", got, err)
	}
}

func TestDuplicateSkipsNamesHeldByOpenFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	name, err := DuplicateAvoiding(root, "a.txt", []string{"a copy.txt"})
	if err != nil || name != "a copy 2.txt" {
		t.Fatalf("duplicate = %q, %v", name, err)
	}
}
