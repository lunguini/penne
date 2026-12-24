package main

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/penne/internal/remote"
)

func TestSplitPlace(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		arg       string
		there     []string
		path      string
		line, col int
	}{
		{"main.go", nil, "main.go", 0, 0},
		{"main.go:42", nil, "main.go", 42, 0},
		{"main.go:42:7", nil, "main.go", 42, 7},
		{"main.go:42:7:", nil, "main.go", 42, 7},
		{"main.go:42:", []string{"main.go"}, "main.go", 42, 0},
		{"main.go:", nil, "main.go:", 0, 0},
		{"main.go:x", nil, "main.go:x", 0, 0},
		{"main.go:-3", nil, "main.go:-3", 0, 0},
		{"main.go:+3", nil, "main.go:+3", 0, 0},
		{"main.go:0", nil, "main.go", 0, 0},
		{":12", nil, ":12", 0, 0},
		{"a:1:2:3", nil, "a:1", 2, 3},
		{"notes:12", []string{"notes:12"}, "notes:12", 0, 0},
		{"notes:12:3", []string{"notes:12"}, "notes:12", 3, 0},
		{"notes:12", []string{"notes", "notes:12"}, "notes:12", 0, 0},
		{`C:\src\main.go:42:7`, nil, `C:\src\main.go`, 42, 7},
		{`C:\src\main.go`, nil, `C:\src\main.go`, 0, 0},
		{"my file.txt:3", nil, "my file.txt", 3, 0},
		{"țară/ñ文.md:8:2", nil, "țară/ñ文.md", 8, 2},
		{"99999999999999999999.go:99999999999999999999", nil, "99999999999999999999.go:99999999999999999999", 0, 0},
	} {
		path, line, col := splitPlace(c.arg, func(p string) bool { return slices.Contains(c.there, p) })
		if path != c.path || line != c.line || col != c.col {
			t.Errorf("splitPlace(%q) = %q, %d, %d, want %q, %d, %d", c.arg, path, line, col, c.path, c.line, c.col)
		}
	}
	if runtime.GOOS == "windows" {
		if path, _, _ := splitPlace("C:12", func(string) bool { return false }); path != "C:12" {
			t.Errorf("a drive's file read as a line: %q", path)
		}
	}
}

func TestRequests(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	in := func(p string) string { return filepath.Join(dir, p) }
	file := func(p string, at ...int) remote.File {
		f := remote.File{Path: in(p)}
		if len(at) > 0 {
			f.Line = at[0]
		}
		if len(at) > 1 {
			f.Col = at[1]
		}
		return f
	}
	stdin := func() (string, error) { return in("stdin.txt"), nil }
	for line, want := range map[string]remote.Request{
		"":                               {Op: remote.Open, Files: []remote.File{file(".")}},
		"a.go:3 new.go":                  {Op: remote.Open, Files: []remote.File{file("a.go", 3), file("new.go")}},
		"+42 a.go b.go":                  {Op: remote.Open, Files: []remote.File{file("a.go", 42), file("b.go")}},
		"+42:7 a.go":                     {Op: remote.Open, Files: []remote.File{file("a.go", 42, 7)}},
		"a.go --wait":                    {Op: remote.Open, Wait: true, Files: []remote.File{file("a.go")}},
		"--wait ../x":                    {Op: remote.Open, Wait: true, Files: []remote.File{file("../x")}},
		"--wait -- --odd":                {Op: remote.Open, Wait: true, Files: []remote.File{file("--odd")}},
		"-":                              {Op: remote.Open, Files: []remote.File{file("stdin.txt")}},
		"--diff a.go:3 " + "b":           {Op: remote.Diff, Files: []remote.File{file("a.go:3"), file("b")}},
		"--wait --diff a b":              {Op: remote.Diff, Wait: true, Files: []remote.File{file("a"), file("b")}},
		"--merge l r base a.go":          {Op: remote.Merge, Wait: true, Files: []remote.File{file("l"), file("r"), file("base"), file("a.go")}},
		"review":                         {Op: remote.Review, Files: []remote.File{file(".")}},
		"review 1a2b":                    {Op: remote.Review, Session: "1a2b", Files: []remote.File{file(".")}},
		"./review":                       {Op: remote.Open, Files: []remote.File{file("review")}},
		"--diff " + os.DevNull + " a.go": {Op: remote.Diff, Files: []remote.File{{Path: os.DevNull}, file("a.go")}},
	} {
		got, err := readLine(line).request(dir, stdin)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("penne %s = %+v, %v, want %+v", line, got, err, want)
		}
	}
	for _, line := range []string{
		"--diff a", "--diff a b c", "--merge a b c", "--diff --merge a b", "--wait", "review a b", "review --wait",
		"a\x1b[2J", "a\u202eb", strings.Repeat("a ", remote.MaxFiles+1), strings.Repeat("a", 5000), "a\xffb",
	} {
		if got, err := readLine(line).request(dir, stdin); err == nil {
			t.Errorf("penne %.40q = %+v, want an error", line, got)
		}
	}
	if _, err := readLine("-").request(dir, func() (string, error) { return "", errors.New("x") }); err == nil {
		t.Error("stdin that cannot be read")
	}
}

