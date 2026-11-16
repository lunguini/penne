package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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

func filesOf(e Entry) []string {
	var out []string
	var walk func(Entry)
	walk = func(e Entry) {
		for _, c := range e.Children {
			if c.Dir {
				walk(c)
			} else {
				out = append(out, c.Path)
			}
		}
	}
	walk(e)
	sort.Strings(out)
	return out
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
	if got := filesOf(tree.Root); !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %v\nwant    %v", got, want)
	}
	// a.log, build/, node_modules/, src/node_modules/, docs/a.tmp,
	// src/generated/, src/m.gen.go, secret.txt
	if tree.Ignored != 8 {
		t.Fatalf("ignored = %d, want 8", tree.Ignored)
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
	cmd = exec.Command(gitBin, "-C", root, "-c", "core.excludesFile=/dev/null", "ls-files", "--others", "--exclude-standard")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	gitFiles := strings.Fields(string(out))
	sort.Strings(gitFiles)
	tree, err := Scan(root, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := filesOf(tree.Root); !reflect.DeepEqual(got, gitFiles) {
		t.Fatalf("scan = %v\ngit  = %v", got, gitFiles)
	}
}

func TestReadPatternsMissingFileFailsOpen(t *testing.T) {
	if ps := readPatterns(filepath.Join(t.TempDir(), "nope"), nil); ps != nil {
		t.Fatalf("patterns = %v", ps)
	}
}
