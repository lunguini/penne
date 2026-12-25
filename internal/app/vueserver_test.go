package app

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/lspinstall"
)

const (
	vueApp  = "<script setup lang=\"ts\">\nimport Card from './Card.vue'\n</script>\n\n<template>\n  <Card />\n</template>\n"
	vueCard = "<template>\n  <p>card</p>\n</template>\n"
)

// vueFixture is a Vue project with the packages given, by name and version.
func vueFixture(t *testing.T, packages map[string]string) string {
	t.Helper()
	files := map[string]string{
		"package.json": "{}", "src/App.vue": vueApp, "src/Card.vue": vueCard,
		"src/main.ts": "import App from './App.vue'\n", "src/list.tsx": "export const a = 1\n", "src/old.js": "export const b = 1\n",
	}
	for name, version := range packages {
		files["node_modules/"+name+"/package.json"] = `{"version":"` + version + `"}`
	}
	return restoreRoot(t, files)
}

// withVueServers runs vue and ts as the servers of a project's files; tools
// are the programs found on PATH.
func withVueServers(vue, ts *lsptest.Server, tools ...string) testOption {
	return func(d *deps) {
		d.lspServer = builtinLanguageServer
		d.lspFind = func(name string) (string, bool) { return "/bin/" + name, slices.Contains(tools, name) }
		d.lspFactory = func(command string, args []string, root string) (lsp.Process, error) {
			if len(args) > 0 && strings.HasSuffix(args[0], "vue-language-server.js") {
				return vue.Start(command, args, root)
			}
			return ts.Start(command, args, root)
		}
	}
}

func runningServers(s *State) string {
	var langs []string
	for key := range maps.Keys(s.servers.services) {
		langs = append(langs, key.lang)
	}
	slices.Sort(langs)
	return strings.Join(langs, " ")
}

func waitServed(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	waitFor(t, d, "the file's server", func(s *State) bool { return s.servingService(s.currentFile().openFile) != nil })
}

// A .vue file has Vue's server and the project's one TypeScript server,
// which its .ts, .tsx and .js files share; both are asked, and each keeps
// the problems it found.
func TestVueFileHasTwoServers(t *testing.T) {
	t.Parallel()
	root := vueFixture(t, map[string]string{"vue": "3.5.0", "@vue/language-server": "3.4.4"})
	problem := func(message string) func(string, int32) []protocol.Diagnostic {
		return func(u string, _ int32) []protocol.Diagnostic {
			if !strings.HasSuffix(u, "App.vue") {
				return nil
			}
			return []protocol.Diagnostic{{Range: appRange(5, 3, 5, 7), Severity: protocol.DiagnosticSeverityError, Message: protocol.String(message)}}
		}
	}
	vue, ts := lsptest.New(), lsptest.New()
	vue.Diagnostics, ts.Diagnostics = problem("no end tag"), problem("no such prop")
	ts.Definition = func(context.Context, *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		return protocol.LocationSlice{{URI: uri.File(filepath.Join(root, "src/Card.vue"))}, {URI: uri.File(filepath.Join(root, "node_modules/vue/vue.d.ts"))}}, nil
	}
	vue.Definition = func(context.Context, *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		return protocol.LocationSlice{{URI: uri.File(filepath.Join(root, "src/Card.vue"))}}, nil
	}
	d := launch(t, root, withVueServers(vue, ts, "node", "typescript-language-server"))
	openAll(t, d, "src/App.vue")
	f := d.State().currentFile()
	waitFor(t, d, "both servers' problems", func(*State) bool { return len(f.diagnostics.items) == 2 })
	if init := string(ts.WaitFor(t, "initialize", 1).Params); !strings.Contains(init, "@vue/typescript-plugin") {
		t.Fatalf("TypeScript runs without Vue's plugin: %s", init)
	}
	f.doc.SetCursor(buffer.Pos{Line: 5, Col: 4}, false)
	d.Send(cmdKey('b'))
	waitFor(t, d, "the component's file", func(s *State) bool { return s.currentFile().path == "src/Card.vue" })
	for _, path := range []string{"src/main.ts", "src/list.tsx", "src/old.js"} {
		openAll(t, d, path)
		waitServed(t, d)
	}
	if got := runningServers(d.State()); got != "typescript vue" || ts.Starts() != 1 || vue.Starts() != 1 {
		t.Fatalf("running %s; TypeScript's started %d times, Vue's %d", got, ts.Starts(), vue.Starts())
	}
	if len(vue.Messages("textDocument/didOpen")) != 2 {
		t.Fatal("Vue's server was given files that are not Vue's")
	}
}

