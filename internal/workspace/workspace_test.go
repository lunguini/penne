package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func paths(e Entry) []string {
	var out []string
	var walk func(Entry)
	walk = func(e Entry) {
		for _, c := range e.Children {
			p := c.Path
			if c.Dir {
				p += "/"
			}
			out = append(out, p)
			walk(c)
		}
	}
	walk(e)
	return out
}

func TestScanOrdersDirsFirstCaseInsensitive(t *testing.T) {
	root := t.TempDir()
	write(t, root, "b.go", "")
	write(t, root, "A.md", "")
	write(t, root, "zeta/x.go", "")
	write(t, root, "Alpha/y.go", "")
	write(t, root, ".git/HEAD", "ref")

	tree, err := Scan(root, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Alpha/", "Alpha/y.go", "zeta/", "zeta/x.go", "A.md", "b.go"}
	if got := paths(tree.Root); !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %v, want %v", got, want)
	}
	if tree.Count != len(want) || tree.Truncated {
		t.Fatalf("count=%d truncated=%v", tree.Count, tree.Truncated)
	}
	if !tree.Root.Dir || tree.Root.Path != "" || tree.Root.Name != filepath.Base(root) {
		t.Fatalf("root = %+v", tree.Root)
	}
}

func TestScanTruncatesAtLimit(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"a", "b", "c", "d"} {
		write(t, root, n, "")
	}
	tree, err := Scan(root, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !tree.Truncated || tree.Count != 2 || len(tree.Root.Children) != 2 {
		t.Fatalf("tree = %+v", tree)
	}
}

func TestScanDoesNotFollowSymlinkCycles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on windows")
	}
	root := t.TempDir()
	write(t, root, "d/f", "")
	if err := os.Symlink(root, filepath.Join(root, "d", "loop")); err != nil {
		t.Fatal(err)
	}
	tree, err := Scan(root, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"d/", "d/f", "d/loop"}
	if got := paths(tree.Root); !reflect.DeepEqual(got, want) {
		t.Fatalf("paths = %v, want %v", got, want)
	}
}

func TestScanErrors(t *testing.T) {
	root := t.TempDir()
	write(t, root, "file", "")
	if _, err := Scan(filepath.Join(root, "missing"), 0); err == nil {
		t.Fatal("missing root: want error")
	}
	if _, err := Scan(filepath.Join(root, "file"), 0); err == nil {
		t.Fatal("file root: want error")
	}
}

func TestReadFileSplitsLines(t *testing.T) {
	root := t.TempDir()
	cases := map[string][]string{
		"":              {""},
		"one":           {"one"},
		"one\n":         {"one"},
		"a\r\nb\r\n":    {"a", "b"},
		"a\n\nb":        {"a", "", "b"},
		"tail\n\n":      {"tail", ""},
		"wide 世界\nok\n": {"wide 世界", "ok"},
	}
	for content, want := range cases {
		write(t, root, "f.txt", content)
		f, err := ReadFile(root, "f.txt")
		if err != nil {
			t.Fatalf("%q: %v", content, err)
		}
		if !reflect.DeepEqual(f.Lines, want) || f.Path != "f.txt" {
			t.Fatalf("%q: lines = %q, want %q", content, f.Lines, want)
		}
	}
}

func TestReadFileRejects(t *testing.T) {
	root := t.TempDir()
	write(t, root, "bin", "a\x00b")
	write(t, root, "latin1", "caf\xe9")
	write(t, root, "big", strings.Repeat("x", MaxViewBytes+1))

	if _, err := ReadFile(root, "bin"); !errors.Is(err, ErrBinary) {
		t.Fatalf("NUL: err = %v", err)
	}
	if _, err := ReadFile(root, "latin1"); !errors.Is(err, ErrBinary) {
		t.Fatalf("invalid utf8: err = %v", err)
	}
	if _, err := ReadFile(root, "big"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("big: err = %v", err)
	}
	for _, rel := range []string{"../x", "/etc/passwd", "a/../../x"} {
		if _, err := ReadFile(root, rel); err == nil || !strings.Contains(err.Error(), "escapes") {
			t.Fatalf("%q: err = %v, want escape error", rel, err)
		}
	}
	if _, err := ReadFile(root, "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing: err = %v", err)
	}
}

