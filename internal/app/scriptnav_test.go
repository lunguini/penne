package app

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// A request about the caret walks none of the project's files on the loop:
// its .vue files and Global components are picked when it runs, once.
func TestAScriptAskPicksTheProjectsFilesWhenItRuns(t *testing.T) {
	t.Parallel()
	files := maps.Clone(vueShop)
	files["src/components.d.ts"] = "declare module 'vue' { export interface GlobalComponents { ItemCard: typeof import('./ItemCard.vue') } }\n"
	d := launch(t, restoreRoot(t, files), withVueServers(lsptest.New(), lsptest.New()))
	openAll(t, d, "src/main.ts")
	s := d.State()
	waitFor(t, d, "the project's files", func(s *State) bool {
		return s.symbolFiles().list.get().files["src/App.vue"] != "" && s.symbolFiles().list.get().files["src/components.d.ts"] != ""
	})
	f := s.currentFile()
	a := s.scriptAsk(f.openFile, f.doc.Cursor())
	if a == nil {
		t.Fatal("no request for a script")
	}
	if len(a.vue) != 0 || len(a.r.Globals) != 0 {
		t.Fatalf("picked on the loop: %v %v", a.vue, a.r.Globals)
	}
	a.under(context.Background())
	names := make([]string, len(a.vue))
	for i, f := range a.vue {
		names[i] = f.Rel
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"App.vue", "ItemCard.vue"}) || !slices.Equal(a.r.Globals, []string{s.symbolFiles().list.get().files["src/components.d.ts"]}) {
		t.Fatalf("picked: %v %v", names, a.r.Globals)
	}
	vue := a.vue
	a.under(context.Background())
	if &a.vue[0] != &vue[0] {
		t.Error("picked again")
	}
}

// vueShop is a Vue project as people write them: a store that returns its
// state, an aliased path, a component with an event.
var vueShop = map[string]string{
	"package.json":  "{}",
	"tsconfig.json": `{"compilerOptions":{"paths":{"@/*":["./src/*"]}}}`,
	"src/App.vue": `<script setup lang="ts">
import { useCart } from '@/store'
import ItemCard from './ItemCard.vue'
const cart = useCart()
</script>

<template>
  <ItemCard :item="cart.total" @pick="cart.add" />
</template>
`,
	"src/ItemCard.vue": `<script setup lang="ts">
const emit = defineEmits<{ pick: [id: number] }>()
emit('pick', 1)
</script>
`,
	"src/store/index.ts": "export * from './cart'\n",
	"src/store/cart.ts": `export const useCart = defineStore('cart', () => {
  const total = ref(0)
  function add() {}
  return { total, add }
})
`,
	"src/main.ts": "import { useCart } from './store'\nuseCart().add()\n",
}

// markCaret puts the caret of the file shown where | is in mark.
func markCaret(t *testing.T, d *flatest.Driver[State], mark string) {
	t.Helper()
	f := d.State().currentFile()
	before, after, _ := strings.Cut(mark, "|")
	for i := range f.doc.Lines() {
		if at := strings.Index(f.doc.Line(i), before+after); at >= 0 {
			f.doc.SetCursor(buffer.Pos{Line: i, Col: at + len(before)}, false)
			return
		}
	}
	t.Fatalf("no %q in %s", mark, f.path)
}

func atPlace(t *testing.T, d *flatest.Driver[State], path string, line, col int) {
	t.Helper()
	s := d.State()
	if f := s.currentFile(); f.path != path || f.doc.Cursor() != (buffer.Pos{Line: line, Col: col}) || s.navigation != nil {
		t.Fatalf("at %s %v (list %v, notice %q), want %s %d:%d", f.path, f.doc.Cursor(), s.navigation, s.notice, path, line, col)
	}
}

