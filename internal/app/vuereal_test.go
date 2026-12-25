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
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/lsp"
)

// Vue files through the real servers, run by hand: PENNE_VUE_TRY is a folder
// with shop/ (a Vue 3 and TypeScript project, its packages installed) and
// servers/ (npm install @vue/language-server typescript-language-server
// typescript@6). Nothing in it is changed: the project is copied.
func TestVueRealServers(t *testing.T) {
	d, root := realShop(t, nil)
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
	definition("src/App.vue", "cart.to|tal", "src/stores/cart.ts", "const total =")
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

// realShop is a copy of PENNE_VUE_TRY's project, files written over it, open
// with its servers.
func realShop(t *testing.T, files map[string]string) (*flatest.Driver[State], string) {
	t.Helper()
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
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return launch(t, root, withRealVue(try)), root
}

// withRealVue runs the real servers installed in try.
func withRealVue(try string) testOption {
	return func(d *deps) {
		d.lspServer, d.lspFactory = builtinLanguageServer, lsp.StartProcess
		d.lspFind = func(name string) (string, bool) {
			if name == "node" {
				return lsp.FindExecutable(name)
			}
			path := filepath.Join(try, "servers", "node_modules", ".bin", name)
			_, err := os.Stat(path)
			return path, err == nil
		}
	}
}

// The names a component lacks are made by what the real servers say of them.
func TestVueRealMissingNames(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(os.Getenv("PENNE_VUE_TRY"), "shop/src/App.vue"))
	if err != nil {
		t.Skip("PENNE_VUE_TRY is not set")
	}
	text := strings.Replace(string(data), "@pick=\"onPick\"", "@pick=\"onChosen\" @click=\"clicked('a', $event)\" :totally", 1)
	text = strings.Replace(text, "const wrong", "gone(cart, 1)\nconst wrong", 1)
	d, _ := realShop(t, map[string]string{"src/App.vue": text})
	openAll(t, d, "src/App.vue")
	s := d.State()
	f := s.currentFile()
	for _, c := range []struct{ mark, title, want string }{
		{"onCh|osen", "Create function onChosen", "function onChosen(item: Item) {"},
		{"click|ed(", "Create function clicked", "function clicked(value: string, event: MouseEvent) {"},
		{"go|ne(", "Create function gone", "function gone(cart: unknown, value: number) {"},
		{":tot|ally", "Create ref totally", "const totally = ref()"},
		{"missing|Thing", "Create ref missingThing", "const missingThing = ref()"},
	} {
		name := c.title[strings.LastIndexByte(c.title, ' ')+1:]
		said := func(d diagnostic) bool { return strings.Contains(d.message, "'"+name+"'") }
		waitFor(t, d, "the problem with "+name, func(*State) bool { return slices.ContainsFunc(f.diagnostics.items, said) })
		markCaret(t, d, c.mark)
		askFixes(t, d)
		i := slices.IndexFunc(s.quickFix.actions, func(a fixAction) bool { return a.title == c.title })
		if i < 0 {
			t.Fatalf("%s: not among %+v", c.title, s.quickFix.actions)
		}
		s.chooseQuickFix(i, flatte.Effects[State]{})
		if !strings.Contains(f.doc.Text().String(), c.want) {
			t.Fatalf("%s:\n%s", c.title, f.doc.Text().String())
		}
		waitFor(t, d, "no problem with "+name, func(*State) bool { return !slices.ContainsFunc(f.diagnostics.items, said) })
	}
	t.Log("\n" + f.doc.Text().String())
}

