package symbols

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

const moduleSource = `import def, { one, two as deux, type Three } from './a'
import * as all from "@/b"
import type { Four } from '../c'
import './side.css'
export { one, deux as zwei } from './d'
export * from './e'
export * as ns from './f'
export const x = 1, { y, z: [w] } = all
export function f(a: string): void
export function f(a: number): void
export function f(a: any) {}
export default f
export type T = string
export interface I {}
export enum E {}
export abstract class K {}
const page = () => import('./page.vue'), old = require('./old')
export { page as view }
declare const ambient: number
`

func TestReadModule(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		lang, source string
		at           int
	}{{"typescript", moduleSource, 0}, {"vue", "<template>\n  <p>{{ x }}</p>\n</template>\n<script setup lang=\"ts\">\n" + moduleSource + "</script>\n", 4}} {
		m := ReadModule(c.lang, c.source, Lines{})
		var paths, imports, exports, declared []string
		for _, p := range m.Paths {
			paths = append(paths, p.Path)
			if line := strings.Split(c.source, "\n")[p.At.From.Line]; line[p.At.From.Col:p.At.To.Col] != p.Path {
				t.Errorf("%s: %q is not at %v", c.lang, p.Path, p.At)
			}
		}
		for _, i := range m.Imports {
			imports = append(imports, i.Name+" "+i.Local+" "+i.Path)
		}
		for _, e := range m.Exports {
			exports = append(exports, strings.TrimSpace(e.Name+" "+e.Local+" "+e.From))
		}
		for name, at := range m.Declared {
			declared = append(declared, fmt.Sprintf("%s %d", name, at.Line-c.at))
		}
		slices.Sort(declared)
		for _, w := range []struct {
			what      string
			got, want []string
		}{
			{"paths", paths, []string{"./a", "@/b", "../c", "./side.css", "./d", "./e", "./f", "./page.vue", "./old"}},
			{"imports", imports, []string{"default def ./a", "one one ./a", "two deux ./a", "Three Three ./a", "* all @/b", "Four Four ../c"}},
			{"exports", exports, []string{"one one ./d", "zwei deux ./d", "*  ./e", "ns * ./f", "x x", "y y", "w w", "f f", "f f", "f f", "default f", "T T", "I I", "E E", "K K", "view page"}},
			{"declared", declared, []string{"E 14", "I 13", "K 15", "T 12", "ambient 18", "f 8", "old 16", "page 16", "w 7", "x 7", "y 7"}},
		} {
			if !slices.Equal(w.got, w.want) {
				t.Errorf("%s %s\n got %q\nwant %q", c.lang, w.what, w.got, w.want)
			}
		}
	}
}

func TestImportAt(t *testing.T) {
	t.Parallel()
	m := ReadModule("typescript", moduleSource, Lines{})
	for _, c := range []struct {
		pos  buffer.Pos
		word string
		want string
	}{
		{buffer.Pos{Line: 0, Col: 20}, "two", "two"}, {buffer.Pos{Line: 0, Col: 27}, "deux", "two"},
		{buffer.Pos{Line: 16, Col: 0}, "def", "default"}, {buffer.Pos{Line: 16, Col: 0}, "nothing", ""},
	} {
		if i, _ := m.ImportAt(c.pos, c.word); i.Name != c.want {
			t.Errorf("%s at %v is %q, want %q", c.word, c.pos, i.Name, c.want)
		}
	}
	if p, _ := m.PathAt(buffer.Pos{Line: 1, Col: 24}); p != "@/b" {
		t.Errorf("the path is %q", p)
	}
}

// What is half typed leaves the imports above it readable.
func TestReadModuleWithAnError(t *testing.T) {
	t.Parallel()
	m := ReadModule("typescript", "import { one } from './a'\nconst x = one.\n", Lines{})
	if _, ok := m.Import("one"); !ok {
		t.Fatalf("%+v", m)
	}
}