// With no language server, a path opens its file and an imported name its
// export, from a script and a template; nothing is said of a server.
func TestImportsLeadSomewhereWithoutAServer(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, vueShop), withVueServers(lsptest.New(), lsptest.New()))
	s := d.State()
	for _, c := range []struct {
		file, mark, path string
		line, col        int
	}{
		{"src/App.vue", "'@/st|ore'", "src/store/index.ts", 0, 0},
		{"src/App.vue", "cart = use|Cart", "src/store/cart.ts", 0, 13},
		{"src/App.vue", "<Item|Card :item", "src/ItemCard.vue", 0, 0},
		{"src/App.vue", "\"ca|rt.total", "src/App.vue", 3, 6},
		{"src/App.vue", "@pi|ck=", "src/ItemCard.vue", 1, 27},
		{"src/main.ts", "use|Cart().", "src/store/cart.ts", 0, 13},
	} {
		openAll(t, d, c.file)
		markCaret(t, d, c.mark)
		d.Send(cmdKey('b'))
		d.Settle()
		atPlace(t, d, c.path, c.line, c.col)
		if s.notice != "" {
			t.Fatalf("%s: %q", c.mark, s.notice)
		}
	}
	// A package that is not there is said, not a server.
	openAll(t, d, "src/App.vue")
	d.Send(key(flatte.KeyEnd))
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 1}, false)
	typeText(d, "import { ref } from 'vue'\n")
	markCaret(t, d, "'v|ue'")
	d.Send(cmdKey('b'))
	d.Settle()
	if s.notice != "No file found for 'vue'" {
		t.Fatalf("a missing package says %q", s.notice)
	}
	// A click on a path's slash is one on the path.
	openAll(t, d, "src/App.vue")
	x, y := textAt(t, d, "@/store")
	for _, a := range []flatte.MouseAction{flatte.MousePress, flatte.MouseRelease} {
		d.Send(flatte.MouseEvent{X: x + 1, Y: y, Button: flatte.MouseLeft, Action: a, Mod: flatte.ModSuper, Clicks: 1})
	}
	d.Settle()
	atPlace(t, d, "src/store/index.ts", 0, 0)
}

// blockedServer answers no definition until it is let go.
func blockedServer(t *testing.T) (*lsptest.Server, func()) {
	gate := make(chan struct{})
	server := lsptest.New()
	server.Definition = func(ctx context.Context, _ *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		select {
		case <-gate:
		case <-ctx.Done():
		}
		return protocol.LocationSlice{}, nil
	}
	var done bool
	open := func() {
		if !done {
			done = true
			close(gate)
		}
	}
	t.Cleanup(open)
	return server, open
}

// While the server reads the project, what the files say is the answer.
func TestImportsLeadSomewhereWhileTheServerStarts(t *testing.T) {
	t.Parallel()
	ts, _ := blockedServer(t)
	d := launch(t, restoreRoot(t, vueShop), withVueServers(lsptest.New(), ts, "node", serverTS))
	openAll(t, d, "src/main.ts")
	waitServed(t, d)
	markCaret(t, d, "use|Cart().")
	d.Send(cmdKey('b'))
	d.Settle()
	atPlace(t, d, "src/store/cart.ts", 0, 13)
}

func shopAt(root, name string, line, col uint32) protocol.Location {
	return protocol.Location{URI: uri.File(filepath.Join(root, name)), Range: protocol.Range{Start: protocol.Position{Line: line, Character: col}, End: protocol.Position{Line: line, Character: col + 1}}}
}

// What a store returns is declared above: a server names the object's
// property too, or alone.
func TestDefinitionGoesThroughWhatAStoreReturns(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, vueShop)
	ts := lsptest.New()
	var both bool
	ts.Definition = func(context.Context, *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		if both {
			return protocol.LocationSlice{shopAt(root, "src/store/cart.ts", 2, 11), shopAt(root, "src/store/cart.ts", 3, 18)}, nil
		}
		return protocol.LocationSlice{shopAt(root, "src/store/cart.ts", 3, 11)}, nil
	}
	d := launch(t, root, withVueServers(lsptest.New(), ts, "node", serverTS))
	openAll(t, d, "src/main.ts")
	waitServed(t, d)
	markCaret(t, d, "().a|dd")
	d.Send(cmdKey('b'))
	waitFor(t, d, "the state", func(s *State) bool { return s.currentFile().path == "src/store/cart.ts" })
	atPlace(t, d, "src/store/cart.ts", 1, 8)
	both = true
	openAll(t, d, "src/main.ts")
	markCaret(t, d, "().a|dd")
	d.Send(cmdKey('b'))
	waitFor(t, d, "the function", func(s *State) bool { return s.currentFile().path == "src/store/cart.ts" })
	atPlace(t, d, "src/store/cart.ts", 2, 11)
}

