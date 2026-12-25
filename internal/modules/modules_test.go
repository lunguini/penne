package modules

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

func project(t *testing.T, files map[string]string) *Resolver {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &Resolver{Root: root}
}

func TestResolve(t *testing.T) {
	t.Parallel()
	r := project(t, map[string]string{
		"tsconfig.json": "{ // the project's\n \"extends\": [\"./base\", \"@acme/tsconfig\"], \"compilerOptions\": {}, }",
		"base.json":     `{"compilerOptions":{"baseUrl":".","paths":{"@/*":["./src/*"],"~icons":["src/icons.ts"],"@/deep/*":["gone/*","other/*"]}}}`,
		"node_modules/@acme/tsconfig/tsconfig.json": `{"compilerOptions":{"strict":true}}`,
		"src/main.ts": "", "src/icons.ts": "", "src/a/index.ts": "", "src/a/util.ts": "", "src/a/Card.vue": "", "src/a/types.d.ts": "",
		"src/a.css": "", "other/x.ts": "",
		"packages/ui/tsconfig.json":     `{"files":[],"references":[{"path":"./tsconfig.app.json"},{"path":"./gone"}]}`,
		"packages/ui/tsconfig.app.json": `{"compilerOptions":{"paths":{"#/*":["${configDir}/lib/*"]}}}`,
		"packages/ui/lib/b.tsx":         "", "packages/ui/src/c.ts": "",
		"packages/js/jsconfig.json": `{"extends":"./jsconfig.json"}`, "packages/js/vite.config.js": "", "packages/js/src/d.js": "", "packages/js/e/f.js": "",
		"node_modules/lib/package.json": `{"main":"./cjs.js","types":"./index.d.ts"}`, "node_modules/lib/cjs.js": "", "node_modules/lib/index.d.ts": "", "node_modules/lib/sub/one.js": "",
		"node_modules/@s/exp/package.json": `{"exports":{".":{"import":{"types":"./t.d.mts","default":"./m.mjs"}},"./x/*":"./src/*.ts","./off":null}}`,
		"node_modules/@s/exp/t.d.mts":      "", "node_modules/@s/exp/m.mjs": "", "node_modules/@s/exp/src/y.ts": "",
	})
	for _, c := range []struct{ from, spec, want string }{
		{"src/main.ts", "./a", "src/a/index.ts"},
		{"src/main.ts", "./a/util", "src/a/util.ts"},
		{"src/main.ts", "./a/util.js", "src/a/util.ts"},
		{"src/main.ts", "./a/Card", "src/a/Card.vue"},
		{"src/main.ts", "./a/types", "src/a/types.d.ts"},
		{"src/main.ts", "./a.css?inline", "src/a.css"},
		{"src/a/util.ts", "..", ""},
		{"src/a/util.ts", ".", "src/a/index.ts"},
		{"src/main.ts", "@/a/Card.vue", "src/a/Card.vue"},
		{"src/main.ts", "@/deep/x", "other/x.ts"},
		{"src/main.ts", "~icons", "src/icons.ts"},
		{"src/main.ts", "src/a/util", "src/a/util.ts"},
		{"src/main.ts", "/src/main.ts", "src/main.ts"},
		{"src/main.ts", "./gone", ""},
		{"src/main.ts", "https://x.test/a.js", ""},
		{"packages/ui/src/c.ts", "#/b", "packages/ui/lib/b.tsx"},
		{"packages/ui/src/c.ts", "@/a", ""}, // the nearest configuration counts, as for TypeScript
		{"packages/js/e/f.js", "@/d", "packages/js/src/d.js"},
		{"src/main.ts", "lib", "node_modules/lib/index.d.ts"},
		{"src/main.ts", "lib/sub/one", "node_modules/lib/sub/one.js"},
		{"src/main.ts", "@s/exp", "node_modules/@s/exp/t.d.mts"},
		{"src/main.ts", "@s/exp/x/y", "node_modules/@s/exp/src/y.ts"},
		{"src/main.ts", "@s/exp/off", ""},
		{"src/main.ts", "node:fs", ""},
	} {
		got, _ := r.Resolve(filepath.Join(r.Root, c.from), c.spec)
		if got = strings.TrimPrefix(filepath.ToSlash(got), filepath.ToSlash(r.Root)+"/"); got != c.want {
			t.Errorf("%s from %s is %q, want %q", c.spec, c.from, got, c.want)
		}
	}
}

