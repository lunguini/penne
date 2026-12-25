package symbols

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

// at is where | stands in source, and source without it.
func at(t *testing.T, source string) (string, buffer.Pos) {
	t.Helper()
	before, after, ok := strings.Cut(source, "|")
	if !ok {
		t.Fatal("no caret")
	}
	return before + after, buffer.Pos{Line: strings.Count(before, "\n"), Col: len(before) - strings.LastIndex(before, "\n") - 1}
}

func TestBinding(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ lang, source, name, want string }{
		{"typescript", "const x = 1\nfunction f(x: number) { return |x }", "x", "1:11"},
		{"typescript", "const x = 1\nfunction f() { return |x }", "x", "0:6"},
		{"typescript", "const f = ({ a: [x] }) => { if (x) { let y = |x } }", "x", "0:17"},
		{"typescript", "import { x } from './x'\nexport const y = |x", "x", "0:9"},
		{"typescript", "for (const x of xs) { |x }", "x", "0:11"},
		{"typescript", "try {} catch (e) { |e }", "e", "0:14"},
		{"typescript", "function f<T>(a: T) { let b: |T }", "T", "0:11"},
		{"javascript", "const g = x => |x", "x", "0:10"},
		{"typescript", "{ const x = 1 }\n|x", "x", ""},
		{"vue", "<script setup>\nconst x = 1\n</script>\n<template>\n<p>{{ |x }}</p></template>", "x", "1:6"},
		{"vue", "<script setup>\nconst x = 1\n</script>\n<template>\n<p v-for=\"x in xs\">{{ |x }}</p></template>", "x", ""},
		{"vue", "<script setup>\nconst x = 1\n</script>\n<template>\n<p @a=\"x => go(|x)\" /></template>", "x", "4:7"},
	} {
		source, pos := at(t, c.source)
		got := ""
		if p, ok := Binding(c.lang, source, pos, c.name, Module{}, Lines{}); ok {
			got = fmt.Sprintf("%d:%d", p.Line, p.Col)
		}
		if got != c.want {
			t.Errorf("%s in %q is at %q, want %q", c.name, c.source, got, c.want)
		}
	}
}

func TestShorthand(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		"function s() {\n  const { loading: on } = l()\n  return { |on, off: 1 }\n}": "1:19",
		"function s() {\n  const on = 1\n  return { on: |on }\n}":                    "",
		"const { |on } = l()": "",
	} {
		text, pos := at(t, source)
		got := ""
		if p, ok := Shorthand("typescript", text, pos, Lines{}); ok {
			got = fmt.Sprintf("%d:%d", p.Line, p.Col)
		}
		if got != want {
			t.Errorf("%q: %q, want %q", source, got, want)
		}
	}
}

func TestEventsIn(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		"const emit = defineEmits<{ (e: 'a' | 'b', v: string): void; (e: 'c'): void }>()\nemit('a')": "a b c / a",
		"interface E { (e: 'a'): void }\nconst emit = defineEmits<E>()":                              "a /",
		"type E = { pick: [id: number]; 'update:x': []; done(): void }\ndefineEmits<E>()":            "pick update:x done /",
		"defineEmits<(e: 'a') => void>()":                                                            "a /",
		"defineEmits(['a', \"b\"])":                                                                  "a b /",
		"defineEmits({ a: null, b(x) { return x } })":                                                "a b /",
		"defineEmits<Elsewhere>()":                                                                   "/",
		"defineModel()\ndefineModel('open')":                                                         "update:modelValue update:open /",
		"export default { emits: ['a'], methods: { go() { this.$emit('a', { emits: ['no'] }) } } }":  "a / a",
		"export default defineComponent({ emits: { a: null }, setup(p, ctx) { ctx.emit('a') } })":    "a / a",
		"const other = { emits: ['a'] }":                                                             "/",
	} {
		file := "<script setup lang=\"ts\">\n" + source + "\n</script>\n<template>\n  <p @click=\"$emit('t')\" />\n</template>\n"
		e := EventsIn("vue", file, Lines{})
		var got []string
		for _, n := range e.Declared {
			got = append(got, n.Name)
		}
		got = append(got, "/")
		for _, n := range e.Sent {
			got = append(got, n.Name)
			if at, ok := e.At(n.At); !ok || at != n.Name {
				t.Errorf("%s is not at %v", n.Name, n.At)
			}
		}
		if s := strings.Join(got, " "); s != want+" t" {
			t.Errorf("%s\n got %q\nwant %q", source, s, want+" t")
		}
	}
	for attribute, want := range map[string]string{"@pick": "pick", "@change-lang.once": "change-lang", "v-on:changeLang": "change-lang", "@update:modelValue": "update:model-value", ":x": "", "@[x]": ""} {
		if got, ok := EventName(attribute); ok != (want != "") || ok && got != want {
			t.Errorf("%s is %q", attribute, got)
		}
	}
}

// A question on a component does not read its module again: with the file's
// lines and module as a Resolver has them, a name in the script or in its
// template costs a fraction of the module's read. Not in parallel: it
// counts allocations.
func TestBindingParsesTheScriptOnce(t *testing.T) {
	var b strings.Builder
	b.WriteString("<script setup lang=\"ts\">\nimport { ref } from 'vue'\n")
	for i := range 300 {
		fmt.Fprintf(&b, "const value%d = ref(%d)\nfunction read%d() { return value%d.value + %d }\n", i, i, i, i, i)
	}
	b.WriteString("const shown = ref(1)\n</script>\n<template>\n  <p>{{ shown }}</p>\n</template>\n")
	source := b.String()
	l := ReadLines("vue", source)
	m := ReadModule("vue", source, l)
	script := buffer.Pos{Line: slices.Index(l.Lines, "const shown = ref(1)"), Col: len("const shown = ")}
	template := buffer.Pos{Line: slices.Index(l.Lines, "  <p>{{ shown }}</p>"), Col: len("  <p>{{ ")}
	one := testing.AllocsPerRun(5, func() { ReadModule("vue", source, l) })
	inScript := testing.AllocsPerRun(5, func() { Binding("vue", source, script, "ref", m, l) })
	inTemplate := testing.AllocsPerRun(5, func() { Binding("vue", source, template, "shown", m, l) })
	if inScript > one/2 || inTemplate > one/2 {
		t.Errorf("%.0f allocations for a name in the script and %.0f for one in its template, %.0f for the module's read: the module was read again", inScript, inTemplate, one)
	}
}
