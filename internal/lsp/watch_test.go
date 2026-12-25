package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sync"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/testwait"
)

func TestGlobRegexp(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		glob    string
		yes, no []string
	}{
		{"**/*.{go,mod,sum,work}", []string{"a.go", "x/y/a.go", "go.mod"}, []string{"a.txt", "a.go/b", "ago"}},
		{"*.go", []string{"a.go"}, []string{"x/a.go"}},
		{"src/**", []string{"src/a", "src/x/y"}, []string{"a", "lib/src/a"}},
		{"src/**/t?st.{j,t}s", []string{"src/test.js", "src/a/b/tost.ts"}, []string{"src/tst.js", "src/te/st.js"}},
		{"[!a-c]x[0-9]", []string{"dx1"}, []string{"ax1", "dxy"}},
		{"{a,b/{c,d}}.go", []string{"a.go", "b/d.go"}, []string{"b.go"}},
		{"a+(b).go", []string{"a+(b).go"}, []string{"aab.go"}},
	} {
		re, err := globRegexp(tc.glob)
		if err != nil {
			t.Errorf("%s: %v", tc.glob, err)
			continue
		}
		for _, path := range tc.yes {
			if !re.MatchString(path) {
				t.Errorf("%s does not match %s", tc.glob, path)
			}
		}
		for _, path := range tc.no {
			if re.MatchString(path) {
				t.Errorf("%s matches %s", tc.glob, path)
			}
		}
	}
}

// A registration names its files by a glob of the workspace's paths, of
// whole paths, or of a folder's, and which changes it wants.
func TestWatchesAreWhatTheServerRegistered(t *testing.T) {
	t.Parallel()
	root, other := t.TempDir(), t.TempDir()
	s := NewService(Server{}, root, nil)
	c := &client{folder: protocol.WorkspaceFolder{URI: uri.File(root)}}
	s.startWatches(c)
	if s.Watches() != nil || s.Watches().Match(filepath.Join(root, "a.go")) {
		t.Fatal("files watched that were not asked for")
	}
	options, err := json.Marshal(map[string]any{"watchers": []any{
		map[string]any{"globPattern": "**/*.go"},
		map[string]any{"globPattern": filepath.ToSlash(other) + "/*.mod", "kind": 2},
		map[string]any{"globPattern": map[string]any{"baseUri": string(uri.File(other)), "pattern": "sub/*.txt"}, "kind": 5},
		map[string]any{"globPattern": map[string]any{"baseUri": map[string]any{"uri": string(uri.File(other)), "name": "x"}, "pattern": "*.sum"}},
		map[string]any{"globPattern": 7},
	}})
	if err != nil {
		t.Fatal(err)
	}
	err = c.RegisterCapability(t.Context(), &protocol.RegistrationParams{Registrations: []protocol.Registration{
		{ID: "1", Method: protocol.MethodWorkspaceDidChangeWatchedFiles, RegisterOptions: options},
		{ID: "2", Method: "workspace/didChangeConfiguration"},
	}})
	if err != nil {
		t.Errorf("a registration Penne has no use for was refused, which ends some servers: %v", err)
	}
	w := s.Watches()
	for path, want := range map[string]protocol.WatchKind{
		filepath.Join(root, "x", "a.go"):     7,
		filepath.Join(root, "a.txt"):         0,
		filepath.Join(other, "a.go"):         0,
		filepath.Join(other, "go.mod"):       2,
		filepath.Join(other, "sub", "a.txt"): 5,
		filepath.Join(other, "go.sum"):       7,
	} {
		if got := w.kinds(path); got != want {
			t.Errorf("%s: kinds %d, want %d", path, got, want)
		}
	}
	if err := c.UnregisterCapability(t.Context(), &protocol.UnregistrationParams{Unregisterations: []protocol.Unregistration{{ID: "1", Method: protocol.MethodWorkspaceDidChangeWatchedFiles}}}); err != nil {
		t.Fatal(err)
	}
	if s.Watches().Match(filepath.Join(root, "a.go")) || !w.Match(filepath.Join(root, "a.go")) {
		t.Error("the files unregistered are still watched, or the watches handed out changed")
	}
}