func TestReadFileRecordsLineEndings(t *testing.T) {
	root := t.TempDir()
	cases := map[string][2]bool{ // content → {CRLF, FinalNewline}
		"a\nb\n":     {false, true},
		"a\nb":       {false, false},
		"a\r\nb\r\n": {true, true},
		"a\r\nb":     {true, false},
		"single":     {false, false},
		"":           {false, false},
		"\n":         {false, true},
	}
	for content, want := range cases {
		write(t, root, "f", content)
		f, err := ReadFile(root, "f")
		if err != nil {
			t.Fatal(err)
		}
		if f.CRLF != want[0] || f.FinalNewline != want[1] {
			t.Errorf("%q: CRLF=%v Final=%v, want %v", content, f.CRLF, f.FinalNewline, want)
		}
	}
}

func TestWriteFileRoundTripsAndIsAtomic(t *testing.T) {
	root := t.TempDir()
	for _, content := range []string{"a\nb\n", "a\nb", "a\r\nb\r\n", "a\r\nb", "x", "", "\n\n"} {
		write(t, root, "f.txt", content)
		f, err := ReadFile(root, "f.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := WriteFile(root, "f.txt", f.Lines, f.CRLF, f.FinalNewline); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(filepath.Join(root, "f.txt"))
		if string(got) != content {
			t.Errorf("round trip %q → %q", content, got)
		}
	}
	// Permissions survive; no temp files are left behind.
	if runtime.GOOS != "windows" {
		p := filepath.Join(root, "x.sh")
		write(t, root, "x.sh", "#!/bin/sh\n")
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := WriteFile(root, "x.sh", []string{"#!/bin/sh", "echo hi"}, false, true); err != nil {
			t.Fatal(err)
		}
		if info, _ := os.Stat(p); info.Mode().Perm() != 0o755 {
			t.Errorf("mode = %v, want 0755", info.Mode().Perm())
		}
	}
	des, _ := os.ReadDir(root)
	for _, de := range des {
		if strings.Contains(de.Name(), ".penne-") {
			t.Errorf("temp file left behind: %s", de.Name())
		}
	}
	if _, err := WriteFile(root, "new/dir/n.txt", []string{"x"}, false, true); err == nil {
		t.Error("write into a missing directory succeeded")
	}
	if _, err := WriteFile(root, "../escape", []string{"x"}, false, true); err == nil {
		t.Error("escaping path accepted")
	}
	if err := os.Mkdir(filepath.Join(root, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteFile(root, "d", []string{"x"}, false, true); err == nil {
		t.Error("overwrote a directory")
	}
}

func TestReadAndWritePath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.txt")
	if _, err := WritePath(p, []string{"a", "b"}, false, true); err != nil {
		t.Fatal(err)
	}
	if f, err := ReadPath(p); err != nil || len(f.Lines) != 2 || f.Path != p {
		t.Fatalf("%+v %v", f, err)
	}
	if _, err := ReadPath("a.txt"); err == nil {
		t.Error("read a relative path")
	}
	if _, err := WritePath("a.txt", nil, false, false); err == nil {
		t.Error("wrote a relative path")
	}
	if _, err := ReadPath(filepath.Dir(p)); err == nil {
		t.Error("read a folder")
	}
}

func TestWriteFileFollowsSymlinkChainsAndKeepsTargetMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on windows")
	}
	root := t.TempDir()
	write(t, root, "real/file.go", "package old\n")
	target := filepath.Join(root, "real", "file.go")
	if err := os.Chmod(target, 0o751); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real/file.go", filepath.Join(root, "first")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("first", filepath.Join(root, "second")); err != nil {
		t.Fatal(err)
	}

	want := "package changed\n"
	v, err := WriteFile(root, "second", []string{"package changed"}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	for link, want := range map[string]string{"first": "real/file.go", "second": "first"} {
		if got, err := os.Readlink(filepath.Join(root, link)); err != nil || got != want {
			t.Fatalf("link %s = %q, %v; want %q", link, got, err, want)
		}
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != want {
		t.Fatalf("target = %q, %v", got, err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o751 {
		t.Fatalf("target mode = %v, want 0751", info.Mode().Perm())
	}
	if now, err := Current(filepath.Join(root, "second"), v); err != nil || now != v {
		t.Fatalf("version through link = %+v, %v; want %+v", now, err, v)
	}
}

func TestWriteFileFollowsWorkspaceLinkOutsideRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on windows")
	}
	root, outside := t.TempDir(), t.TempDir()
	target := filepath.Join(outside, "shared.txt")
	if err := os.WriteFile(target, []byte("before\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "shared.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(root, "shared.txt"); err != nil {
		t.Fatalf("read through outside link: %v", err)
	}
	if _, err := WriteFile(root, "shared.txt", []string{"after"}, false, true); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "after\n" {
		t.Fatalf("target = %q, %v", got, err)
	}
	if got, err := os.Readlink(link); err != nil || got != target {
		t.Fatalf("link = %q, %v", got, err)
	}
}

func TestWritePathCreatesDanglingLinkTargetAndRejectsMissingDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on windows")
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "existing"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "new.txt")
	if err := os.Symlink("existing/new.txt", link); err != nil {
		t.Fatal(err)
	}
	if _, err := WritePath(link, []string{"created"}, false, true); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "existing", "new.txt")); err != nil || string(got) != "created\n" {
		t.Fatalf("target = %q, %v", got, err)
	}
	if got, err := os.Readlink(link); err != nil || got != "existing/new.txt" {
		t.Fatalf("link = %q, %v", got, err)
	}

	bad := filepath.Join(root, "bad.txt")
	if err := os.Symlink("missing/file.txt", bad); err != nil {
		t.Fatal(err)
	}
	if _, err := WritePath(bad, []string{"no"}, false, true); err == nil {
		t.Fatal("wrote through a link whose target directory is missing")
	}
	if got, err := os.Readlink(bad); err != nil || got != "missing/file.txt" {
		t.Fatalf("failed write changed link to %q: %v", got, err)
	}
}