// A model's prop, its update event and every v-model of it are renamed
// together by what the real servers answer, from the event and the prop.
func TestVueRealModelRename(t *testing.T) {
	files := map[string]string{
		"src/App.vue":   "<script setup lang=\"ts\">\nimport { ref } from 'vue'\nimport Panel from './Panel.vue'\nimport Sheet from './Sheet.vue'\nconst a = ref(false)\n</script>\n\n<template>\n  <Panel v-model:is-open=\"a\" />\n  <Panel :isOpen=\"a\" @update:isOpen=\"a = $event\" />\n  <Sheet v-model:isOpen=\"a\" />\n  <Sheet :is-open=\"a\" @update:is-open=\"a = $event\" />\n</template>\n",
		"src/Panel.vue": "<script setup lang=\"ts\">\nconst props = defineProps<{ isOpen: boolean }>()\nconst emit = defineEmits<{ 'update:isOpen': [value: boolean] }>()\nfunction close() {\n  if (props.isOpen) emit('update:isOpen', false)\n}\n</script>\n\n<template>\n  <p v-if=\"isOpen\" @click=\"close\" />\n</template>\n",
		"src/Sheet.vue": "<script setup lang=\"ts\">\nconst visible = defineModel<boolean>('isOpen')\n</script>\n\n<template>\n  <p v-if=\"visible\">{{ isOpen }}</p>\n</template>\n",
	}
	for _, c := range []struct{ path, mark, component string }{
		{"src/Panel.vue", "emit('upd|ate:isOpen'", "Panel"},
		{"src/Panel.vue", "{ isO|pen: boolean", "Panel"},
		{"src/App.vue", "@update:is|Open", "Panel"},
		{"src/Sheet.vue", "('is|Open')", "Sheet"},
		{"src/App.vue", "@update:is-|open", "Sheet"},
	} {
		t.Run(c.mark, func(t *testing.T) {
			d, root := realShop(t, files)
			s := d.State()
			openAll(t, d, c.path)
			waitServed(t, d)
			waitFor(t, d, "the servers", func(s *State) bool { return s.currentFile().diagnostics.answered })
			markCaret(t, d, c.mark)
			d.Send(shift(flatte.KeyF6))
			d.Settle()
			if got := s.prompt.query.Value; got != "isOpen" && got != "is-open" {
				t.Fatalf("asks for a new name of %q", got)
			}
			typeText(d, "beShown")
			d.Send(key(flatte.KeyEnter))
			waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && s.renamePreview.open || s.notice != "" })
			if s.renamePreview == nil {
				t.Fatalf("no preview: %q", s.notice)
			}
			d.Send(key(flatte.KeyEnter))
			waitFor(t, d, "the rename", func(s *State) bool { return s.renamePreview == nil && s.shared().changing() == "" })
			for path, text := range files {
				want := text
				renamed := func(s string) string {
					return strings.NewReplacer("isOpen", "beShown", "is-open", "be-shown").Replace(s)
				}
				if strings.Contains(path, c.component) {
					want = renamed(text)
				} else if path == "src/App.vue" {
					lines := strings.Split(text, "\n")
					for i, l := range lines {
						if strings.Contains(l, "<"+c.component) {
							lines[i] = renamed(l)
						}
					}
					want = strings.Join(lines, "\n")
				}
				if got := readFile(t, root, path); got != want {
					t.Errorf("%s:\n%s", path, got)
				}
			}
		})
	}
}

// A component and a script that move take their imports with them, in Vue
// files and scripts alike, through the real servers; one Undo each brings
// them back.
func TestVueRealMoves(t *testing.T) {
	d, root := realShop(t, nil)
	s := d.State()
	openAll(t, d, "src/App.vue") // a tab, saved as the others
	for _, m := range []struct {
		from, folder string
		files        map[string]string
	}{
		{"src/components/ItemCard.vue", "src/components/cards", map[string]string{"src/App.vue": "@/components/cards/ItemCard.vue", "src/router/index.ts": "@/components/cards/ItemCard.vue"}},
		{"src/stores/cart.ts", "src/stores/shop", map[string]string{"src/App.vue": "@/stores/shop/cart", "src/components/ItemCard.vue": "@/stores/shop/cart"}},
	} {
		before := map[string]string{}
		for name := range m.files {
			before[name] = readFile(t, root, name)
		}
		moveThrough(t, d, m.from, m.folder)
		for name, want := range m.files {
			if text := readFile(t, root, name); strings.Count(text, "'"+want+"'") != 1 {
				t.Errorf("%s does not import %s once:\n%s", name, want, text)
			}
		}
		t.Log(s.notice)
		s.focus.Select(int(PaneTree))
		d.Send(flatte.MenuEvent{ID: mUndo})
		waitFor(t, d, "Undo", func(s *State) bool { return idle(s) && strings.HasPrefix(s.notice, "Undo") })
		for name, want := range before {
			if got := readFile(t, root, name); got != want {
				t.Errorf("%s is not as it was:\n%s", name, got)
			}
		}
	}
}

// moveThrough moves id to folder with Move to Folder…, applying all of what
// the preview shows.
func moveThrough(t *testing.T, d *flatest.Driver[State], id, folder string) {
	t.Helper()
	d.Send(flatte.MenuEvent{ID: actMovePath + actSep + id})
	waitFor(t, d, "the folders", func(s *State) bool { return s.mover.open && s.mover.folders != nil })
	typeText(d, folder)
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the preview", func(s *State) bool {
		if s.notice != "" && s.fileOp == nil && s.renamePreview == nil {
			t.Fatalf("no preview: %q", s.notice)
		}
		return s.renamePreview != nil && len(s.renamePreview.rows) > 0
	})
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the change", func(s *State) bool { return idle(s) && s.notice != "" })
}