func TestExport(t *testing.T) {
	t.Parallel()
	r := project(t, map[string]string{
		"index.ts":  "export * from './loop'\nexport * from './store'\nexport { default as Card } from './Card.vue'\nexport { load as fetchIt } from './api'\nexport * as api from './api'\n",
		"loop.ts":   "export * from './index'\n",
		"store.ts":  "import { inner } from './inner'\nexport const useStore = 1\nexport { inner }\n",
		"inner.ts":  "\nexport function inner() {}\n",
		"api.ts":    "const load = 1\nexport { load }\nexport default { load }\n",
		"Card.vue":  "<template>\n  <p />\n</template>\n<script setup>\nconst a = 1\n</script>\n",
		"Old.vue":   "<script>\nexport default { name: 'Old' }\n</script>\n",
		"named.ts":  "export default function page() {}\n",
		"style.css": "",
	})
	for _, c := range []struct{ file, name, want string }{
		{"index.ts", "useStore", "store.ts 1:13"},
		{"index.ts", "inner", "inner.ts 1:16"},
		{"index.ts", "fetchIt", "api.ts 0:6"},
		{"index.ts", "Card", "Card.vue 3:0"},
		{"index.ts", "api", "api.ts 0:0"},
		{"index.ts", "gone", ""},
		{"api.ts", "default", "api.ts 2:0"},
		{"Old.vue", "default", "Old.vue 1:0"},
		{"named.ts", "default", "named.ts 0:24"},
		{"store.ts", "default", ""},
		{"style.css", "default", "style.css 0:0"},
	} {
		got := ""
		if p, ok := r.Export(filepath.Join(r.Root, c.file), c.name); ok {
			got = fmt.Sprintf("%s %d:%d", filepath.Base(p.File), p.At.Line, p.At.Col)
		}
		if got != c.want {
			t.Errorf("%s of %s is %q, want %q", c.name, c.file, got, c.want)
		}
	}
}

// where is p as "file line:col" from r's project.
func (r *Resolver) where(p Place, ok bool) string {
	if !ok {
		return ""
	}
	return fmt.Sprintf("%s %d:%d", strings.TrimPrefix(filepath.ToSlash(p.File), filepath.ToSlash(r.Root)+"/"), p.At.Line, p.At.Col)
}

const page = `<script setup lang="ts">
import { useCart, type Item } from '@/cart'
import * as api from './api'
import ItemCard from './ItemCard.vue'
const cart = useCart()
const box = ref(null)
function pick(id: number) { const cart = 1; return cart }
const options = { cart: 1, useCart }
</script>

<template>
  <p ref="box">cart {{ cart.total }}</p>
  <item-card @pick="pick(1)" @click.once="pick" @gone="pick" />
  <Global @change-lang="cart.set" />
  <Row v-for="item in cart" :key="item" />
</template>
`

func shop(t *testing.T) *Resolver {
	t.Helper()
	r := project(t, map[string]string{
		"tsconfig.json":                `{"compilerOptions":{"paths":{"@/*":["./src/*"]}}}`,
		"src/Page.vue":                 page,
		"src/cart.ts":                  "export interface Item {}\nexport const useCart = defineStore('cart', () => {\n  const total = 1\n  return { total }\n})\n",
		"src/api.ts":                   "export function load() {}\n",
		"src/ItemCard.vue":             "<script setup lang=\"ts\">\nconst emit = defineEmits<{ pick: [id: number] }>()\nemit('pick', 1)\n</script>\n",
		"src/Global.vue":               "<script setup>\nconst emit = defineEmits(['changeLang'])\n</script>\n<template>\n  <i @click=\"emit('changeLang')\" />\n</template>\n",
		"src/Other.vue":                "<script setup>\nimport Card from './ItemCard.vue'\nimport Row from './Global.vue'\n</script>\n<template>\n  <Card v-on:pick=\"a\" />\n  <Row @pick=\"a\" @changeLang=\"b\" />\n</template>\n",
		"components.d.ts":              "declare module 'vue' {\n  export interface GlobalComponents {\n    Global: typeof import('./src/Global.vue')['default']\n    Row: typeof import('ui')['Row']\n  }\n}\n",
		"node_modules/ui/package.json": `{"name":"ui","types":"dist/index.d.ts"}`, "node_modules/ui/dist/index.d.ts": "export declare const Row: number\n",
	})
	r.Globals = []string{filepath.Join(r.Root, "components.d.ts")}
	return r
}