// A checkout's thousands of files are one notification, each file once with
// what became of it in the end.
func TestABurstOfFileChangesIsOneNotification(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Watch = []string{"**/*.go"}
	root := t.TempDir()
	service := NewService(Server{Command: "x"}, root, func(string, []string, string) (Process, error) { return fake.Start("", nil, "") })
	ctx, cancel := context.WithCancel(t.Context())
	events := make(chan Event, 64)
	go service.Run(ctx, func(e Event) { events <- e })
	waitEvent(t, events, EventReady)
	fake.WaitFor(t, "registered", 1)
	var burst []FileChange
	for i := range 5000 {
		burst = append(burst, FileChange{filepath.Join(root, fmt.Sprintf("f%04d.go", i)), FileChanged}, FileChange{filepath.Join(root, fmt.Sprintf("f%04d.txt", i)), FileChanged})
	}
	service.mu.Lock() // three looks before the service comes to them
	service.changes = [][]FileChange{burst, {{filepath.Join(root, "f0000.go"), FileDeleted}, {filepath.Join(root, "new.go"), FileCreated}}, {{filepath.Join(root, "f0000.go"), FileCreated}, {filepath.Join(root, "new.go"), FileChanged}, {filepath.Join(root, "f0001.go"), FileDeleted}}}
	service.mu.Unlock()
	service.wakeWorker()
	var got protocol.DidChangeWatchedFilesParams
	decode(t, fake.WaitFor(t, "workspace/didChangeWatchedFiles", 1), &got)
	if len(got.Changes) != 5001 {
		t.Fatalf("%d changes", len(got.Changes))
	}
	kinds := map[string]protocol.FileChangeType{}
	for _, ch := range got.Changes {
		kinds[filepath.Base(ch.URI.FsPath())] = ch.Type
	}
	if kinds["f0000.go"] != protocol.FileChangeTypeChanged || kinds["f0001.go"] != protocol.FileChangeTypeDeleted || kinds["f0002.go"] != protocol.FileChangeTypeChanged || kinds["new.go"] != protocol.FileChangeTypeCreated {
		t.Errorf("kinds %v %v %v %v", kinds["f0000.go"], kinds["f0001.go"], kinds["f0002.go"], kinds["new.go"])
	}
	service.FilesChanged([]FileChange{{filepath.Join(root, "a.txt"), FileChanged}}) // not asked for
	service.FilesChanged([]FileChange{{filepath.Join(root, "a.go"), FileChanged}})
	decode(t, fake.WaitFor(t, "workspace/didChangeWatchedFiles", 2), &got)
	if len(got.Changes) != 1 || filepath.Base(got.Changes[0].URI.FsPath()) != "a.go" {
		t.Errorf("then %v", got.Changes)
	}
	// Another session read the files as they are, and asks anew.
	before := service.Watches()
	fake.Crash()
	waitEvent(t, events, EventReady)
	fake.WaitFor(t, "registered", 2)
	if after := service.Watches(); after == before || !after.Since.After(before.Since) {
		t.Error("a new session has the old one's watches")
	}
	cancel()
	testwait.Recv(t, service.Done(), "the service to stop")
}

// sent is a server's process that notes the methods written to it, in order.
type sent struct {
	Process
	mu      sync.Mutex
	methods []string
}

var methodSent = regexp.MustCompile(`"method":"([^"]+)"`)

func (s *sent) Write(p []byte) (int, error) {
	s.mu.Lock()
	for _, m := range methodSent.FindAllSubmatch(p, -1) {
		s.methods = append(s.methods, string(m[1]))
	}
	s.mu.Unlock()
	return s.Process.Write(p)
}

// A request made after a file was told to have changed is sent once the server
// was told of it. (Sent, not handled: the fake server handles what it has read
// all at once.)
func TestRequestsWaitForTheFilesToldBefore(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Watch = []string{"**/*.go"}
	fake.Hovers = true
	fake.Hover = func(context.Context, *protocol.HoverParams) (*protocol.Hover, error) {
		return &protocol.Hover{Contents: protocol.String("x")}, nil
	}
	root := t.TempDir()
	wire := &sent{}
	service := NewService(Server{Command: "x"}, root, func(string, []string, string) (Process, error) {
		p, err := fake.Start("", nil, "")
		wire.Process = p
		return wire, err
	})
	events := make(chan Event, 64)
	go service.Run(t.Context(), func(e Event) { events <- e })
	waitEvent(t, events, EventReady)
	fake.WaitFor(t, "registered", 1)
	doc := string(uri.File(filepath.Join(root, "open.go")))
	service.Sync(doc, "go", buffer.New([]string{"package a"}), 1)
	for range 50 {
		service.FilesChanged([]FileChange{{filepath.Join(root, "a.go"), FileChanged}})
		if _, err := service.Hover(t.Context(), PositionQuery{URI: doc, Version: 1}); err != nil {
			t.Fatal(err)
		}
	}
	wire.mu.Lock()
	told, asked := 0, 0
	for _, m := range wire.methods {
		switch m {
		case "workspace/didChangeWatchedFiles":
			told++
		case "textDocument/hover":
			if asked++; told < asked {
				t.Errorf("request %d: the server was told of %d changes", asked, told)
			}
		}
	}
	wire.mu.Unlock()
	if asked != 50 {
		t.Errorf("%d requests seen, want 50", asked)
	}
	service.FilesChanged([]FileChange{{filepath.Join(root, "a.txt"), FileChanged}}) // not asked for: nothing to wait for
	if _, err := service.Hover(t.Context(), PositionQuery{URI: doc, Version: 1}); err != nil {
		t.Fatal(err)
	}
}