func readLine(line string) asked {
	var a asked
	fs := flag.NewFlagSet("penne", flag.ContinueOnError)
	fs.BoolVar(&a.wait, "wait", false, "")
	fs.BoolVar(&a.diff, "diff", false, "")
	fs.BoolVar(&a.merge, "merge", false, "")
	a.args = parseArgs(fs, strings.FieldsFunc(line, func(r rune) bool { return r == ' ' }))
	return a
}

// One path that is there, and nothing else asked, opens as it always has.
func TestLone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	call := func(files ...remote.File) *remote.Call {
		return remote.Local(remote.Request{Op: remote.Open, Files: files})
	}
	if p, ok := (asked{}).lone(call(remote.File{Path: dir})); !ok || p != dir {
		t.Fatalf("a folder: %q %v", p, ok)
	}
	for name, c := range map[string]*remote.Call{
		"a line": call(remote.File{Path: dir, Line: 2}), "two": call(remote.File{Path: dir}, remote.File{Path: dir}),
		"a new file": call(remote.File{Path: filepath.Join(dir, "x")}),
	} {
		if _, ok := (asked{}).lone(c); ok {
			t.Errorf("%s is no lone path", name)
		}
	}
	if _, ok := (asked{wait: true}).lone(call(remote.File{Path: dir})); ok {
		t.Error("a wait is no lone path")
	}
}

func TestReadStdin(t *testing.T) {
	t.Parallel()
	p, err := readStdin(strings.NewReader("a\nb\n"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(p)) })
	b, _ := os.ReadFile(p)
	fi, err := os.Stat(p)
	if err != nil || string(b) != "a\nb\n" || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("%q %v %v", b, fi, err)
	}
}

func TestReviewText(t *testing.T) {
	t.Parallel()
	now := time.Now()
	r := remote.Reply{What: "Reviewing “Fix login”", Sessions: []remote.Session{
		{ID: "aaaaaaaa-1", Title: "Fix login", Agent: "Claude Code", Last: now},
		{ID: "bbbbbbbb-2", Title: "Add \x1b[31mtests", Agent: "Codex", Last: now.Add(-3 * time.Hour)},
	}}
	want := "Reviewing “Fix login”\nThe latest of 2 sessions here. The others:\n  penne review bbbbbbbb  Add tests (Codex, 3h ago)\n"
	if got := reviewText(r, "", now); got != want {
		t.Errorf("got %q", got)
	}
	if got := reviewText(r, "aaaa", now); got != "Reviewing “Fix login”\n" {
		t.Errorf("one chosen: %q", got)
	}
}