func TestDefinition(t *testing.T) {
	t.Parallel()
	r := shop(t)
	file := filepath.Join(r.Root, "src/Page.vue")
	for mark, want := range map[string]string{
		"'@/ca|rt'":         "src/cart.ts 0:0",
		"{ use|Cart, type":  "src/cart.ts 1:13",
		"type It|em }":      "src/cart.ts 0:17",
		"cart = use|Cart()": "src/cart.ts 1:13",
		"return ca|rt }":    "src/Page.vue 6:34",
		"{ ca|rt: 1":        "",
		"1, use|Cart }":     "src/cart.ts 1:13",
		"{{ ca|rt.total":    "src/Page.vue 4:6",
		"cart.to|tal":       "",
		">ca|rt {{":         "",
		"ref=\"b|ox\"":      "src/Page.vue 5:6",
		"<item-|card":       "src/ItemCard.vue 0:0",
		"@pi|ck=":           "src/ItemCard.vue 1:27",
		"@cli|ck.once":      "",
		"@go|ne":            "",
		"=\"pi|ck(1)":       "src/Page.vue 6:9",
		"@change-|lang":     "src/Global.vue 1:27",
		"<Ro|w v-for":       "node_modules/ui/dist/index.d.ts 0:21",
		"in ca|rt\"":        "src/Page.vue 4:6",
		":key=\"it|em":      "",
	} {
		before, after, _ := strings.Cut(mark, "|")
		i := strings.Index(page, before+after)
		if i < 0 {
			t.Fatalf("no %s", mark)
		}
		head := page[:i+len(before)]
		pos := buffer.Pos{Line: strings.Count(head, "\n"), Col: len(head) - strings.LastIndex(head, "\n") - 1}
		if got := r.where(r.Definition(file, pos)); got != want {
			t.Errorf("%s leads to %q, want %q", mark, got, want)
		}
	}
}

func TestEventUsages(t *testing.T) {
	t.Parallel()
	r := shop(t)
	var files []string
	for _, f := range []string{"Page", "ItemCard", "Global", "Other"} {
		files = append(files, filepath.Join(r.Root, "src", f+".vue"))
	}
	for _, c := range []struct {
		file string
		pos  buffer.Pos
		want string
	}{
		{files[1], buffer.Pos{Line: 2, Col: 7}, "src/ItemCard.vue 1:27 | src/ItemCard.vue 2:6, src/Page.vue 12:14, src/Other.vue 5:13"},
		{files[0], buffer.Pos{Line: 12, Col: 15}, "src/ItemCard.vue 1:27 | src/ItemCard.vue 2:6, src/Page.vue 12:14, src/Other.vue 5:13"},
		{files[2], buffer.Pos{Line: 1, Col: 30}, "src/Global.vue 1:27 | src/Global.vue 4:19, src/Page.vue 13:11, src/Other.vue 6:18"},
		{files[0], buffer.Pos{Line: 12, Col: 32}, ""},
	} {
		places, ok := r.EventUsages(c.file, c.pos, files)
		var said [2][]string
		for i, ps := range [][]Place{places.Declared, places.Used} {
			for _, p := range ps {
				said[i] = append(said[i], r.where(p, true))
			}
		}
		got := ""
		if ok {
			got = strings.Join(said[0], ", ") + " | " + strings.Join(said[1], ", ")
		}
		if got != c.want {
			t.Errorf("%s %v\n got %s\nwant %s", filepath.Base(c.file), c.pos, got, c.want)
		}
	}
}

func TestDeclared(t *testing.T) {
	t.Parallel()
	r := shop(t)
	if got := r.where(r.Declared(Place{File: filepath.Join(r.Root, "src/cart.ts"), At: buffer.Pos{Line: 3, Col: 11}})); got != "src/cart.ts 2:8" {
		t.Fatalf("the store's total is at %q", got)
	}
}