// What the servers say where one reads: a name's type, its uses, links,
// colors and the format of a part, through the real servers.
func TestVueRealReading(t *testing.T) {
	d, _ := realShop(t, map[string]string{"src/Reading.vue": readingVue, "src/reading.ts": readingTS, "src/base.css": "a {}\n"})
	s := d.State()
	s.deps.trueColor = func() bool { return true }
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	said := func(what string, ok func() bool) {
		t.Helper()
		for until := time.Now().Add(20 * time.Second); !ok(); d.Settle() {
			if time.Now().After(until) {
				t.Fatalf("%s: not in 20 s; notice %q\n%s", what, s.notice, frameText(d.Frame()))
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	at := func(line, col int) { // the caret there, and an event as any move is
		s.currentFile().doc.SetCursor(buffer.Pos{Line: line, Col: col - 1}, false)
		d.Send(key(flatte.KeyRight))
	}
	back := func(path string) {
		t.Helper()
		d.Send(cmdKey('['))
		said("back in "+path, func() bool { return s.currentFile().path == path && s.currentFile().ready() })
	}
	marks := func(what string, want ...namePlace) {
		t.Helper()
		d.Advance(nameMarksDelay + 1)
		said("the uses of "+what, func() bool { return len(markedNames(d)) > 0 })
		if got := markedNames(d); !slices.Equal(got, want) {
			t.Errorf("%s is marked at %v, want %v", what, got, want)
		}
	}
	format := func(line int, want string) {
		t.Helper()
		view := s.currentFile().doc
		view.SetCursor(buffer.Pos{Line: line}, false)
		view.SetCursor(buffer.Pos{Line: line, Col: len(view.Line(line))}, true)
		rest := slices.Delete(strings.Split(view.Text().String(), "\n"), line, line+1)
		d.Send(cmdKey('l', flatte.ModAlt))
		said("the format of a line", func() bool { return view.Line(line) == want })
		if !slices.Equal(rest, slices.Delete(strings.Split(view.Text().String(), "\n"), line, line+1)) {
			t.Errorf("the rest changed:\n%s", view.Text())
		}
		if view.SelectedText() == "" {
			t.Error("the selection went")
		}
		d.Send(cmdKey('z'))
	}

	openAll(t, d, "src/reading.ts")
	said("TypeScript's server", func() bool { return s.offersFor(s.currentFile().openFile).Highlights })
	at(3, 6)
	marks("count", namePlace{3, 4, 9, true}, namePlace{4, 0, 5, true}, namePlace{5, 12, 17, false}, namePlace{6, 8, 13, true})
	at(5, 21)
	d.Send(cmdKey('b', flatte.ModShift))
	said("the type of one", func() bool { return s.currentFile().doc.Cursor() == (buffer.Pos{Line: 0, Col: 17}) })
	d.Send(cmdKey('['))
	format(6, "if (one) { count = 2 }")

	openAll(t, d, "src/Reading.vue")
	said("Vue's server and TypeScript's", func() bool {
		o := s.offersFor(s.currentFile().openFile)
		return o.Highlights && o.Colors && o.TypeDefinition
	})
	at(2, 7)
	marks("shown", namePlace{2, 6, 11, true}, namePlace{5, 28, 33, false})
	at(5, 30)
	marks("shown in the template", namePlace{2, 6, 11, true}, namePlace{5, 28, 33, false})
	d.Send(cmdKey('b', flatte.ModShift))
	said("the type of shown", func() bool { return s.currentFile().path == "src/reading.ts" })
	back("src/Reading.vue")
	d.Send(key(flatte.KeyRight))
	d.Advance(extrasDelay + 1)
	f := s.currentFile()
	said("the swatches and links", func() bool { return len(f.extras.colors.lines) == 1 && len(f.extras.links) >= 2 })
	if !strings.Contains(frameText(d.Frame()), "color: ■ #336699; background: ■ red") {
		t.Errorf("no swatches:\n%s", frameText(d.Frame()))
	}
	commandClick(t, d, buffer.Pos{Line: 7, Col: 12})
	said("the imported style", func() bool { return s.currentFile().path == "src/base.css" })
	back("src/Reading.vue")
	commandClick(t, d, buffer.Pos{Line: 5, Col: 21})
	said("the class's rule", func() bool { return f.doc.Cursor().Line == 8 })
	at(8, 18)
	d.Send(flatte.MenuEvent{ID: mQuickFix})
	said("the color's notations", func() bool {
		return slices.ContainsFunc(s.quickFix.actions, func(a fixAction) bool { return a.title == "rgb(51, 102, 153)" })
	})
	d.Send(key(flatte.KeyEscape))
	format(3, "const other = 1")
}

const (
	readingTS  = "export interface Item { price: number }\nexport const one: Item = { price: 1 }\n\nlet count = 0\ncount = 1\nconsole.log(count, one)\nif(one){count=2}\n"
	readingVue = "<script setup lang=\"ts\">\nimport { one } from './reading'\nconst shown = one\nconst   other=1\n</script>\n<template><p class=\"card\">{{shown }} {{ other }}</p></template>\n<style scoped lang=\"scss\">\n@import './base.css';\n.card { color: #336699; background: red }\n</style>\n"
)
