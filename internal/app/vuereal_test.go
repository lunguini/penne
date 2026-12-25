package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/lsp"
)

// Vue files through the real servers, run by hand: PENNE_VUE_TRY is a folder
// with shop/ (a Vue 3 and TypeScript project, its packages installed) and
// servers/ (npm install @vue/language-server typescript-language-server
// typescript@6). Nothing in it is changed: the project is copied.
func TestVueRealServers(t *testing.T) {
	try := os.Getenv("PENNE_VUE_TRY")
	if try == "" {
		t.Skip("PENNE_VUE_TRY is not set")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shop := filepath.Join(try, "shop")
	if err := os.CopyFS(filepath.Join(root, "src"), os.DirFS(filepath.Join(shop, "src"))); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"package.json", "tsconfig.json"} {
		data, err := fs.ReadFile(os.DirFS(shop), name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(shop, "node_modules"), filepath.Join(root, "node_modules")); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, func(d *deps) {
		d.lspServer, d.lspFactory = builtinLanguageServer, lsp.StartProcess
		d.lspFind = func(name string) (string, bool) {
			if name == "node" {
				return lsp.FindExecutable(name)
			}
			path := filepath.Join(try, "servers", "node_modules", ".bin", name)
			_, err := os.Stat(path)
			return path, err == nil
		}
	})
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	start := time.Now()
	said := func(what string, ok func(*State) bool) {
		t.Helper()
		until := time.Now().Add(20 * time.Second)
		for !ok(d.State()) {
			if time.Now().After(until) {
				t.Fatalf("%s: not in 20 s\n%s", what, frameText(d.Frame()))
			}
			time.Sleep(5 * time.Millisecond)
			d.Settle()
		}
		t.Logf("%6d ms  %s", time.Since(start).Milliseconds(), what)
	}
	open := func(path string) *paneFileView {
		openAll(t, d, path)
		f := s.currentFile()
		if f.path != path {
			t.Fatalf("%s is open, not %s", f.path, path)
		}
		return f
	}
	has := func(f *paneFileView, message string) bool {
		return slices.ContainsFunc(f.diagnostics.items, func(p diagnostic) bool { return strings.Contains(p.message, message) })
	}
	caret := func(f *paneFileView, mark string) { // at | in mark
		t.Helper()
		before, after, _ := strings.Cut(mark, "|")
		for i := range f.doc.Text().Lines() {
			if at := strings.Index(f.doc.Line(i), before+after); at >= 0 {
				f.doc.SetCursor(buffer.Pos{Line: i, Col: at + len(before)}, false)
				return
			}
		}
		t.Fatalf("no %q in %s", mark, f.path)
	}
	definition := func(from, mark, to, line string) {
		t.Helper()
		f := open(from)
		caret(f, mark)
		d.Send(cmdKey('b'))
		said("definition of "+mark, func(s *State) bool {
			if s.navigation != nil {
				t.Logf("a choice of %d", len(s.navigation.targets))
				return true
			}
			f := s.currentFile()
			return f.ready() && f.path == to && strings.Contains(f.doc.Line(f.doc.Cursor().Line), line)
		})
		if s.navigation != nil {
			for _, target := range s.navigation.targets {
				t.Logf("  %+v", target)
			}
			d.Send(key(flatte.KeyEscape))
			d.Settle()
		}
	}

	app := open("src/App.vue")
	said("the type error and the unknown name", func(*State) bool { return has(app, "not assignable to type 'number'") && has(app, "missingThing") })
	definition("src/App.vue", "<Item|Card v", "src/components/ItemCard.vue", "<script setup")
	definition("src/App.vue", ":it|em=\"item\"", "src/components/ItemCard.vue", "defineProps")
	definition("src/App.vue", "cart.to|tal", "src/stores/cart.ts", "return { items, total")
	definition("src/App.vue", "= use|Counter", "src/composables/useCounter.ts", "export function useCounter")
	definition("src/App.vue", "class=\"sh|op\"", "src/App.vue", ".shop {")
	definition("src/App.vue", "= use|Cart", "src/stores/cart.ts", "export const useCart")
	definition("src/router/index.ts", "component: Item|Card", "src/components/ItemCard.vue", "<script setup")

	card := open("src/components/ItemCard.vue")
	caret(card, "{ item|: Item;")
	d.Send(flatte.KeyEvent{Key: flatte.KeyF7, Mod: flatte.ModAlt})
	said("usages of the prop", func(s *State) bool { return s.navigation != nil })
	t.Log("\n" + frameText(d.Frame()))
	d.Send(key(flatte.KeyEscape))
	d.Settle()

	complete := func(f *paneFileView, at, typed, label string) {
		t.Helper()
		caret(f, at)
		typeText(d, typed)
		d.Send(ctrlSpace)
		index := -1
		said("suggestions for "+typed, func(s *State) bool {
			index = slices.IndexFunc(s.completion.hits, func(h fuzzy.Hit) bool {
				return s.completion.items[h.Index].label == label && s.completion.items[h.Index].server
			})
			return s.completion.open && index >= 0
		})
		s.completion.cursor = index
		d.Send(key(flatte.KeyTab))
		d.Settle()
	}
	app = open("src/App.vue")
	complete(app, "  cart.addItem(item)|", "\ncart.", "total")
	complete(app, "  increment()|", "\nstar", "START")
	said("the import of START", func(*State) bool {
		return strings.Contains(app.doc.Text().String(), "START, useCounter") || strings.Contains(app.doc.Text().String(), "useCounter, START")
	})
	complete(app, "    <RouterView />|", "\n<Transi", "Transition")
	complete(app, "  color: red;|", "\nbackground-co", "background-color")
	complete(app, "    <p>{{ missingThing }}</p>|", "\n<Price", "PriceTag")
	said("the import of PriceTag", func(*State) bool { return strings.Contains(app.doc.Text().String(), "import PriceTag from") })
	t.Log("\n" + app.doc.Text().String())
	for range 40 {
		d.Send(cmdKey('z'))
	}
	d.Settle()
	hover := func(f *paneFileView, mark, want string) {
		t.Helper()
		caret(f, mark)
		d.Send(flatte.MenuEvent{ID: mQuickDoc})
		said("documentation of "+mark, func(*State) bool { return strings.Contains(frameText(d.Frame()), want) })
		d.Send(key(flatte.KeyEscape))
		d.Settle()
	}
	hover(app, "{{ co|unt }}", "number")
	hover(app, "  co|lor: red", "color")
	hover(app, "<ma|in class", "main")

	rename := func(from, mark, name string, in ...string) {
		t.Helper()
		caret(open(from), mark)
		d.Send(shift(flatte.KeyF6))
		d.Settle()
		for range 20 {
			d.Send(key(flatte.KeyBackspace))
		}
		typeText(d, name)
		d.Send(key(flatte.KeyEnter))
		said("rename of "+mark, func(s *State) bool {
			return s.renamePreview != nil && s.renamePreview.open || strings.Contains(s.currentFile().doc.Text().String(), name)
		})
		if p := s.renamePreview; p != nil {
			for _, file := range p.files {
				t.Logf("  %s: %d", file.path, len(file.occurrences))
			}
			t.Log("\n" + frameText(d.Frame()))
			d.Send(key(flatte.KeyEnter))
			d.Settle()
		}
		said("the renamed files", func(s *State) bool {
			return !slices.ContainsFunc(in, func(path string) bool {
				text, _ := os.ReadFile(filepath.Join(root, path))
				if f := s.files[path]; f.ready() {
					text = []byte(f.doc.Text().String())
				}
				return !strings.Contains(string(text), name)
			})
		})
	}
	rename("src/composables/useCounter.ts", "function use|Counter", "useTally", "src/App.vue", "src/composables/useCounter.ts")
	rename("src/components/ItemCard.vue", "{ item|: Item;", "product", "src/App.vue", "src/components/ItemCard.vue")
	rename("src/App.vue", "function on|Pick", "chosen", "src/App.vue")
	said("no new problems", func(*State) bool { return len(app.diagnostics.items) == 3 })
	for key, svc := range s.servers.services {
		t.Logf("%s: %s %v", key.lang, svc.server, svc.plugin)
	}
}
