package app

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/testwait"
)

// startedRoots records the root each language server process is started in.
func startedRoots(mu *sync.Mutex, roots *[]string) testOption {
	return func(d *deps) {
		start := d.lspFactory
		d.lspFactory = func(command string, args []string, root string) (lsp.Process, error) {
			mu.Lock()
			*roots = append(*roots, root)
			mu.Unlock()
			return start(command, args, root)
		}
	}
}

// A file in an added folder is served by a server rooted at that folder,
// not at the workspace's root (gopls rooted elsewhere loads it ad hoc: its
// imports are "not in GOROOT"); removing the folder stops that server and
// its open tabs go to the workspace's.
func TestLanguageServerServesAnAddedFolderFromItsRoot(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	var mu sync.Mutex
	var roots []string
	root := languageFixture(t)
	lib := realPath(restoreRoot(t, map[string]string{
		"go.mod": "module example.com/lib\n\ngo 1.26.0\n",
		"lib.go": "package lib\nconst Name = \"lib\"\n",
	}))
	d := launch(t, root, withLanguageServer(fake), startedRoots(&mu, &roots))
	d.Resize(160, 40)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mAddFolder})
	d.Answer(flatte.DialogResult{Paths: []string{lib}})
	d.Settle()

	openVia(t, d, false, lib+"/lib.go")
	fake.WaitFor(t, "textDocument/didOpen", 1)
	inLib := serviceKey{root: lib, lang: "go"}
	svc := s.servers.services[inLib]
	if svc == nil || s.servers.docs[lib+"/lib.go"].key != inLib {
		t.Fatalf("lib.go is not served from its folder: services %v, doc %+v", keysOf(s.servers.services), s.servers.docs[lib+"/lib.go"])
	}
	openMain(t, d)
	fake.WaitFor(t, "textDocument/didOpen", 2)
	inRoot := serviceKey{root: s.rootAbs(), lang: "go"}
	if s.servers.services[inRoot] == nil || s.servers.docs["main.go"].key != inRoot || len(s.servers.services) != 2 {
		t.Fatalf("main.go is not served from the workspace: services %v", keysOf(s.servers.services))
	}
	mu.Lock()
	if !slices.Contains(roots, lib) || !slices.Contains(roots, s.rootAbs()) {
		t.Errorf("servers started in %v", roots)
	}
	mu.Unlock()
	// Requests for its file go to its server.
	if got := s.servingService(s.files[lib+"/lib.go"]); got != svc {
		t.Fatal("lib.go's requests do not go to its folder's server")
	}

	pick(t, d, treeRowPrefix+lib, "Remove from Files")
	d.Settle()
	if s.servers.services[inLib] != nil {
		t.Fatalf("the removed folder's server still runs: %v", keysOf(s.servers.services))
	}
	testwait.Recv(t, svc.service.Done(), "the removed folder's server to stop")
	if s.servers.docs[lib+"/lib.go"].key != inRoot {
		t.Fatalf("lib.go's tab is not served by the workspace's server: %+v", s.servers.docs[lib+"/lib.go"])
	}
}

func keysOf(m map[serviceKey]*languageService) []serviceKey {
	out := make([]serviceKey, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// With the real gopls: Penne launched in one folder, a Go module added
// beside it. Its file type-checks against its module (the error planted in
// it, which needs the import resolved, is reported) and no import is
// "not in GOROOT", as when gopls was rooted at the launch folder.
func TestGoplsServesAnAddedModule(t *testing.T) {
	if _, _, ok := lsp.FindServer("go"); !ok {
		t.Skip("gopls is not installed")
	}
	t.Parallel()
	root := restoreRoot(t, map[string]string{"notes.txt": "elsewhere\n"})
	mod := realPath(restoreRoot(t, map[string]string{
		"go.mod":      "module example.com/added\n\ngo 1.26.0\n",
		"sub/sub.go":  "package sub\n\nconst Name = \"sub\"\n",
		"main/app.go": "package main\n\nimport \"example.com/added/sub\"\n\nvar n int = sub.Name\n\nfunc main() { _ = n }\n",
	}))
	d := launch(t, root, realLanguageServer)
	d.Resize(160, 40)
	s := d.State()
	s.addFolder(mod, "", flatte.Effects[State]{})
	d.Settle()
	openVia(t, d, false, mod+"/main/app.go")
	f := s.currentFile().openFile
	deadline := time.Now().Add(60 * time.Second)
	planted := func() bool {
		return slices.ContainsFunc(f.diagnostics.items, func(d diagnostic) bool { return strings.Contains(d.message, "cannot use sub.Name") })
	}
	for !planted() {
		if time.Now().After(deadline) {
			t.Fatalf("gopls did not type-check the added module's file: %+v", f.diagnostics.items)
		}
		time.Sleep(10 * time.Millisecond)
		d.Settle()
	}
	for _, item := range f.diagnostics.items {
		if strings.Contains(item.message, "GOROOT") {
			t.Errorf("an import is not found: %s", item.message)
		}
	}
}