// Vue's server starts with the first .vue file, not before; the TypeScript
// server knows .vue files from the start in a Vue project, and starts again
// to learn of them in one that did not look like one.
func TestVueServerStartsWithAVueFile(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		packages map[string]string
		starts   int
	}{
		"a Vue project": {map[string]string{"vue": "3.5.0", "@vue/language-server": "3.4.4"}, 1},
		"no vue in it":  {map[string]string{"@vue/language-server": "3.4.4"}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			vue, ts := lsptest.New(), lsptest.New()
			d := launch(t, vueFixture(t, c.packages), withVueServers(vue, ts, "node", "typescript-language-server"))
			openAll(t, d, "src/main.ts")
			waitServed(t, d)
			ts.WaitFor(t, "textDocument/didOpen", 1)
			if vue.Starts() != 0 {
				t.Fatal("Vue's server runs without a .vue file")
			}
			main := d.State().currentFile().openFile
			openAll(t, d, "src/App.vue")
			waitServed(t, d)
			ts.WaitFor(t, "textDocument/didOpen", c.starts+1)
			vue.WaitFor(t, "textDocument/didOpen", 1)
			waitFor(t, d, "main.ts still served", func(s *State) bool { return s.servingService(main) != nil })
			if ts.Starts() != c.starts || vue.Starts() != 1 {
				t.Fatalf("TypeScript's server started %d times, Vue's %d", ts.Starts(), vue.Starts())
			}
		})
	}
}

// Without a Vue server nothing runs or is installed for a .vue file: the
// status bar offers it, once declined not again.
func TestVueServerIsOffered(t *testing.T) {
	t.Parallel()
	const offer = "Vue code navigation needs its language server"
	open := func(t *testing.T) (*flatest.Driver[State], *fakeDownloads) {
		f := newFakeDownloads(t)
		f.m.Find = func(name string) (string, bool) { return "/bin/" + name, name == "node" || name == "npm" }
		for _, name := range []string{lsp.VueServer, serverTS} {
			f.m.Table[name] = lspinstall.Recipe{Name: name, Version: "1", Bin: name, NPM: []string{name + "@1"}}
		}
		d := launch(t, vueFixture(t, map[string]string{"vue": "3.5.0", "@vue/language-server": "2.2.12"}),
			withVueServers(lsptest.New(), lsptest.New(), "node"), func(d *deps) { d.lspInstalls = f.m })
		openAll(t, d, "src/App.vue")
		if frame := frameText(d.Frame()); !strings.Contains(frame, offer) {
			t.Fatalf("no offer:\n%s", frame)
		}
		if _, ran := f.calls(); len(ran) != 0 || runningServers(d.State()) != "" {
			t.Fatalf("ran %v, servers %q, before it was asked to", ran, runningServers(d.State()))
		}
		return d, f
	}
	t.Run("install", func(t *testing.T) {
		t.Parallel()
		d, f := open(t)
		pressID(t, d, idServerVue)
		waitFor(t, d, "both installs run", func(*State) bool {
			var said string
			_, ran := f.calls()
			for _, c := range ran {
				said += strings.Join(c.Args, " ") + "\n"
			}
			return strings.Contains(said, lsp.VueServer+"@1") && strings.Contains(said, serverTS+"@1")
		})
	})
	t.Run("not now", func(t *testing.T) {
		t.Parallel()
		d, f := open(t)
		pressID(t, d, idServerNoVue)
		openAll(t, d, "src/Card.vue")
		if frame := frameText(d.Frame()); strings.Contains(frame, offer) {
			t.Fatalf("offered again:\n%s", frame)
		}
		if _, ran := f.calls(); len(ran) != 0 {
			t.Fatalf("ran %v", ran)
		}
	})
}

