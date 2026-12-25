package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/testwait"
)

const vueURI = "file:///shop/App.vue"

// pair runs a Vue server beside a TypeScript one, App.vue open.
func pair(t *testing.T, vue, ts *lsptest.Server) (*Service, chan Event) {
	t.Helper()
	run := func(s *Service) chan Event {
		events := make(chan Event, 64)
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(func() { cancel(); <-s.Done() })
		go s.Run(ctx, func(e Event) { events <- e })
		return events
	}
	factory := func(fake *lsptest.Server) Factory {
		return func(command string, args []string, root string) (Process, error) {
			return fake.Start(command, args, root)
		}
	}
	types := NewService(Server{Command: "ts"}.WithVue(NodePackage{Dir: "/vue"}), "/shop", factory(ts))
	s := NewService(Server{Command: "vue", Sections: true, Settings: map[string]any{"vue": map[string]any{"server": "x"}}}, "/shop", factory(vue))
	s.Beside(types)
	run(types)
	events := run(s)
	s.Sync(vueURI, "vue", buffer.FromString("<template>\n  <Card />\n</template>"), 1)
	return s, events
}

func within(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testwait.Deadline)
	t.Cleanup(cancel)
	return ctx
}

func at(u string, line, col uint32) protocol.Location {
	return protocol.Location{URI: uri.URI(u), Range: protocol.Range{Start: protocol.Position{Line: line, Character: col}, End: protocol.Position{Line: line, Character: col + 1}}}
}

// Both servers have the document; what they say of it is joined, each place
// once.
func TestTwoServersAnswerForADocument(t *testing.T) {
	t.Parallel()
	vue, ts := lsptest.New(), lsptest.New()
	vue.Hovers, ts.Hovers = true, true
	hover := func(text string) func(context.Context, *protocol.HoverParams) (*protocol.Hover, error) {
		return func(context.Context, *protocol.HoverParams) (*protocol.Hover, error) {
			return &protocol.Hover{Contents: &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: text}}, nil
		}
	}
	vue.Hover, ts.Hover = hover("an element"), hover("const Card")
	vue.Definition = func(context.Context, *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		return protocol.LocationSlice{at("file:///shop/Card.vue", 0, 0), at(vueURI, 4, 1)}, nil
	}
	ts.Definition = func(context.Context, *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		return protocol.LocationSlice{at("file:///shop/Card.vue", 0, 0)}, nil
	}
	s, _ := pair(t, vue, ts)
	q := PositionQuery{URI: vueURI, Version: 1, At: Position{Line: 1, Character: 4}}
	locs, err := s.Definition(within(t), q)
	if err != nil || len(locs) != 2 || locs[0].URI != "file:///shop/Card.vue" || locs[1].URI != vueURI {
		t.Fatalf("definitions %+v, %v", locs, err)
	}
	h, err := s.Hover(within(t), q)
	if err != nil || h == nil || h.Value != "const Card\n\nan element" {
		t.Fatalf("hover %+v, %v", h, err)
	}
	for name, fake := range map[string]*lsptest.Server{"vue": vue, "ts": ts} {
		if open := fake.WaitFor(t, "textDocument/didOpen", 1); !strings.Contains(string(open.Params), `"languageId":"vue"`) {
			t.Fatalf("%s was opened %s", name, open.Params)
		}
	}
	if init := ts.WaitFor(t, "initialize", 1); !strings.Contains(string(init.Params), `"@vue/typescript-plugin"`) || !strings.Contains(string(init.Params), `"location":"/vue"`) {
		t.Fatalf("the TypeScript server started without the plugin: %s", init.Params)
	}
	s.Close(vueURI)
	vue.WaitFor(t, "textDocument/didClose", 1)
	ts.WaitFor(t, "textDocument/didClose", 1)
}

