package symbols

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

const vueFixture = `<script lang="ts">
export default {
  name: 'Card',
}
</script>

<script setup lang="ts">
import { ref } from 'vue'
import { api } from './api'

// Loads the
// items.
async function load(id: number) {
  return api.get(id)
}
// #region Totals
const total = 1
// #endregion
class Row {
  open() {}
}
</script>

<template>
  <!-- #region List -->
  <ul
    class="list">
    <li :class="{
      on: total,
    }">
      {{ total }}
    </li>
  </ul>
  <!-- #endregion -->
</template>

<style>
.list {
  color: red;
}
</style>
`

func wantFolds(t *testing.T, folds []Fold, want ...[2]int) {
	t.Helper()
	for _, w := range want {
		if got, ok := foldAt(folds, w[0]); !ok || got.End != w[1] {
			t.Errorf("fold at line %d is %v (%v), want %v", w[0]+1, got, ok, w)
		}
	}
}

func TestInspectVue(t *testing.T) {
	t.Parallel()
	for _, source := range []string{vueFixture, strings.ReplaceAll(vueFixture, "\n", "\r\n")} {
		got := Inspect("vue", source, 4)
		wantFolds(t, got.Folds,
			[2]int{0, 4}, [2]int{1, 3}, [2]int{6, 21}, [2]int{7, 8}, [2]int{10, 11}, [2]int{12, 14}, [2]int{15, 17}, [2]int{18, 20},
			[2]int{23, 34}, [2]int{24, 33}, [2]int{25, 32}, [2]int{27, 31}, [2]int{36, 40}, [2]int{37, 39})
		at := map[string]Symbol{}
		for _, s := range got.Symbols {
			at[s.Name] = s
		}
		for name, want := range map[string]Symbol{
			"load": {Name: "load", Kind: KindFunction, Line: 12, Col: 15, EndLine: 14},
			"Row":  {Name: "Row", Kind: KindClass, Line: 18, Col: 6, EndLine: 20},
			"open": {Name: "open", Kind: KindMethod, Container: "Row", Line: 19, Col: 2, EndLine: 19},
		} {
			if at[name] != want {
				t.Errorf("%s is %+v, want %+v", name, at[name], want)
			}
		}
	}
	if !Indexable("src/Card.vue", "vue") || len(Extract("vue", vueFixture)) == 0 {
		t.Error("a component's definitions are left out of the project's")
	}
}

func TestFoldsOfElementsImportsAndRegions(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		lang, source string
		want         [][2]int
	}{
		{"tsx", "import a from 'a'\nimport b from 'b'\n\nconst A = () => (\n  <div\n    id=\"x\">\n    <Own\n      a={1} />\n  </div>\n)\n", [][2]int{{0, 1}, {4, 8}, {6, 7}}},
		{"typescript", "const a = b(() =>\n  c,\n)\n", [][2]int{{0, 2}}},
		{"javascript", "const a = <b>\n  x\n</b>\n", [][2]int{{0, 2}}},
		{"xml", "<a>\n  <b>\n    x\n  </b>\n</a>\n", [][2]int{{0, 4}, {1, 3}}},
		{"html", "<ul>\n  <li>\n    x\n  </li>\n</ul>\n", [][2]int{{0, 4}, {1, 3}}},
		{"svelte", "{#if a}\n  <b>\n  </b>\n{/if}\n", [][2]int{{0, 3}, {1, 2}}},
		{"astro", "---\nconst a = 1\n---\n<ul>\n  {a.map(x => (\n    <li>\n      {x}\n    </li>\n  ))}\n</ul>\n", [][2]int{{0, 2}, {3, 9}, {5, 7}}},
		{"python", "import a\nfrom b import c\n\n# region Totals\n# one\n# two\nx = 1\n# endregion\n", [][2]int{{0, 1}, {3, 7}, {4, 5}}},
		{"go", "package p\n\n// region of the map\n// goes here\n\n// #region A\nvar a = 1\n\n// #endregion\n", [][2]int{{5, 8}}},
		{"java", "import a.B;\nimport a.C;\n\n// one\n// two\nclass A {\n}\n", [][2]int{{0, 1}, {3, 4}, {5, 6}}},
		{"rust", "use a::b;\nuse a::c;\n\n/// one\n/// two\nfn f() {\n}\n", [][2]int{{0, 1}, {3, 4}, {5, 6}}},
		{"c", "#include <a.h>\n#include <b.h>\n\nint main() {\n}\n", [][2]int{{0, 1}, {3, 4}}},
		{"css", "/* #region a */\n.a {\n  b: c;\n}\n/* #endregion */\n", [][2]int{{0, 4}, {1, 3}}},
		{"json", "{\n  \"a\": [\n    1\n  ]\n}\n", [][2]int{{0, 4}, {1, 3}}},
	} {
		got := Inspect(tt.lang, tt.source, 4).Folds
		t.Run(tt.lang, func(t *testing.T) { wantFolds(t, got, tt.want...) })
	}
	mark := Inspect("swift", "// MARK: - One\nlet a = 1\n\n// MARK: - Two\nlet b = 1\n", 4).Folds
	if len(mark) != 0 {
		t.Errorf("a MARK folds: %v", mark)
	}
}

func TestPlacesInANestedLanguage(t *testing.T) {
	t.Parallel()
	source := "<template>\n  <p :a=\"f('x')\">it</p>\n</template>\n<script lang=\"ts\">\nfunction f(a: string) {\n  // note\n  const b = g(a + 'y')\n  return b\n}\n</script>\n"
	for _, tt := range []struct {
		at   buffer.Pos
		want string
	}{{buffer.Pos{Line: 1, Col: 13}, LiteralString}, {buffer.Pos{Line: 5, Col: 8}, LiteralComment}, {buffer.Pos{Line: 6, Col: 21}, LiteralString}, {buffer.Pos{Line: 6, Col: 9}, ""}} {
		if got := LiteralAt("vue", source, tt.at); got != tt.want {
			t.Errorf("at %v: %q, want %q", tt.at, got, tt.want)
		}
	}
	if at, ok := OpenerOf("vue", source, buffer.Pos{Line: 8, Col: 0}); !ok || at != (buffer.Pos{Line: 4, Col: 22}) {
		t.Errorf("the function's opener is %v %v", at, ok)
	}
	if got := ExpressionsAt("vue", source, buffer.Pos{Line: 6, Col: 17}); !slices.Contains(got, Span{From: buffer.Pos{Line: 6, Col: 12}, To: buffer.Pos{Line: 6, Col: 22}}) {
		t.Errorf("expressions %v", got)
	}
	st := NewStepper("vue", source)
	defer st.Close()
	r := Span{From: buffer.Pos{Line: 6, Col: 14}, To: buffer.Pos{Line: 6, Col: 14}}
	var widths []Span
	for {
		next, ok := st.Next(r)
		if !ok {
			break
		}
		widths, r = append(widths, next), next
	}
	if !slices.Contains(widths, Span{From: buffer.Pos{Line: 4, Col: 0}, To: buffer.Pos{Line: 8, Col: 1}}) || r.To.Line < 9 {
		t.Errorf("steps out of the call: %v", widths)
	}
}