// Where Penne cannot install it, a notice says once what to do.
func TestVueServerMissingSaysWhatToDo(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		server string
		tools  []string
		want   string
	}{
		"no Node":       {"3.4.4", nil, "Vue code navigation needs Node.js: install it from nodejs.org"},
		"an old server": {"2.2.12", []string{"node"}, "Vue language server 2.2.12 is too old. In the project: npm i -D @vue/language-server@3"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := launch(t, vueFixture(t, map[string]string{"@vue/language-server": c.server}), withVueServers(lsptest.New(), lsptest.New(), c.tools...))
			openAll(t, d, "src/App.vue")
			s := d.State()
			if s.notice != c.want {
				t.Fatalf("said %q", s.notice)
			}
			s.notice = ""
			openAll(t, d, "src/Card.vue")
			if s.notice != "" {
				t.Fatalf("said again: %q", s.notice)
			}
		})
	}
}

// A server added to the project while its file is open starts by itself, and
// one that moves with its folder is found where it is now.
func TestVueServerAddedLater(t *testing.T) {
	t.Parallel()
	root := vueFixture(t, map[string]string{"@vue/language-server": "2.2.12"})
	d := launch(t, root, withVueServers(lsptest.New(), lsptest.New(), "node", "typescript-language-server"))
	openAll(t, d, "src/App.vue")
	s := d.State()
	tick(d)
	if s.servingService(s.currentFile().openFile) != nil || !s.servers.missing[langVue] {
		t.Fatalf("running with a server too old: %s", runningServers(s))
	}
	pkg := filepath.Join(root, "node_modules", "@vue", "language-server", "package.json")
	if err := os.WriteFile(pkg, []byte(`{"version":"3.4.4"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tick(d)
	waitServed(t, d)
	if got := runningServers(s); got != "typescript vue" {
		t.Fatalf("running %q", got)
	}
	s.moveLanguageDocs(&windowMove{fileMove: &fileMove{}, names: func(p string) string { return p }})
	if len(s.servers.vue) != 0 {
		t.Fatalf("still where it was: %+v", s.servers.vue)
	}
}

// A Vue 2 project runs, told which server knows it whole; that one is not
// told off.
func TestVue2IsToldItsServer(t *testing.T) {
	t.Parallel()
	for version, told := range map[string]bool{"3.4.4": true, "3.0.11": false} {
		d := launch(t, vueFixture(t, map[string]string{"vue": "2.7.16", "@vue/language-server": version}), withVueServers(lsptest.New(), lsptest.New(), "node", "typescript-language-server"))
		openAll(t, d, "src/App.vue")
		waitServed(t, d)
		if got := strings.Contains(d.State().notice, "npm i -D @vue/language-server@~3.0"); got != told {
			t.Errorf("with server %s: %q", version, d.State().notice)
		}
	}
}

// An accepted name's import, which TypeScript's server tells only when asked
// about the item, is made once it has; the caret stays with the name.
func TestAcceptedCompletionMakesItsImport(t *testing.T) {
	t.Parallel()
	ts := lsptest.New()
	ts.Completion = func(context.Context, *protocol.CompletionParams) (protocol.CompletionResult, error) {
		return protocol.CompletionItemSlice{{Label: "computed"}}, nil
	}
	ts.ResolveCompletion = func(_ context.Context, it *protocol.CompletionItem) (*protocol.CompletionItem, error) {
		it.AdditionalTextEdits = []protocol.TextEdit{{Range: appRange(0, 0, 0, 0), NewText: "import { computed } from 'vue'\n"}}
		return it, nil
	}
	d := launch(t, restoreRoot(t, map[string]string{"package.json": "{}", "a.ts": "const a = 1\nconst b = \n"}), withVueServers(lsptest.New(), ts, "node", "typescript-language-server"))
	openAll(t, d, "a.ts")
	f := d.State().currentFile()
	waitFor(t, d, "a server that completes", func(s *State) bool { return s.completingService(f.openFile) != nil })
	f.doc.SetCursor(buffer.Pos{Line: 1, Col: 10}, false)
	typeText(d, "comp")
	d.Send(ctrlSpace)
	waitFor(t, d, "the suggestion", func(s *State) bool { return s.completion.open && len(s.completion.hits) > 0 })
	d.Send(key(flatte.KeyTab))
	waitFor(t, d, "the import", func(*State) bool { return f.doc.Line(0) == "import { computed } from 'vue'" })
	if got := f.doc.Cursor(); f.doc.Line(2) != "const b = computed" || got != (buffer.Pos{Line: 2, Col: 18}) {
		t.Fatalf("%q, caret %v", f.doc.Line(2), got)
	}
}

// An import that comes when another file shows is followed in the file it
// was made in.
func TestAnImportThatComesLateIsFollowedInItsFile(t *testing.T) {
	t.Parallel()
	ts, answer := lsptest.New(), make(chan struct{})
	ts.Completion = func(context.Context, *protocol.CompletionParams) (protocol.CompletionResult, error) {
		return protocol.CompletionItemSlice{{Label: "computed"}}, nil
	}
	ts.ResolveCompletion = func(ctx context.Context, it *protocol.CompletionItem) (*protocol.CompletionItem, error) {
		select {
		case <-answer:
		case <-ctx.Done():
		}
		it.AdditionalTextEdits = []protocol.TextEdit{{Range: appRange(0, 0, 0, 0), NewText: "import { computed } from 'vue'\n"}}
		return it, nil
	}
	d := launch(t, restoreRoot(t, map[string]string{"package.json": "{}", "a.ts": "const a = 1\nconst b = \n", "b.ts": "const c = 1\n"}), withVueServers(lsptest.New(), ts, "node", "typescript-language-server"))
	openAll(t, d, "b.ts", "a.ts")
	s := d.State()
	f := s.files["a.ts"]
	waitFor(t, d, "a server that completes", func(s *State) bool { return s.completingService(f) != nil })
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 1, Col: 10}, false)
	typeText(d, "comp")
	d.Send(ctrlSpace)
	waitFor(t, d, "the suggestion", func(s *State) bool { return s.completion.open && len(s.completion.hits) > 0 })
	d.Send(key(flatte.KeyTab))
	d.Send(flatte.MenuEvent{ID: mPrevTab}) // not settled: the answer is still out
	if s.currentFile().path != "b.ts" {
		t.Fatalf("shows %q", s.currentFile().path)
	}
	close(answer)
	waitFor(t, d, "the import", func(*State) bool { return f.doc.Line(0) == "import { computed } from 'vue'" })
	if _, left := f.doc.TakeChange(); left {
		t.Fatal("what is tied to a.ts's lines did not follow the import")
	}
}

// An accepted name whose import the server fails to tell stays as typed, and
// the status bar says the import did not come.
func TestAcceptedCompletionSaysWhenItsImportDidNotCome(t *testing.T) {
	t.Parallel()
	ts := lsptest.New()
	ts.Completion = func(context.Context, *protocol.CompletionParams) (protocol.CompletionResult, error) {
		return protocol.CompletionItemSlice{{Label: "computed"}}, nil
	}
	ts.ResolveCompletion = func(context.Context, *protocol.CompletionItem) (*protocol.CompletionItem, error) {
		return nil, errors.New("the server stopped")
	}
	d := launch(t, restoreRoot(t, map[string]string{"package.json": "{}", "a.ts": "const a = 1\nconst b = \n"}), withVueServers(lsptest.New(), ts, "node", "typescript-language-server"))
	openAll(t, d, "a.ts")
	f := d.State().currentFile()
	waitFor(t, d, "a server that completes", func(s *State) bool { return s.completingService(f.openFile) != nil })
	f.doc.SetCursor(buffer.Pos{Line: 1, Col: 10}, false)
	typeText(d, "comp")
	d.Send(ctrlSpace)
	waitFor(t, d, "the suggestion", func(s *State) bool { return s.completion.open && len(s.completion.hits) > 0 })
	d.Send(key(flatte.KeyTab))
	waitFor(t, d, "the notice", func(s *State) bool { return strings.HasPrefix(s.notice, "Not imported: ") })
	if f.doc.Line(0) != "const a = 1" || f.doc.Line(1) != "const b = computed" {
		t.Fatalf("%q / %q (%s)", f.doc.Line(0), f.doc.Line(1), d.State().notice)
	}
}