// blindShop is the shop with TypeScript's server alone, and useCart's
// usages asked for: it knows of none in a .vue file.
func blindShop(t *testing.T) *flatest.Driver[State] {
	t.Helper()
	root := restoreRoot(t, vueShop)
	ts := lsptest.New()
	ts.References = func(context.Context, *protocol.ReferenceParams) ([]protocol.Location, error) {
		return []protocol.Location{shopAt(root, "src/store/cart.ts", 0, 13), shopAt(root, "src/main.ts", 0, 9)}, nil
	}
	ts.Definition = func(context.Context, *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		return protocol.LocationSlice{shopAt(root, "src/store/cart.ts", 0, 13)}, nil
	}
	ts.Renames = true
	ts.Rename = func(_ context.Context, p *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
		at := shopAt(root, "src/store/cart.ts", 0, 13)
		at.Range.End.Character = 20
		return &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{at.URI: {{Range: at.Range, NewText: p.NewName}}}}, nil
	}
	d := launch(t, root, withVueServers(lsptest.New(), ts, "node", serverTS))
	d.State().settings.cfg.Keymap.Preset = "intellij"
	d.State().resolveKeys()
	openAll(t, d, "src/store/cart.ts")
	waitServed(t, d)
	markCaret(t, d, "const use|Cart")
	return d
}

func inVue(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	d.Settle()
	s := d.State()
	sr := &s.findWin.search
	if !s.findWin.open || sr.query.Value != "useCart" || sr.include.Value != "*.vue" || !sr.opts.Word || !sr.opts.Case {
		t.Fatalf("the Find window: open %v, %q in %q, %+v", s.findWin.open, sr.query.Value, sr.include.Value, sr.opts)
	}
	waitFor(t, d, "the lines in App.vue", func(*State) bool { return sr.done.ended && sr.done.files == 1 })
}

// Usages from a .ts file say that .vue files were not looked in, and lead
// to them: by keyboard, by mouse, and from the pane.
func TestUsagesSayWhatTheServerDoesNotSee(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"keys", "mouse", "pane"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			d := blindShop(t)
			d.Send(flatte.KeyEvent{Key: flatte.KeyF7, Mod: flatte.ModAlt})
			waitFor(t, d, "the usages", func(s *State) bool { return s.navigation != nil })
			frame := frameText(d.Frame())
			if !strings.Contains(frame, "Usages of useCart · 1") || !strings.Contains(frame, "1 .vue file also names it") {
				t.Fatalf("the usages:\n%s", frame)
			}
			switch how {
			case "keys":
				d.Send(key(flatte.KeyDown))
				d.Send(key(flatte.KeyEnter))
			case "pane":
				d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
				d.Settle()
				fallthrough
			case "mouse":
				clickText(t, d, "1 .vue file also names it", 0, 1000, flatte.MouseLeft, 1)
			}
			inVue(t, d)
		})
	}
}

// A rename says which files it leaves with the old name, whatever the
// preview's setting.
func TestRenameSaysWhatTheServerDoesNotSee(t *testing.T) {
	t.Parallel()
	d := blindShop(t)
	d.State().settings.cfg.Editor.PreviewRename = "never"
	d.Send(shift(flatte.KeyF6))
	d.Settle()
	typeText(d, "useBasket")
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && s.renamePreview.open })
	if frame := frameText(d.Frame()); !strings.Contains(frame, "1 .vue file keeps the old name") {
		t.Fatalf("the preview:\n%s", frame)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
	inVue(t, d)
}

// An event's usages are where it is sent and listened to; on its
// declaration, Go to Definition lists them.
func TestUsagesOfAnEvent(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, vueShop), withVueServers(lsptest.New(), lsptest.New()))
	openAll(t, d, "src/ItemCard.vue")
	markCaret(t, d, "{ pi|ck:")
	d.Send(cmdKey('b'))
	d.Settle()
	n := d.State().navigation
	if n == nil {
		t.Fatalf("no usages: %q", d.State().notice)
	}
	var got []string
	for _, target := range n.targets {
		got = append(got, target.path)
	}
	if want := []string{"src/ItemCard.vue", "src/App.vue", "src/ItemCard.vue"}; !slices.Equal(got, want) || n.declared != 1 || n.total != 2 {
		t.Fatalf("%v, %d declared, %d in all", got, n.declared, n.total)
	}
}

