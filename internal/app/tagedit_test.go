package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

// codeAtBar opens name holding text without its "|", the caret there.
func codeAtBar(t *testing.T, name, text string) *flatest.Driver[State] {
	t.Helper()
	at := strings.Index(text, "|")
	before := text[:at]
	line := strings.Count(before, "\n")
	return codeAt(t, name, before+text[at+1:], line, at-strings.LastIndex(before, "\n")-1)
}

// withCaret is the text shown with "|" at the caret.
func withCaret(d *flatest.Driver[State]) string {
	doc := d.State().currentFile().doc
	text, _ := doc.Text().Replace(doc.Cursor(), doc.Cursor(), "|")
	return strings.TrimSuffix(text.String(), "\n")
}

func TestTypingClosesTags(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, file, text, typed, want string }{
		{"a component", "a.vue", "|", "<template>", "<template>|</template>"},
		{"a script", "a.vue", "|\n<template></template>\n", "<script setup lang=\"ts\">", "<script setup lang=\"ts\">|</script>\n<template></template>"},
		{"in a template", "a.vue", "<template>\n  |\n</template>\n", "<NTag :a=\"b\">", "<template>\n  <NTag :a=\"b\">|</NTag>\n</template>"},
		{"over several lines", "a.vue", "<template>\n  <NTag\n    a|\n</template>\n", ">", "<template>\n  <NTag\n    a>|</NTag>\n</template>"},
		{"inside one of its name", "a.html", "<div>\n  |\n</div>\n", "<div>", "<div>\n  <div>|</div>\n</div>"},
		{"its end is there", "a.html", "<div|</div>\n", ">", "<div>|</div>"},
		{"its end is lines below", "a.vue", "<template>\n  <a|\n    b\n  </a>\n</template>\n", ">", "<template>\n  <a>|\n    b\n  </a>\n</template>"},
		{"braces before an end tag", "a.vue", "<template>\n  <p|\n</template>\n", ">{{ a", "<template>\n  <p>{{ a|}}</p>\n</template>"},
		{"void", "a.html", "|", "<br>", "<br>|"},
		{"alone", "a.vue", "<template>\n|\n</template>\n", "<NTag/>", "<template>\n<NTag/>|\n</template>"},
		{"a comparison in an expression", "a.vue", "<template>\n  <p>{{ a |</p>\n</template>\n", "> b", "<template>\n  <p>{{ a > b|</p>\n</template>"},
		{"an arrow in an attribute", "a.vue", "<template>\n  <a @b=\"() =|\"></a>\n</template>\n", ">", "<template>\n  <a @b=\"() =>|\"></a>\n</template>"},
		{"a script's generic", "a.vue", "<script setup lang=\"ts\">\nconst a = ref|\n</script>\n", "<string>", "<script setup lang=\"ts\">\nconst a = ref<string>|\n</script>"},
		{"JSX", "a.tsx", "const a = () => (\n  |\n)\n", "<Card a={b}>", "const a = () => (\n  <Card a={b}>|</Card>\n)"},
		{"a fragment", "a.tsx", "const a = () => (\n  |\n)\n", "<>", "const a = () => (\n  <>|</>\n)"},
		{"JSX in JavaScript", "a.jsx", "return |\n", "<p>", "return <p>|</p>"},
		{"a TSX generic", "a.tsx", "const a = useState|\n", "<string>", "const a = useState<string>|"},
		{"a comparison", "a.tsx", "if (a <b && c |)\n", ">", "if (a <b && c >|)"},
		{"a string", "a.tsx", "const a = '<p|'\n", ">", "const a = '<p>|'"},
		{"no JSX in TypeScript", "a.ts", "const a = |\n", "<p>", "const a = <p>|"},
		{"Svelte", "a.svelte", "{#if a}\n  |\n{/if}\n", "<Card on:x={() => y}>", "{#if a}\n  <Card on:x={() => y}>|</Card>\n{/if}"},
		{"Astro's expressions", "a.astro", "---\n---\n<ul>{a.map((b) => |)}</ul>\n", "<li>", "---\n---\n<ul>{a.map((b) => <li>|</li>)}</ul>"},

		{"</ ends the open one", "a.vue", "<template>\n  <p>a|\n</template>\n", "</", "<template>\n  <p>a</p>|\n</template>"},
		{"</ of the nearest", "a.html", "<ul><li>a</li>|\n", "</", "<ul><li>a</li></ul>|"},
		{"</ goes over the end there", "a.html", "<p>a|</p>\n", "</", "<p>a</p>|"},
		{"</ with all of them ended", "a.html", "<p>a</p>|\n", "</", "<p>a</p></|"},
		{"</ in JSX", "a.tsx", "const a = <p>b|\n", "</", "const a = <p>b</p>|"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := codeAtBar(t, c.file, c.text)
			typeText(d, c.typed)
			if got := withCaret(d); got != c.want {
				t.Fatalf("typed %q:\n%s\nwant\n%s", c.typed, got, c.want)
			}
		})
	}
}

func TestOneUndoTakesAClosingTagBack(t *testing.T) {
	t.Parallel()
	d := codeAtBar(t, "a.html", "|\n")
	typeText(d, "<div>")
	d.Send(cmdKey('z'))
	if got := withCaret(d); got != "<div>|" {
		t.Fatalf("undo leaves %q", got)
	}
	d.Send(cmdKey('z'))
	if got := withCaret(d); got != "|" {
		t.Fatalf("a second leaves %q", got)
	}
	d.State().settings.cfg.Editor.NoAutoClose = true
	typeText(d, "<div>")
	if got := withCaret(d); got != "<div>|" {
		t.Fatalf("turned off: %q", got)
	}
}