// The Vue server's questions reach the TypeScript server once it has the
// text, and the answers go back; one it cannot answer is answered null.
func TestVueServerAsksTypeScript(t *testing.T) {
	t.Parallel()
	vue, ts := lsptest.New(), lsptest.New()
	ts.ExecuteCommand = func(_ context.Context, p *protocol.ExecuteCommandParams, _ protocol.Client) (protocol.LSPAny, error) {
		if p.Command != "typescript.tsserverRequest" || len(p.Arguments) != 2 {
			return nil, jsonrpc2.ErrInvalidParams
		}
		if len(ts.Messages("textDocument/didOpen")) == 0 {
			t.Error("asked before the document was open")
		}
		if string(p.Arguments[0]) != `"_vue:projectInfo"` {
			return nil, jsonrpc2.ErrMethodNotFound
		}
		return protocol.LSPAny(`{"type":"response","body":{"configFileName":"/shop/tsconfig.json","asked":` + string(p.Arguments[1]) + `}}`), nil
	}
	var known, unknown json.RawMessage
	vue.Definition = func(ctx context.Context, _ *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		var err error
		if known, err = vue.AskTypeScript(ctx, "_vue:projectInfo", map[string]any{"file": "/shop/App.vue"}); err != nil {
			return nil, err
		}
		unknown, err = vue.AskTypeScript(ctx, "_vue:nothing", []string{"/shop/App.vue"})
		return protocol.LocationSlice{at(vueURI, 0, 0)}, err
	}
	s, _ := pair(t, vue, ts)
	if locs, err := s.Definition(within(t), PositionQuery{URI: vueURI, Version: 1}); err != nil || len(locs) != 1 {
		t.Fatalf("definitions %v, %v", locs, err)
	}
	if string(known) != `{"configFileName":"/shop/tsconfig.json","asked":{"file":"/shop/App.vue"}}` || string(unknown) != "null" {
		t.Fatalf("answers %s and %s", known, unknown)
	}
}

// A rename is what both would change, each edit once; one that has no word
// on the name leaves it to the other, and one that does not answer in time
// fails the rename: half of it would be made.
func TestRenameByTwoServers(t *testing.T) {
	t.Parallel()
	edit := func(line uint32) protocol.TextEdit {
		return protocol.TextEdit{Range: at("", line, 2).Range, NewText: "Tag"}
	}
	changes := func(files map[uri.URI][]protocol.TextEdit) func(context.Context, *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
		return func(context.Context, *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
			return &protocol.WorkspaceEdit{Changes: files}, nil
		}
	}
	vue, ts := lsptest.New(), lsptest.New()
	vue.Renames, ts.Renames = true, true
	vue.Rename = changes(map[uri.URI][]protocol.TextEdit{vueURI: {edit(1), edit(2)}})
	ts.Rename = changes(map[uri.URI][]protocol.TextEdit{vueURI: {edit(1)}, "file:///shop/card.ts": {edit(0)}})
	s, _ := pair(t, vue, ts)
	q := RenameQuery{PositionQuery: PositionQuery{URI: vueURI, Version: 1}, NewName: "Tag"}
	got, err := s.Rename(within(t), q)
	if err != nil || len(got.Files) != 2 {
		t.Fatalf("rename %+v, %v", got, err)
	}
	for _, f := range got.Files {
		if want := map[string]int{vueURI: 2, "file:///shop/card.ts": 1}[f.URI]; len(f.Edits) != want {
			t.Fatalf("%s has %d edits, not %d", f.URI, len(f.Edits), want)
		}
	}

	refusing, only := lsptest.New(), lsptest.New()
	refusing.Renames, only.Renames = true, true
	refusing.Rename = func(context.Context, *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
		return nil, &jsonrpc2.Error{Code: -32600, Message: "You cannot rename this element."}
	}
	only.Rename = vue.Rename
	s, _ = pair(t, only, refusing)
	if got, err := s.Rename(within(t), q); err != nil || len(got.Files) != 1 {
		t.Fatalf("with one refusing: %+v, %v", got, err)
	}

	silent := lsptest.New()
	silent.Renames = true
	silent.Rename = func(ctx context.Context, _ *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	s, _ = pair(t, only, silent)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if got, err := s.Rename(ctx, q); err == nil {
		t.Fatalf("half a rename: %+v", got)
	}
}

// A server that stopped fails what is acted on as complete; what is only
// shown still comes from the other.
func TestAStoppedServerIsNoHalfAnswer(t *testing.T) {
	t.Parallel()
	vue, ts := lsptest.New(), lsptest.New()
	vue.Renames, ts.Renames = true, true
	vue.Rename = func(context.Context, *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
		return &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{vueURI: {{Range: at("", 1, 2).Range, NewText: "Tag"}}}}, nil
	}
	vue.Definition = func(context.Context, *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		return protocol.LocationSlice{at(vueURI, 4, 1)}, nil
	}
	s, _ := pair(t, vue, ts)
	q := PositionQuery{URI: vueURI, Version: 1}
	if _, err := s.Rename(within(t), RenameQuery{PositionQuery: q, NewName: "Tag"}); err != nil {
		t.Fatal(err)
	}
	types := s.partner()
	types.mu.Lock()
	types.stopped = true // as after its last restart failed
	types.mu.Unlock()
	if got, err := s.Rename(within(t), RenameQuery{PositionQuery: q, NewName: "Tag"}); !errors.Is(err, errHalf) {
		t.Fatalf("rename with one stopped: %+v, %v", got, err)
	}
	if got, err := s.References(within(t), ReferenceQuery{PositionQuery: q}); !errors.Is(err, errHalf) {
		t.Fatalf("usages with one stopped: %+v, %v", got, err)
	}
	if got, err := s.Definition(within(t), q); err != nil || len(got) != 1 {
		t.Fatalf("definition with one stopped: %+v, %v", got, err)
	}
}

