package lsp

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/testwait"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// A server is asked about a move of the files it follows and no other, with
// the file open on it for as long as the question takes, and is told of
// what was made, moved and removed.
func TestAServerFollowsTheFilesItAskedFor(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Follows, fake.FollowsFolders = []string{"**/*.{ts,js}"}, []string{"**"}
	var importer string
	fake.WillRename = func(_ context.Context, params *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
		opened := func() int { return len(fake.Messages("textDocument/didOpen")) }
		testwait.Until(t, "the file opened", func() bool { return opened() > 0 }) // it came first, and may be handled beside this
		if n := opened(); n != 1 {
			t.Errorf("asked with %d documents opened", n)
		}
		return &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{uri.URI(importer): {{Range: protoRange(0, 1, 0, 4), NewText: "new"}}}}, nil
	}
	service, _, events := startService(t, fake)
	waitEvent(t, events, EventReady)
	importer = uri.File(filepath.Join(service.root, "main.ts")).String()
	writeTree(t, service.root, map[string]string{"a.ts": "let a\n", "main.ts": "\n"})
	at := func(name string) string { return filepath.Join(service.root, name) }
	move := FileMove{From: at("a.ts"), To: at("lib/b.ts")}
	edit, err := service.WillMove(t.Context(), move, ShownFile{Path: move.From, Language: "typescript"})
	if err != nil || len(edit.Files) != 1 || edit.Files[0].URI != importer || edit.Files[0].Edits[0].NewText != "new" {
		t.Fatalf("the edits = %+v, %v", edit, err)
	}
	fake.WaitFor(t, "textDocument/didClose", 1)
	if _, err := service.WillMove(t.Context(), FileMove{From: at("a.txt"), To: at("b.txt")}, ShownFile{}); !errors.Is(err, ErrMovesUnsupported) {
		t.Errorf("a file it does not follow: %v", err)
	}
	if _, err := service.WillMove(t.Context(), FileMove{From: at("a"), To: at("b"), Dir: true}, ShownFile{}); err != nil && !strings.Contains(err.Error(), "documents") {
		t.Errorf("a folder: %v", err)
	}

	service.FilesDone(FileOperation{Kind: FileCreated, FileMove: FileMove{To: at("n.txt")}}, FileOperation{Kind: FileCreated, FileMove: FileMove{To: at("n.ts")}},
		FileOperation{Kind: FileChanged, FileMove: move}, FileOperation{Kind: FileDeleted, FileMove: FileMove{From: at("gone"), Dir: true}})
	var made protocol.CreateFilesParams
	decode(t, fake.WaitFor(t, "workspace/didCreateFiles", 1), &made)
	var moved protocol.RenameFilesParams
	decode(t, fake.WaitFor(t, "workspace/didRenameFiles", 1), &moved)
	var gone protocol.DeleteFilesParams
	decode(t, fake.WaitFor(t, "workspace/didDeleteFiles", 1), &gone)
	if len(made.Files) != 1 || !strings.HasSuffix(made.Files[0].URI, "/n.ts") || moved.Files[0] != move.wire() || !strings.HasSuffix(gone.Files[0].URI, "/gone") {
		t.Errorf("told of %+v, %+v, %+v", made, moved, gone)
	}
}

// A document lent for a question is the editor's once it opens it, with the
// editor's text, and stays open after.
func TestALentDocumentBecomesTheEditors(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	service, _, events := startService(t, fake)
	waitEvent(t, events, EventReady)
	writeTree(t, service.root, map[string]string{"a.ts": "disk\n"})
	path := filepath.Join(service.root, "a.ts")
	back, version := service.lend(ShownFile{Path: path, Language: "typescript"})
	u := uri.File(path).String()
	if _, err := service.whenSynced(t.Context(), u, version); err != nil {
		t.Fatal(err)
	}
	service.Sync(u, "typescript", buffer.FromString("typed\n"), 1)
	back()
	var open protocol.DidOpenTextDocumentParams
	decode(t, fake.WaitFor(t, "textDocument/didOpen", 2), &open)
	if open.TextDocument.Text != "typed\n" {
		t.Errorf("the server has %q", open.TextDocument.Text)
	}
	service.Sync(u, "typescript", buffer.FromString("typed more\n"), 2)
	fake.WaitFor(t, "textDocument/didChange", 1)
	if n := len(fake.Messages("textDocument/didClose")); n != 1 {
		t.Errorf("closed %d times", n)
	}
}

