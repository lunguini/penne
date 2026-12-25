package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/symbols"
	"github.com/lunguini/penne/internal/syntax"
)

const vueSource = `<template>
  <p :class="{ on: open }">{{ label }}</p>
</template>

<script setup lang="ts">
import { ref } from 'vue'

function toggle(id: number) {
  return id
}
</script>

<style scoped>
.card {
  color: red;
}
</style>
`

// caretAfter puts the caret after text, where it first is.
func caretAfter(t *testing.T, d *flatest.Driver[State], text string) buffer.Pos {
	t.Helper()
	v := d.State().currentFile().doc
	for i := range v.Lines() {
		if j := strings.Index(v.Line(i), text); j >= 0 {
			p := buffer.Pos{Line: i, Col: j + len(text)}
			v.SetCursor(p, false)
			return p
		}
	}
	t.Fatalf("no %q in the file", text)
	return buffer.Pos{}
}

// Comments are those of the language at the caret.
func TestCommentsByTheLanguageAtTheCaret(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "Card.vue", vueSource)
	v := d.State().currentFile().doc
	for _, tt := range []struct{ at, line, block string }{
		{"return id", "  // return id", "  /* return id */"},
		{"color: red;", "  /* color: red; */", "  /* color: red; */"},
		{"{{ label }}</p>", `  <!-- <p :class="{ on: open }">{{ label }}</p> -->`, `  <!-- <p :class="{ on: open }">{{ label }}</p> -->`},
		{"<style scoped>", "<!-- <style scoped> -->", "<!-- <style scoped> -->"},
	} {
		p := caretAfter(t, d, tt.at)
		was := v.Line(p.Line)
		d.Send(flatte.MenuEvent{ID: mLineComment})
		if got := v.Line(p.Line); got != tt.line {
			t.Errorf("%q commented: %q, want %q", tt.at, got, tt.line)
		}
		d.Send(flatte.MenuEvent{ID: mLineComment})
		if got := v.Line(p.Line); got != was {
			t.Errorf("%q back: %q, want %q", tt.at, got, was)
		}
		from := buffer.Pos{Line: p.Line, Col: len(was) - len(strings.TrimLeft(was, " "))}
		v.SetSels([]editor.Sel{{Anchor: from, Cursor: buffer.Pos{Line: p.Line, Col: len(was)}}}, 0)
		d.Send(flatte.MenuEvent{ID: mBlockComment})
		if got := v.Line(p.Line); got != tt.block {
			t.Errorf("%q in a block comment: %q, want %q", tt.at, got, tt.block)
		}
		d.Send(cmdKey('z'))
	}
	// Several lines of a style, a blank one left alone.
	from := caretAfter(t, d, ".card {")
	v.SetSels([]editor.Sel{{Anchor: buffer.Pos{Line: from.Line}, Cursor: buffer.Pos{Line: from.Line + 2, Col: 1}}}, 0)
	was := v.Text().String()
	d.Send(flatte.MenuEvent{ID: mLineComment})
	if got := v.Line(from.Line) + "|" + v.Line(from.Line+1) + "|" + v.Line(from.Line+2); got != "/* .card { */|  /* color: red; */|/* } */" {
		t.Errorf("the rule commented: %q", got)
	}
	d.Send(flatte.MenuEvent{ID: mLineComment})
	if got := v.Text().String(); got != was {
		t.Errorf("the rule back: %q", got)
	}
}

// The language at a caret is what the file's colors say there; colors made
// for another language are not asked.
func TestTheLanguageAtTheCaretIsTheColorsAnswer(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "Card.vue", vueSource)
	f := d.State().currentFile()
	for at, want := range map[string]string{"return id": "typescript", "color: red;": "css", "<template>": "vue"} {
		p := caretAfter(t, d, at)
		if got := f.langAt(p); got != want || got != f.colors.LanguageAt(p) {
			t.Errorf("%q: %s (the colors say %s), want %s", at, got, f.colors.LanguageAt(p), want)
		}
	}
	f.lang = syntax.PlainText // the file's language moved on; its colors did not
	p := caretAfter(t, d, "return id")
	if got := f.langAt(p); got != syntax.PlainText {
		t.Fatalf("colors of another language answered %q, want the file's %q", got, syntax.PlainText)
	}
}

// Typing closes, indents and dedents as the language at the caret does.
func TestTypingByTheLanguageAtTheCaret(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "Card.vue", vueSource)
	v := d.State().currentFile().doc
	p := caretAfter(t, d, "return id")
	d.Send(key(flatte.KeyEnter))
	typeText(d, "if (id) {")
	d.Send(key(flatte.KeyEnter))
	typeText(d, "x = `a`")
	if got := v.Line(p.Line+1) + "|" + v.Line(p.Line+2) + "|" + v.Line(p.Line+3); got != "  if (id) {|      x = `a`|  }" {
		t.Errorf("typed in the script: %q", got)
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnd))
	d.Send(key(flatte.KeyEnter))
	typeText(d, "\t}")
	if got := v.Line(p.Line + 4); got != "}" {
		t.Errorf("a closer went to %q, want its opener's indentation", got)
	}
	caretAfter(t, d, "{{ label }}")
	typeText(d, " `")
	if got := v.Line(1); !strings.HasSuffix(got, "{{ label }} `</p>") {
		t.Errorf("a backtick in the template: %q", got)
	}
}

// The script's definitions are the file's: breadcrumbs, the Outline and Go
// to Symbol read them where they are.
func TestDefinitionsOfANestedScript(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "Card.vue", vueSource)
	s := d.State()
	f := s.currentFile()
	i := slices.IndexFunc(f.structure.symbols, func(sym symbols.Symbol) bool { return sym.Name == "toggle" })
	if i < 0 || f.structure.symbols[i].Line != 7 || f.structure.symbols[i].EndLine != 9 {
		t.Fatalf("definitions %+v", f.structure.symbols)
	}
	caretAfter(t, d, "return id")
	d.Settle()
	if frame := frameText(d.Frame()); !strings.Contains(frame, "ƒ toggle") || !strings.Contains(frame, "▾ <script setup") {
		t.Fatalf("no breadcrumb or arrow for the script:\n%s", frame)
	}
	if got := s.completionLang(); got == "" {
		s.completion.path, s.completion.start = f.path, f.doc.Cursor()
	}
	if got := s.completionLang(); got != "typescript" {
		t.Fatalf("completing in the script as %q", got)
	}
}