// Suggestions keep whose they are: each is resolved by its own server. A
// trigger character goes only to a server that starts on it.
func TestCompletionsByTwoServers(t *testing.T) {
	t.Parallel()
	list := func(labels ...string) func(context.Context, *protocol.CompletionParams) (protocol.CompletionResult, error) {
		return func(context.Context, *protocol.CompletionParams) (protocol.CompletionResult, error) {
			var items protocol.CompletionItemSlice
			for _, l := range labels {
				items = append(items, protocol.CompletionItem{Label: l})
			}
			return items, nil
		}
	}
	detail := func(text string) func(context.Context, *protocol.CompletionItem) (*protocol.CompletionItem, error) {
		return func(_ context.Context, it *protocol.CompletionItem) (*protocol.CompletionItem, error) {
			it.Detail = protocol.NewOptional(text)
			it.AdditionalTextEdits = []protocol.TextEdit{{NewText: "import " + it.Label}}
			return it, nil
		}
	}
	vue, ts := lsptest.New(), lsptest.New()
	vue.CompletionTriggers = []string{"<", ":"}
	vue.Completion, ts.Completion = list("Card", "div"), list("count", "Card")
	vue.ResolveCompletion, ts.ResolveCompletion = detail("vue"), detail("ts")
	s, events := pair(t, vue, ts)
	waitEvent(t, events, EventReady)
	q := CompletionQuery{URI: vueURI, Version: 1}
	got, err := s.Completion(within(t), q)
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, it := range got.Items {
		r, err := s.ResolveCompletion(within(t), it)
		if err != nil || len(r.Extra) != 1 || r.Extra[0].NewText != "import "+it.Label {
			t.Fatalf("%s resolved to %+v, %v", it.Label, r, err)
		}
		said = append(said, it.Label+" by "+r.Detail)
	}
	if want := []string{"count by ts", "Card by ts", "div by vue"}; !slices.Equal(said, want) {
		t.Fatalf("suggestions %q, want %q", said, want)
	}
	triggers, ok := s.CompletionTriggers()
	slices.Sort(triggers)
	if want := []string{".", ":", "<"}; !ok || !slices.Equal(triggers, want) {
		t.Fatalf("triggers %q", triggers)
	}
	asked := len(ts.Messages("textDocument/completion"))
	q.Trigger = "<"
	if got, err := s.Completion(within(t), q); err != nil || len(got.Items) != 2 || len(ts.Messages("textDocument/completion")) != asked {
		t.Fatalf("after <: %+v, %v (TypeScript asked %d times)", got, err, len(ts.Messages("textDocument/completion"))-asked)
	}
}

