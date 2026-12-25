package modules

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

// made is source, whose name at the first | is missing, with what Missing
// adds, | where the caret goes; "" when it offers nothing.
func made(t *testing.T, files map[string]string, source string) string {
	t.Helper()
	before, after, ok := strings.Cut(source, "|")
	if !ok {
		t.Fatalf("no | in %q", source)
	}
	files["src/App.vue"] = before + after
	r := project(t, files)
	r.Globals = []string{filepath.Join(r.Root, "auto-imports.d.ts")}
	at := buffer.Pos{Line: strings.Count(before, "\n"), Col: len(before) - strings.LastIndexByte(before, '\n') - 1}
	m, ok := r.Missing(filepath.Join(r.Root, "src/App.vue"), at, "  ")
	if !ok {
		return ""
	}
	lines := strings.Split(before+after, "\n")
	for i := len(m.Edits) - 1; i >= 0; i-- {
		e := m.Edits[i]
		l := lines[e.At.Line]
		lines[e.At.Line] = l[:e.At.Col] + e.Text + l[e.At.Col:]
	}
	lines = strings.Split(strings.Join(lines, "\n"), "\n")
	l := lines[m.Caret.Line]
	lines[m.Caret.Line] = l[:m.Caret.Col] + "|" + l[m.Caret.Col:]
	return strings.Join(lines, "\n")
}

func TestMissing(t *testing.T) {
	t.Parallel()
	page := func(script, template string) string {
		return "<script setup lang=\"ts\">\n" + script + "</script>\n\n<template>\n  " + template + "\n</template>\n"
	}
	const row = "import Row from './Row.vue'\n"
	for _, c := range []struct {
		name, script, use string // the use with | before the missing name
		want              string // the script after
	}{
		{"handler of a declared event", row, `<Row @pick="|onPick" />`, row + "\nfunction onPick(id: number, name?: string) {\n  |\n}\n"},
		{"call with the event", row, `<Row @pick="|onPick('a', $event)" />`, row + "\nfunction onPick(value: string, id: number) {\n  |\n}\n"},
		{"event known by how it is sent", row, `<Row @drop="|onDrop" />`, row + "\nfunction onDrop(item: unknown) {\n  |\n}\n"},
		{"event that says nothing", row, `<Row @open="|onOpen" />`, row + "\nfunction onOpen() {\n  |\n}\n"},
		{"element's event", "const a = 1;\n", `<p @click.stop="|go" />`, "const a = 1;\n\nfunction go(event: MouseEvent) {\n  |\n}\n"},
		{"component not known", "", `<Other @pick="|go" />`, "function go() {\n  |\n}\n"},
		{"ref with nothing there", "", `<p :value="|total" />`, "import { ref } from 'vue'\n\nconst total = ref(|)\n"},
		{"ref beside the others", "import { ref } from 'vue';\nconst a = ref(1); // one\nfunction go() {}\n", `<p :value="|total" />`, "import { ref } from 'vue';\nconst a = ref(1); // one\nconst total = ref(|);\nfunction go() {}\n"},
		{"ref added to the import", "import { computed } from 'vue'\nconst a = computed(() => 1)\n", `<p>{{ |total }}</p>`, "import { computed, ref } from 'vue'\n\nconst total = ref(|)\nconst a = computed(() => 1)\n"},
		{"ref that comes by itself", "const a = computed(() => 1)\n", `<p v-if="|open" />`, "const open = ref(|)\n\nconst a = computed(() => 1)\n"},
		{"short binding", "import { ref } from 'vue'\n", `<p |:user-name />`, "import { ref } from 'vue'\n\nconst userName = ref(|)\n"},
	} {
		files := map[string]string{"src/Row.vue": "<script setup lang=\"ts\">\nconst emit = defineEmits<{ pick: [id: number, name?: string]; drop: any; open: any }>()\nemit('drop', props.item)\n</script>\n"}
		use := c.use
		if c.name == "short binding" { // the server marks the name without its colon
			use = `<p :|user-name />`
		}
		want := page(c.want, strings.Replace(use, "|", "", 1))
		if got := made(t, files, page(c.script, use)); got != want {
			t.Errorf("%s:\n%s\nwant\n%s", c.name, got, want)
		}
	}
	for name, source := range map[string]string{
		"declared":              page("const total = 1\n", `<p :value="|total" />`),
		"imported":              page("import { total } from './a'\n", `<p :value="|total" />`),
		"a property's":          page("const a = {}\n", `<p :value="a.|total" />`),
		"a loop's":              page("", `<p v-for="total in 3" :value="{ a: ((|total) => total) }" />`),
		"Vue's":                 page("const a = |computed(() => 1)\n", `<p />`),
		"a value in the script": page("console.log(|total)\n", `<p />`),
		"no setup":              "<script>\nexport default {}\n</script>\n<template>\n  <p @click=\"|go\" />\n</template>\n",
		"the other script":      "<script>\n|go()\n</script>\n<script setup>\nconst a = 1\n</script>\n",
	} {
		if got := made(t, map[string]string{}, source); got != "" {
			t.Errorf("%s: made\n%s", name, got)
		}
	}
	if got := made(t, map[string]string{"auto-imports.d.ts": "declare global {\n  const ref: typeof import('vue')['ref']\n}\n"}, page("", `<p :value="|total" />`)); !strings.HasPrefix(got, "<script setup lang=\"ts\">\nconst total = ref(|)\n</script>") {
		t.Errorf("with ref imported by the build:\n%s", got)
	}
	if got := made(t, map[string]string{}, "<script setup>\n  const a = 1\n\n  |load('x', a)\n</script>\n"); got != "<script setup>\n  const a = 1\n\n  load('x', a)\n\n  function load(value, a) {\n    |\n  }\n</script>\n" {
		t.Errorf("a call in an indented script:\n%s", got)
	}
}
