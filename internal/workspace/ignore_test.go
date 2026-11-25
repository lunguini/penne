package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// ignoreFixture is a tree whose ignore rules exercise anchoring, dir-only
// patterns, negation, nested .gitignore files, comments, CRLF, and
// .git/info/exclude.
var ignoreFixture = map[string]string{
	".gitignore":                "# build output\r\n*.log\n!keep.log\n/build/\nnode_modules\ndocs/*.tmp\nlogs/\n\n",
	"a.log":                     "",
	"keep.log":                  "",
	"build/out.bin":             "",
	"src/build/x.go":            "", // /build/ is anchored to the root
	"node_modules/pkg/index.js": "",
	"src/node_modules/y.js":     "",
	"docs/a.tmp":                "",
	"docs/b.md":                 "",
	"logs":                      "", // a file: dir-only "logs/" must not match it
	"src/.gitignore":            "generated/\n*.gen.go\n!keep.gen.go\n",
	"src/generated/z.go":        "",
	"src/m.gen.go":              "",
	"src/keep.gen.go":           "",
	"src/main.go":               "",
	"secret.txt":                "",
	"notes/secret.txt":          "",
	".git/info/exclude":         "/secret.txt\n",
}

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		write(t, root, rel, content)
	}
	return root
}

// listing splits a scanned tree as git reports it: visible files, and
// ignored entries (ignored files, and ignored directories with a trailing
// slash, not descended into).
func listing(e Entry) (visible, ignored []string) {
	var walk func(Entry)
	walk = func(e Entry) {
		for _, c := range e.Children {
			switch {
			case c.Ignored && c.Dir:
				ignored = append(ignored, c.Path+"/")
			case c.Ignored:
				ignored = append(ignored, c.Path)
			case c.Dir:
				walk(c)
			default:
				visible = append(visible, c.Path)
			}
		}
	}
	walk(e)
	sort.Strings(visible)
	sort.Strings(ignored)
	return visible, ignored
}

func TestScanHonorsIgnoreRules(t *testing.T) {
	root := writeTree(t, ignoreFixture)
	tree, err := Scan(root, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		".gitignore", "docs/b.md", "keep.log", "logs", "notes/secret.txt",
		"src/.gitignore", "src/build/x.go", "src/keep.gen.go", "src/main.go",
	}
	visible, ignored := listing(tree.Root)
	if !reflect.DeepEqual(visible, want) {
		t.Fatalf("visible = %v\nwant      %v", visible, want)
	}
	wantIgnored := []string{"a.log", "build/", "docs/a.tmp", "node_modules/", "secret.txt", "src/generated/", "src/m.gen.go", "src/node_modules/"}
	if !reflect.DeepEqual(ignored, wantIgnored) {
		t.Fatalf("ignored = %v\nwant      %v", ignored, wantIgnored)
	}
	if tree.Ignored != len(wantIgnored) {
		t.Fatalf("Tree.Ignored = %d, want %d", tree.Ignored, len(wantIgnored))
	}
	// Ignored directories are listed but not read.
	for _, c := range tree.Root.Children {
		if c.Name == "node_modules" && (!c.Pending || c.Children != nil) {
			t.Fatalf("node_modules = %+v, want pending with no children", c)
		}
	}
}

// TestScanMatchesGit compares the scan with git's own view of the same
// tree, so the semantics are pinned to git rather than to our reading of
// the docs.
func TestScanMatchesGit(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	root := writeTree(t, ignoreFixture)
	// git init must not clobber the fixture's .git/info/exclude.
	exclude, _ := os.ReadFile(filepath.Join(root, ".git", "info", "exclude"))
	cmd := exec.Command(gitBin, "init", "-q", root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("git init: %v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), exclude, 0o644); err != nil {
		t.Fatal(err)
	}
	gitList := func(args ...string) []string {
		base := []string{"-C", root, "-c", "core.excludesFile=/dev/null", "ls-files", "--others", "--exclude-standard"}
		out, err := exec.Command(gitBin, append(base, args...)...).Output()
		if err != nil {
			t.Fatalf("git ls-files %v: %v", args, err)
		}
		l := strings.Fields(string(out))
		sort.Strings(l)
		return l
	}
	gitFiles := gitList()
	gitIgnored := gitList("--ignored", "--directory")
	tree, err := Scan(root, 0)
	if err != nil {
		t.Fatal(err)
	}
	visible, ignored := listing(tree.Root)
	if !reflect.DeepEqual(visible, gitFiles) {
		t.Fatalf("visible = %v\ngit     = %v", visible, gitFiles)
	}
	if !reflect.DeepEqual(ignored, gitIgnored) {
		t.Fatalf("ignored = %v\ngit     = %v", ignored, gitIgnored)
	}
}

func TestReadPatternsMissingFileFailsOpen(t *testing.T) {
	if ps := readPatterns(filepath.Join(t.TempDir(), "nope"), nil); ps != nil {
		t.Fatalf("patterns = %v", ps)
	}
}

func TestReadPatternsSmallFileAllocation(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".gitignore", "*.tmp\n")
	path := filepath.Join(root, ".gitignore")
	const reads = 16
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range reads {
		if ps := readPatterns(path, nil); len(ps) != 1 {
			t.Fatalf("patterns = %v", ps)
		}
	}
	runtime.ReadMemStats(&after)
	if allocated := (after.TotalAlloc - before.TotalAlloc) / reads; allocated > maxIgnoreBytes/4 {
		t.Errorf("allocated %d bytes per small ignore file", allocated)
	}
}

func TestScanDirListsIgnoredDirectoryOneLevel(t *testing.T) {
	root := writeTree(t, ignoreFixture)
	write(t, root, "node_modules/b.js", "")
	write(t, root, "node_modules/.bin/run", "")
	kids, truncated, err := ScanDir(root, "node_modules", 0)
	if err != nil || truncated {
		t.Fatalf("err=%v truncated=%v", err, truncated)
	}
	var names []string
	for _, k := range kids {
		names = append(names, k.Path)
		if !k.Ignored {
			t.Errorf("%s not marked ignored", k.Path)
		}
		if k.Dir && (!k.Pending || k.Children != nil) {
			t.Errorf("%s: subdirectory should be pending and unread: %+v", k.Path, k)
		}
	}
	want := []string{"node_modules/.bin", "node_modules/pkg", "node_modules/b.js"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("children = %v, want %v", names, want)
	}
	if _, _, err := ScanDir(root, "../x", 0); err == nil {
		t.Error("escaping path accepted")
	}
	if _, _, err := ScanDir(root, "a.log", 0); err == nil {
		t.Error("file accepted as a directory")
	}
	if kids, truncated, _ := ScanDir(root, "node_modules", 1); len(kids) != 1 || !truncated {
		t.Errorf("limit 1: %d children, truncated=%v", len(kids), truncated)
	}
}