// A server that names its sections is answered by them.
func TestSettingsBySection(t *testing.T) {
	t.Parallel()
	settings := []byte(`{"vue":{"server":{"excludeStyleLanguages":["scss"]}}}`)
	for name, want := range map[string]string{"vue.server.excludeStyleLanguages": `["scss"]`, "vue.server": `{"excludeStyleLanguages":["scss"]}`, "css": "null", "vue.server.x.y": "null"} {
		if got := string(section(settings, name)); got != want {
			t.Errorf("%s is %s, want %s", name, got, want)
		}
	}
}

func TestFindingTheVueServer(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) {
		t.Helper()
		path = filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("web/node_modules/@vue/language-server/package.json", `{"version":"3.4.4"}`)
	write("web/node_modules/@vue/language-server/bin/vue-language-server.js", "")
	write("web/node_modules/.bin/vue-language-server.cmd", "")
	write("web/node_modules/typescript/package.json", `{"version":"7.1.2"}`)
	write("node_modules/typescript/package.json", `{"version":"6.0.3"}`)
	write("node_modules/typescript/lib/tsserver.js", "")
	src := filepath.Join(root, "web", "src")
	p, ok := ProjectVue(src, root)
	if !ok || !p.VueUsable() || p.Major() != 3 || p.Minor() != 4 || p.Dir != filepath.Join(root, "web/node_modules/@vue/language-server") {
		t.Fatalf("found %+v, %v", p, ok)
	}
	if _, ok := ProjectVue(filepath.Join(root, "api"), root); ok {
		t.Fatal("found one for a folder outside web")
	}
	if q, ok := InstalledVue(filepath.Join(root, "web/node_modules/.bin/vue-language-server.cmd")); !ok || q != p {
		t.Fatalf("from its program: %+v, %v", q, ok)
	}
	if (NodePackage{Version: "2.2.12"}).VueUsable() || (NodePackage{}).VueUsable() {
		t.Fatal("version 2 is taken for one that runs beside a TypeScript server")
	}
	// TypeScript 7 has no tsserver: the next folder's is taken.
	if got := TypeScriptLib(src, root); got != filepath.Join(root, "node_modules/typescript/lib") {
		t.Fatalf("TypeScript's lib is %q", got)
	}
}

// A name one of the two has nothing to rename at is the other's to say;
// refused by both, it is refused.
func TestTwoServersSayWhatIsRenamed(t *testing.T) {
	t.Parallel()
	vue, ts := lsptest.New(), lsptest.New()
	vue.Renames, ts.Renames = true, true
	var answer protocol.PrepareRenameResult = &protocol.PrepareRenamePlaceholder{Placeholder: "item"}
	var none protocol.PrepareRenameResult
	vue.PrepareRename = func(context.Context, *protocol.PrepareRenameParams) (protocol.PrepareRenameResult, error) {
		return none, nil
	}
	ts.PrepareRename = func(context.Context, *protocol.PrepareRenameParams) (protocol.PrepareRenameResult, error) {
		return answer, nil
	}
	s, _ := pair(t, vue, ts)
	q := PositionQuery{URI: vueURI, Version: 1, At: Position{Line: 1, Character: 4}}
	if spot, err := s.PrepareRename(within(t), q); err != nil || spot.Text != "item" {
		t.Errorf("got %+v, %v", spot, err)
	}
	answer = nil
	if _, err := s.PrepareRename(within(t), q); !errors.Is(err, ErrNotRenamed) {
		t.Errorf("got %v", err)
	}
}