func TestClosingTagsAtEveryCaret(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "a.html", "<p\n<b\n", 0, 2)
	doc := d.State().currentFile().doc
	doc.SetSels([]editor.Sel{{Anchor: buffer.Pos{Col: 2}, Cursor: buffer.Pos{Col: 2}}, {Anchor: buffer.Pos{Line: 1, Col: 2}, Cursor: buffer.Pos{Line: 1, Col: 2}}}, 0)
	typeText(d, ">x")
	if got := bufferText(d); !strings.HasPrefix(got, "<p>x</p>\n<b>x</b>") {
		t.Fatalf("at two carets: %q", got)
	}
}

func TestEnterBetweenTags(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, file, text, want string }{
		{"between a pair", "a.vue", "<template>|</template>\n", "<template>\n  |\n</template>"},
		{"nested", "a.vue", "<template>\n  <p>|</p>\n</template>\n", "<template>\n  <p>\n    |\n  </p>\n</template>"},
		{"a tag over lines", "a.vue", "<template>\n  <p\n    a>|</p>\n</template>\n", "<template>\n  <p\n    a>\n    |\n  </p>\n</template>"},
		{"after a start tag", "a.vue", "<template>\n  <p>|\n  </p>\n</template>\n", "<template>\n  <p>\n    |\n  </p>\n</template>"},
		{"after an end tag", "a.vue", "<template>\n  <p></p>|\n</template>\n", "<template>\n  <p></p>\n  |\n</template>"},
		{"after a void one", "a.html", "<div>\n  <br>|\n</div>\n", "<div>\n  <br>\n  |\n</div>"},
		{"JSX", "a.tsx", "const a = (\n  <p>|</p>\n)\n", "const a = (\n  <p>\n    |\n  </p>\n)"},
		{"a script", "a.vue", "<script setup lang=\"ts\">|</script>\n<template>\n  <p />\n</template>\n", "<script setup lang=\"ts\">\n|\n</script>\n<template>\n  <p />\n</template>"},
		{"a comparison", "a.tsx", "if (a >|\n  b) {\n}\n", "if (a >\n|\n  b) {\n}"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := codeAtBar(t, c.file, c.text)
			d.State().settings.cfg.Editor.SpacesForTab, d.State().settings.cfg.Editor.TabWidth = true, 2
			d.Send(key(flatte.KeyEnter))
			if got := withCaret(d); got != c.want {
				t.Fatalf("Enter:\n%s\nwant\n%s", got, c.want)
			}
			d.Send(cmdKey('z'))
			if got := withCaret(d); got != strings.TrimSuffix(c.text, "\n") {
				t.Fatalf("one undo leaves\n%s", got)
			}
		})
	}
}

func TestATagsNameChangesItsEnd(t *testing.T) {
	t.Parallel()
	back := key(flatte.KeyBackspace)
	for _, c := range []struct {
		name, file, text string
		keys             []flatte.Event
		want             string
	}{
		{"typed on", "a.vue", "<template>\n  <p| a=\"b\">\n    c\n  </p>\n</template>\n", []flatte.Event{char('r'), char('e')}, "<template>\n  <pre| a=\"b\">\n    c\n  </pre>\n</template>"},
		{"emptied and typed", "a.html", "<b|><b>c</b></b>\n", []flatte.Event{back, char('i')}, "<i|><b>c</b></i>"},
		{"emptied before an attribute", "a.html", "<b| c>d</b>\n", []flatte.Event{back, char('i')}, "<i| c>d</i>"},
		{"by a word", "a.tsx", "const a = <Card| b={c}>d</Card>\n", []flatte.Event{flatte.KeyEvent{Key: flatte.KeyBackspace, Mod: flatte.ModAlt}, char('P')}, "const a = <P| b={c}>d</P>"},
		{"a space after it", "a.html", "<b|>c</b>\n", []flatte.Event{char(' '), char('d')}, "<b d|>c</b>"},
		{"pasted", "a.html", "<b|>c</b>\n", []flatte.Event{flatte.PasteEvent{Text: "ig"}}, "<big|>c</big>"},
		{"a new tag inside one", "a.html", "<b>\n<|\n</b>\n", []flatte.Event{char('b'), char('r')}, "<b>\n<br|\n</b>"},
		{"the end tag alone", "a.html", "<b>c</b|>\n", []flatte.Event{char('r')}, "<b>c</br|>"},
		{"a script's", "a.vue", "<script setup lang=\"ts\">\nconst a = ref<b|>()\n</script>\n", []flatte.Event{char('c')}, "<script setup lang=\"ts\">\nconst a = ref<bc|>()\n</script>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := codeAtBar(t, c.file, c.text)
			for _, k := range c.keys {
				d.Send(k)
			}
			d.Settle()
			if got := withCaret(d); got != c.want {
				t.Fatalf("got\n%s\nwant\n%s", got, c.want)
			}
			for range c.keys {
				if d.State().currentFile().doc.Dirty() {
					d.Send(cmdKey('z'))
				}
			}
			if got, want := bufferText(d), strings.Replace(c.text, "|", "", 1); strings.TrimSuffix(got, "\n") != strings.TrimSuffix(want, "\n") {
				t.Fatalf("undone: %q, want %q", got, want)
			}
		})
	}
	d := codeAtBar(t, "a.html", "<p|>a</p>\n")
	d.State().settings.cfg.Editor.NoTagRename = true
	typeText(d, "re")
	if got := withCaret(d); got != "<pre|>a</p>" {
		t.Fatalf("turned off: %q", got)
	}
}