// What two servers change in one place is changed once, as the first says.
func TestEditsOfTwoServersOnTheSameImport(t *testing.T) {
	t.Parallel()
	at := func(from, to uint32) Range {
		return Range{Start: Position{Character: from}, End: Position{Character: to}}
	}
	one := WorkspaceEdit{Files: []FileEdit{{URI: "file:///a", Edits: []TextEdit{{at(5, 9), "@/x"}, {at(20, 20), "+"}}}}}
	two := WorkspaceEdit{Files: []FileEdit{{URI: "file:///a", Edits: []TextEdit{{at(5, 9), "@/x"}, {at(4, 9), "../x"}, {at(30, 31), "z"}}}, {URI: "file:///b", Edits: []TextEdit{{at(0, 1), "b"}}}}}
	got := MergeEdits([]WorkspaceEdit{one, two})
	if len(got.Files) != 2 || !slices.Equal(got.Files[0].Edits, []TextEdit{{at(5, 9), "@/x"}, {at(20, 20), "+"}, {at(30, 31), "z"}}) {
		t.Errorf("%+v", got)
	}
}

// realService runs a server that is installed on root, for as long as the
// test.
func realService(t *testing.T, server Server, root string) (*Service, context.Context) {
	t.Helper()
	service := NewService(server, root, StartProcess)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	go service.Run(ctx, func(Event) {})
	t.Cleanup(func() { cancel(); <-service.Done() })
	return service, ctx
}