func TestWritePathRejectsSymlinkLoop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on windows")
	}
	root := t.TempDir()
	if err := os.Symlink("b", filepath.Join(root, "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a", filepath.Join(root, "b")); err != nil {
		t.Fatal(err)
	}
	if _, err := WritePath(filepath.Join(root, "a"), []string{"no"}, false, true); err == nil || !strings.Contains(strings.ToLower(err.Error()), "loop") {
		t.Fatalf("loop error = %v", err)
	}
}

func TestVersions(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.txt")
	os.WriteFile(p, []byte("one\n"), 0o644)
	f, err := ReadPath(p)
	if err != nil || !f.Version.Known() {
		t.Fatal(f.Version, err)
	}
	now, err := Current(p, f.Version)
	if err != nil || now != f.Version {
		t.Fatalf("unchanged: %+v %v", now, err)
	}
	// Touched, the content the same.
	later := f.Version.Mod.Add(time.Hour)
	os.Chtimes(p, later, later)
	if now, _ = Current(p, f.Version); !now.Same(f.Version) || !now.Mod.Equal(later) {
		t.Fatalf("touched: %+v", now)
	}
	w, err := WritePath(p, []string{"two"}, false, true)
	if err != nil || w.Same(f.Version) {
		t.Fatalf("written: %+v %v", w, err)
	}
	if now, _ = Current(p, w); now != w {
		t.Fatalf("the version written is not the file's: %+v, %+v", now, w)
	}
	if now, _ = Current(p, f.Version); !now.Same(w) {
		t.Fatal("a change went unseen")
	}
	os.Remove(p)
	if now, err = Current(p, w); err != nil || !now.Gone || now.Same(w) {
		t.Fatalf("gone: %+v %v", now, err)
	}
	if (Version{}).Known() {
		t.Error("the zero version is known")
	}
}
