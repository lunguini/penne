package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/workspace"
)

// Files that change without being open are told of, once and as what
// happened to them; what a server did not ask for, what was there already,
// and what only came to be listed are not.
func TestServersHearOfFilesThatAreNotOpen(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Watch = []string{"**/*.{go,mod}"}
	root := languageFixture(t)
	old := time.Now().Add(-time.Hour)
	write := func(name, text string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"closed.go", "gone.go", "sub/deep.go", "go.mod", "notes.txt"} {
		write(name, "package main\n")
	}
	if err := filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, old, old)
	}); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, withLanguageServer(fake))
	d.Resize(160, 40)
	openMain(t, d)
	fake.WaitFor(t, "registered", 1)
	for range 3 {
		tick(d)
	}
	told := func(n int) []string {
		t.Helper()
		var params protocol.DidChangeWatchedFilesParams
		if err := protocol.Unmarshal(fake.WaitFor(t, "workspace/didChangeWatchedFiles", n).Params, &params); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, ch := range params.Changes {
			_, name, _ := strings.Cut(filepath.ToSlash(ch.URI.FsPath()), filepath.ToSlash(filepath.Base(root))+"/")
			out = append(out, map[protocol.FileChangeType]string{1: "+", 2: "~", 3: "-"}[ch.Type]+name)
		}
		return out
	}
	if n := len(fake.Messages("workspace/didChangeWatchedFiles")); n != 0 {
		t.Fatalf("told of %v before anything changed", told(1))
	}
	write("closed.go", "package main // changed\n")
	write("sub/deep.go", "package main // changed\n")
	write("sub/more/new.go", "package more\n")
	write("go.mod", "module changed\n")
	write("notes.txt", "changed\n")
	if err := os.Remove(filepath.Join(root, "gone.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(root, "sub", "more", "new.go"), old, old); err != nil { // moved here
		t.Fatal(err)
	}
	tick(d)
	if got, want := told(1), []string{"~closed.go", "~go.mod", "-gone.go", "~sub/deep.go", "+sub/more/new.go"}; !slices.Equal(got, want) {
		t.Fatalf("told of %v, want %v", got, want)
	}
	for range 3 {
		tick(d)
	}
	if n := len(fake.Messages("workspace/didChangeWatchedFiles")); n != 1 {
		t.Fatalf("told %d times: %v", n, told(2))
	}
}

// A folder read later lists files that were there all along.
func TestAFolderReadLaterHasNoNewFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	fake := lsptest.New()
	fake.Watch = []string{"**/*.go"}
	service := lsp.NewService(lsp.Server{Command: "x"}, root, func(string, []string, string) (lsp.Process, error) { return fake.Start("", nil, "") })
	go service.Run(t.Context(), func(lsp.Event) {})
	fake.WaitFor(t, "registered", 1)
	file := func(path string) workspace.Entry { return workspace.Entry{Name: filepath.Base(path), Path: path} }
	stat := func(string) workspace.FileStamp { return workspace.FileStamp{Exists: true, Size: 1} }
	l := serverLook{svc: &languageService{service: service}, files: watchedFiles{watches: service.Watches()}, first: true}
	look := func(entries ...workspace.Entry) []lsp.FileChange {
		t.Helper()
		l.changes = nil
		if err := l.look(t.Context(), stat, nil, []listedTree{{root, workspace.Entry{Children: entries}}}); err != nil {
			t.Fatal(err)
		}
		l.first = false
		return l.changes
	}
	dir := workspace.Entry{Name: "lib", Path: "lib", Dir: true, Pending: true}
	if got := look(file("a.go"), dir); len(got) != 0 {
		t.Fatalf("the first look: %v", got)
	}
	dir.Pending, dir.Children = false, []workspace.Entry{file("lib/b.go")}
	if got := look(file("a.go"), dir); len(got) != 0 {
		t.Fatalf("the folder read: %v", got)
	}
	dir.Children = append(slices.Clone(dir.Children), file("lib/c.go"))
	if got := look(file("a.go"), dir); len(got) != 1 || got[0] != (lsp.FileChange{Path: filepath.Join(root, "lib", "c.go"), Kind: lsp.FileCreated}) {
		t.Fatalf("a new file in it: %v", got)
	}
	dir.Pending, dir.Children = true, nil
	if got := look(file("a.go"), dir); len(got) != 0 {
		t.Fatalf("no longer read, its files are not gone: %v", got)
	}
}