// applied is the project at root with edit made in its files.
func applied(t *testing.T, edit WorkspaceEdit) {
	t.Helper()
	for _, f := range edit.Files {
		path := uri.URI(f.URI).FsPath()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := buffer.FromString(string(data))
		edits := slices.Clone(f.Edits)
		slices.SortFunc(edits, func(a, b TextEdit) int {
			if b.Range.Start.before(a.Range.Start) {
				return -1
			}
			return 1
		})
		for _, e := range edits {
			text, _ = text.Replace(TextPos(text, e.Range.Start), TextPos(text, e.Range.End), e.NewText)
		}
		if err := os.WriteFile(path, []byte(text.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// A folder of Go packages moves with its imports and names through the real
// gopls, the packages in it too, and the module still builds.
func TestGoplsMovesAFolderOfPackages(t *testing.T) {
	config, path, ok := FindServer("go")
	if !ok {
		t.Skip("gopls is not installed")
	}
	config.Command = path
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, root, map[string]string{
		"go.mod":              "module example.com/shop\n\ngo 1.26\n",
		"store/store.go":      "// Package store sells.\npackage store\n\nimport \"example.com/shop/store/deep\"\n\nfunc Total() int { return deep.One }\n",
		"store/store_test.go": "package store_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/shop/store\"\n)\n\nfunc TestTotal(*testing.T) { store.Total() }\n",
		"store/deep/deep.go":  "package deep\n\nconst One = 1\n",
		"store/tool/main.go":  "package main\n\nimport \"example.com/shop/store\"\n\nfunc main() { println(store.Total()) }\n",
		"cmd/main.go":         "package main\n\nimport (\n\t\"example.com/shop/store\"\n\t\"example.com/shop/store/deep\"\n)\n\nfunc main() { println(store.Total(), deep.One) }\n",
	})
	service, ctx := realService(t, config, root)
	at := func(name string) string { return filepath.Join(root, filepath.FromSlash(name)) }
	move := FileMove{From: at("store"), To: at("internal/shelf"), Dir: true}
	edit, err := service.WillMove(ctx, move, ShownFile{})
	if err != nil {
		t.Fatal(err)
	}
	applied(t, edit)
	if err := os.MkdirAll(at("internal"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(move.From, move.To); err != nil {
		t.Fatal(err)
	}
	vet := exec.CommandContext(ctx, "go", "vet", "./...")
	vet.Dir, vet.Env = root, append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod")
	if out, err := vet.CombinedOutput(); err != nil {
		main, _ := os.ReadFile(at("cmd/main.go"))
		t.Errorf("%v\n%s\n%s", err, out, main)
	}

	writeTree(t, root, map[string]string{"go-kit/kit.go": "package kit\n"})
	service.FilesChanged([]FileChange{{Path: at("go-kit/kit.go"), Kind: FileCreated}})
	if _, err := service.WillMove(ctx, FileMove{From: at("go-kit"), To: at("lib/go-kit"), Dir: true}, ShownFile{}); err == nil || !strings.HasPrefix(err.Error(), "go-kit: ") {
		t.Errorf("a package not named as its folder: %v", err)
	}
	for _, c := range []struct {
		move FileMove
		want error
	}{
		{FileMove{From: at("cmd"), To: at("bin"), Dir: true}, ErrMovesUnsupported},
		{FileMove{From: at("cmd/main.go"), To: at("cmd/run.go")}, ErrMovesUnsupported},
		{FileMove{From: at("cmd/main.go"), To: at("main.go")}, ErrMovesUnsupported},
		{FileMove{From: at("internal/shelf"), To: filepath.Join(filepath.Dir(root), "shelf"), Dir: true}, errGoOtherModule},
	} {
		if _, err := service.WillMove(ctx, c.move, ShownFile{}); !errors.Is(err, c.want) {
			t.Errorf("%s to %s: %v, want %v", c.move.From, c.move.To, err, c.want)
		}
	}
}

// The real TypeScript server mends imports with no file of the project open
// before, and leaves none open.
func TestTypeScriptMendsImports(t *testing.T) {
	config, path, ok := FindServer("typescript")
	if !ok {
		t.Skip("typescript-language-server is not installed")
	}
	config.Command = path
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, root, map[string]string{
		"tsconfig.json": `{"compilerOptions": {"module": "esnext", "moduleResolution": "bundler", "strict": true}, "include": ["src"]}`,
		"src/main.ts":   "import { total } from './cart'\nconsole.log(total)\n",
		"src/cart.ts":   "import { tax } from './tax'\nexport const total = tax\n",
		"src/tax.ts":    "export const tax = 1\n",
	})
	service, ctx := realService(t, config, root)
	from := filepath.Join(root, "src", "cart.ts")
	edit, err := service.WillMove(ctx, FileMove{From: from, To: filepath.Join(root, "src", "shop", "basket.ts")}, ShownFile{Path: from, Language: "typescript"})
	if err != nil {
		t.Skipf("no TypeScript to run: %v", err)
	}
	applied(t, edit)
	for name, want := range map[string]string{"src/main.ts": "from './shop/basket'", "src/cart.ts": "from '../tax'"} {
		if text, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(name))); !strings.Contains(string(text), want) {
			t.Errorf("%s: %q lacks %s", name, text, want)
		}
	}
}

// A server that names nothing while it loads the project is asked again until
// it has; a quiet one's word is taken, and one still at it says so.
func TestAMoveWaitsForAServerThatLoads(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T) (*Service, *lsptest.Server, *atomic.Bool, FileMove) {
		fake := lsptest.New()
		fake.Follows = []string{"**/*.rs"}
		loaded := &atomic.Bool{}
		var root string
		fake.WillRename = func(context.Context, *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
			if !loaded.Load() {
				return nil, nil //nolint:nilnil // as rust-analyzer answers
			}
			return &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{uri.File(filepath.Join(root, "main.rs")): {{Range: protoRange(0, 4, 0, 8), NewText: "new"}}}}, nil
		}
		service, _, events := startService(t, fake)
		root = service.root
		writeTree(t, root, map[string]string{"cart.rs": "\n", "main.rs": "mod cart;\n"})
		waitEvent(t, events, EventReady)
		return service, fake, loaded, FileMove{From: filepath.Join(root, "cart.rs"), To: filepath.Join(root, "new.rs")}
	}
	work := func(t *testing.T, fake *lsptest.Server, service *Service, kind string, n int) {
		t.Helper()
		if err := fake.Progress(t.Context(), "load", kind, "Loading", "", -1); err != nil {
			t.Fatal(err)
		}
		testwait.Until(t, "the word of it", func() bool { return len(service.Progress()) == n })
	}
	slowStart := func(service *Service) { // however late the first word of it is
		service.mu.Lock()
		defer service.mu.Unlock()
		service.restsAfter, service.rested = time.Hour, false
	}
	t.Run("loads", func(t *testing.T) {
		t.Parallel()
		service, fake, loaded, move := start(t)
		slowStart(service)
		work(t, fake, service, "begin", 1)
		go func() {
			fake.WaitFor(t, "workspace/willRenameFiles", 2)
			loaded.Store(true)
		}()
		if edit, err := service.WillMove(t.Context(), move, ShownFile{Path: move.From, Language: "rust"}); err != nil || len(edit.Files) != 1 {
			t.Errorf("got %+v, %v", edit, err)
		}
	})
	t.Run("quiet", func(t *testing.T) {
		t.Parallel()
		service, fake, _, move := start(t)
		work(t, fake, service, "begin", 1)
		work(t, fake, service, "end", 0)
		if edit, err := service.WillMove(t.Context(), move, ShownFile{}); err != nil || len(edit.Files) != 0 {
			t.Errorf("got %+v, %v", edit, err)
		}
		n := len(fake.Messages("workspace/willRenameFiles"))
		if _, err := service.WillMove(t.Context(), move, ShownFile{}); err != nil || len(fake.Messages("workspace/willRenameFiles")) != n+1 {
			t.Errorf("asked more than once of a server at rest: %v", err)
		}
	})
	t.Run("never done", func(t *testing.T) {
		t.Parallel()
		service, fake, _, move := start(t)
		slowStart(service)
		work(t, fake, service, "begin", 1)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := service.WillMove(ctx, move, ShownFile{}); err == nil || !strings.Contains(err.Error(), "Loading") {
			t.Errorf("got %v", err)
		}
	})
}