// A store's state and a composable's names are under it in the Outline and
// found in the project with no server.
func TestStoresStateIsInTheOutlineAndSearch(t *testing.T) {
	t.Parallel()
	d := outlineApp(t, "cart.ts", vueShop["src/store/cart.ts"])
	if got, want := outlineNames(d.State().outlineRows()), []string{"useCart", " total", " add"}; !slices.Equal(got, want) {
		t.Fatalf("rows %q, want %q", got, want)
	}
	d.State().openGoToSymbol(flatte.Effects[State]{})
	d.State().quick.query.InsertText("total")
	if r := d.State().snapshotQuickRank(); len(r.entries) != 2 || r.entries[0].symbol.Name != "total" || r.entries[1].kind != quickEntryText {
		t.Fatalf("#total finds %+v", r.entries)
	}
}

// A component's event is renamed where Find Usages finds it: where it is
// declared, sent and listened to, each as it was spelled; on a component
// that is not known, it is said to stay.
func TestRenameOfAnEvent(t *testing.T) {
	t.Parallel()
	files := maps.Clone(vueShop)
	files["node_modules/vue/package.json"], files["node_modules/@vue/language-server/package.json"] = `{"version":"3.5.0"}`, `{"version":"3.4.4"}`
	files["src/ItemCard.vue"] = "<script setup lang=\"ts\">\nconst emit = defineEmits<{ changeLang: [id: number]; 'update:open': [] }>()\nemit('changeLang', 1)\nemit('change-lang', 2)\n</script>\n"
	files["src/App.vue"] = strings.ReplaceAll(files["src/App.vue"], "@pick=", "v-on:changeLang.once=\"x\" @update:open=\"y\" @change-lang=")
	files["src/Far.vue"] = "<template>\n  <LostCard @change-lang=\"x\" />\n  <p @change-lang=\"y\" />\n</template>\n"
	for _, c := range []struct{ path, mark, old string }{
		{"src/ItemCard.vue", "{ change|Lang:", "changeLang"},
		{"src/ItemCard.vue", "'change-|lang'", "change-lang"},
		{"src/App.vue", "@cha|nge-lang", "change-lang"},
	} {
		t.Run(c.mark, func(t *testing.T) {
			t.Parallel()
			root := restoreRoot(t, files)
			ts := lsptest.New()
			ts.Renames = true
			d := launch(t, root, withVueServers(lsptest.New(), ts, "node", serverTS))
			s := d.State()
			openAll(t, d, c.path)
			waitServed(t, d)
			markCaret(t, d, c.mark)
			d.Send(shift(flatte.KeyF6))
			d.Settle()
			if s.prompt.query.Value != c.old {
				t.Fatalf("asks for a new name of %q", s.prompt.query.Value)
			}
			typeText(d, "pickOne")
			d.Send(key(flatte.KeyEnter))
			waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil || s.notice != "" })
			if s.renamePreview == nil {
				t.Fatalf("no preview: %q", s.notice)
			}
			if frame := frameText(d.Frame()); !strings.Contains(frame, "1 .vue file keeps the old name") {
				t.Errorf("the file that keeps it is not said:\n%s", frame)
			}
			d.Send(key(flatte.KeyEnter))
			waitFor(t, d, "the rename", func(s *State) bool { return s.renamePreview == nil && s.shared().changing() == "" })
			for path, want := range map[string][]string{
				"src/ItemCard.vue": {"{ pickOne: [id: number]; 'update:open'", "emit('pickOne', 1)", "emit('pick-one', 2)"},
				"src/App.vue":      {"v-on:pickOne.once=", "@pick-one=", "@update:open="},
				"src/Far.vue":      {"<LostCard @change-lang=", "<p @change-lang="},
			} {
				text := readFile(t, root, path)
				for _, w := range want {
					if !strings.Contains(text, w) {
						t.Errorf("%s has no %q:\n%s", path, w, text)
					}
				}
			}
		})
	}
}