// What a function gives back is told apart from an object made for a call,
// and a listener on a component nobody knows from one on a page's element.
func TestGivenBackAndUnsure(t *testing.T) {
	t.Parallel()
	r := project(t, map[string]string{
		"use.ts": "export function useChips() {\n  const picked = ref([])\n  return { picked }\n}\nconst left = 1\nscrollTo({ left })\n",
		"A.vue":  "<script setup>\nconst emit = defineEmits(['pick'])\n</script>\n",
		"B.vue":  "<script setup>\nimport A from './A.vue'\n</script>\n<template>\n  <A @pick=\"x\" />\n  <Lost @pick=\"x\" />\n  <component :is=\"A\" @pick=\"x\" />\n  <p @pick=\"x\" />\n</template>\n",
	})
	at := func(file string, line, col int) Place {
		return Place{File: filepath.Join(r.Root, file), At: buffer.Pos{Line: line, Col: col}}
	}
	for _, c := range []struct {
		line, col        int
		shorthand, given bool
	}{{2, 11, true, true}, {1, 8, false, true}, {5, 11, true, false}, {4, 6, false, false}} {
		if p := at("use.ts", c.line, c.col); r.Shorthand(p) != c.shorthand || r.GivenBack(p) != c.given {
			t.Errorf("%d:%d is a shorthand %v, given back %v", c.line, c.col, r.Shorthand(p), r.GivenBack(p))
		}
	}
	b := filepath.Join(r.Root, "B.vue")
	places, ok := r.EventUsages(filepath.Join(r.Root, "A.vue"), buffer.Pos{Line: 1, Col: 28}, []string{b})
	if want := []Place{at("B.vue", 5, 9), at("B.vue", 6, 22)}; !ok || places.Name != "pick" || !slices.Equal(places.Unsure, want) || !slices.Equal(places.Used, []Place{at("B.vue", 4, 6)}) {
		t.Errorf("%v %+v", ok, places)
	}
}

// A package's declarations lead to its code when it ships it.
func TestSource(t *testing.T) {
	t.Parallel()
	r := project(t, map[string]string{
		"node_modules/a/package.json": `{"name":"a"}`, "node_modules/a/dist/types/Box.d.ts": "export declare const Box: number\nexport declare class K { size(): void }\n",
		"node_modules/a/src/Box.ts":   "\nexport const Box = 1\nexport class K {\n  size() {}\n}\n",
		"node_modules/b/package.json": `{"name":"b"}`, "node_modules/b/dist/index.d.ts": "declare const merge: () => void\ndeclare const other: 1\n",
		"node_modules/b/src/index.ts": "export * from './lib'\n", "node_modules/b/src/lib.ts": "export const merge = () => {}\n",
		"node_modules/@c/ui/package.json": `{"name":"@c/ui"}`, "node_modules/@c/ui/es/Card.vue.d.ts": "declare const _default: {}\nexport default _default\n",
		"node_modules/@c/ui/src/Card.vue": "<script setup>\n</script>\n",
		"node_modules/d/package.json":     `{"name":"d"}`, "node_modules/d/index.d.ts": "export function f(): void\n", "node_modules/d/src/index.js": "export function f() {}\n",
	})
	for _, c := range []struct {
		file      string
		line, col int
		want      string
	}{
		{"a/dist/types/Box.d.ts", 0, 21, "node_modules/a/src/Box.ts 1:13"},
		{"a/dist/types/Box.d.ts", 1, 25, "node_modules/a/src/Box.ts 3:2"},
		{"a/dist/types/Box.d.ts", 0, 0, "node_modules/a/src/Box.ts 0:0"},
		{"b/dist/index.d.ts", 0, 14, "node_modules/b/src/lib.ts 0:13"},
		{"b/dist/index.d.ts", 1, 14, ""},
		{"@c/ui/es/Card.vue.d.ts", 0, 14, "node_modules/@c/ui/src/Card.vue 0:0"},
		{"d/index.d.ts", 0, 16, ""}, // JavaScript says less than its declarations
	} {
		if got := r.where(r.Source(Place{File: filepath.Join(r.Root, "node_modules", c.file), At: buffer.Pos{Line: c.line, Col: c.col}})); got != c.want {
			t.Errorf("%s:%d:%d leads to %q, want %q", c.file, c.line, c.col, got, c.want)
		}
	}
}