// A server that hears late of a file moved just before, and still names it
// where it was, is asked again.
func TestAMoveIsAskedAgainOfAServerBehindTheFiles(t *testing.T) {
	t.Parallel()
	for _, hears := range []bool{true, false} {
		fake := lsptest.New()
		fake.Follows = []string{"**/*.ts"}
		var root string
		fake.WillRename = func(context.Context, *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
			changes, names := map[uri.URI][]protocol.TextEdit{}, []string{"main.ts", "gone/main.ts"}
			if hears && len(fake.Messages("workspace/willRenameFiles")) > 1 {
				names = names[:1]
			}
			for _, name := range names {
				changes[uri.File(filepath.Join(root, name))] = []protocol.TextEdit{{Range: protoRange(0, 0, 0, 1), NewText: "new"}}
			}
			return &protocol.WorkspaceEdit{Changes: changes}, nil
		}
		service, _, events := startService(t, fake)
		root = service.root
		writeTree(t, root, map[string]string{"main.ts": "a\n", "cart.ts": "\n"})
		waitEvent(t, events, EventReady)
		ctx, cancel := context.WithTimeout(t.Context(), testwait.Deadline)
		edit, err := service.WillMove(ctx, FileMove{From: filepath.Join(root, "cart.ts"), To: filepath.Join(root, "new.ts")}, ShownFile{})
		cancel()
		if len(edit.Files) != 1 || strings.Contains(edit.Files[0].URI, "gone") {
			t.Errorf("got %+v", edit)
		}
		if hears != (err == nil) || !hears && !strings.Contains(err.Error(), "still names main.ts") {
			t.Errorf("hears %v: %v", hears, err)
		}
	}
}

// The real rust-analyzer mends a module's name, asked as it starts.
func TestRustAnalyzerFollowsAModule(t *testing.T) {
	if os.Getenv("PENNE_SERVERS_TRY") == "" {
		t.Skip("PENNE_SERVERS_TRY is not set")
	}
	server, path, ok := FindServer("rust")
	if !ok {
		t.Skip("rust-analyzer is not installed")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, root, map[string]string{
		"Cargo.toml":  "[package]\nname = \"shop\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
		"src/main.rs": "mod cart;\nfn main() { println!(\"{}\", cart::total()); }\n",
		"src/cart.rs": "pub fn total() -> i32 { 1 }\n",
	})
	server.Command = path
	service := NewService(server, root, StartProcess)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer func() { cancel(); <-service.Done() }()
	go service.Run(ctx, func(Event) {})
	from := filepath.Join(root, "src/cart.rs")
	edit, err := service.WillMove(ctx, FileMove{From: from, To: filepath.Join(root, "src/basket.rs")}, ShownFile{Path: from, Language: "rust"})
	if err != nil || len(edit.Files) != 1 || edit.Files[0].Edits[0].NewText != "basket" {
		t.Errorf("got %+v, %v", edit, err)
	}
}
