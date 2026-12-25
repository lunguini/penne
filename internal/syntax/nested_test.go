package syntax

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/penne/internal/buffer"
)

// A nested language that is a host itself is read over what its part is
// wrapped in, as one of its own is: its captures land on the part's bytes,
// whatever stands before them.
func TestANestedHostPartLandsOnItsOwnBytes(t *testing.T) {
	text := []byte("<div><script>let x = 1</script><b>t</b></div>")
	bare := partRanges("html", part{end: len(text), text: text}, 10)
	if len(bare) == 0 {
		t.Fatal("no captures")
	}
	const lead = 3
	wrapped := partRanges("html", part{start: lead, end: lead + len(text), before: "(", after: ")", text: text}, 10)
	moved := slices.Clone(wrapped)
	for i := range moved {
		moved[i].StartByte -= lead
		moved[i].EndByte -= lead
	}
	if !slices.Equal(moved, bare) {
		t.Fatalf("wrapped in ( ): %s\nbare: %s", rangesText(wrapped), rangesText(bare))
	}
	for _, r := range wrapped {
		if r.StartByte < 10+lead || r.EndByte > uint32(10+lead+len(text)) {
			t.Fatalf("a capture outside the part: %s", rangesText(wrapped))
		}
	}
}

func rangesText(rs []gotreesitter.HighlightRange) string {
	var out []string
	for _, r := range rs {
		out = append(out, fmt.Sprintf("%d:%d %s", r.StartByte, r.EndByte, r.Capture))
	}
	return strings.Join(out, ", ")
}

// vueLines is a component of about n lines: a template, a long script, a
// second script and a style.
func vueLines(n int) []string {
	lines := []string{"<template>", `  <div :class="{ on: open }">`}
	for i := range n / 10 {
		lines = append(lines, fmt.Sprintf(`    <p v-if="shown(%d)" class="row" @click="pick(%d)">{{ label(%d) + 1 }}</p>`, i, i, i))
	}
	lines = append(lines, "  </div>", "</template>", "", `<script setup lang="ts">`)
	for i := 0; len(lines) < n*8/10; i++ {
		lines = append(lines, fmt.Sprintf("// step%d answers.", i), fmt.Sprintf("function step%d(x: number): string {", i),
			"  if (x > 1) {", "    return `big ${x}`", "  }", "  return String(x)", "}", "")
	}
	lines = append(lines, "</script>", "", "<script>", "export default { name: 'Big' }", "</script>", "", `<style scoped lang="scss">`)
	for i := 0; len(lines) < n; i++ {
		lines = append(lines, fmt.Sprintf(".row%d {", i), "  color: #fff;", "}", "")
	}
	return append(lines, "</style>")
}

// kindOfText is the kind of text where it first is on line i.
func kindOfText(t *testing.T, line string, spans []Span, text string) Kind {
	t.Helper()
	at := strings.Index(line, text)
	if at < 0 {
		t.Fatalf("no %q in %q", text, line)
	}
	for _, s := range spans {
		if s.Start <= at && at < s.End {
			return s.Kind
		}
	}
	return KindNone
}

func wantKind(t *testing.T, c *Colors, lines []string, line int, text string, want Kind) {
	t.Helper()
	if got := kindOfText(t, lines[line], c.Line(line), text); got != want {
		t.Errorf("line %d %q: %q is kind %d, want %d", line+1, lines[line], text, got, want)
	}
}

func colorsOf(t *testing.T, path string, lines []string) *Colors {
	t.Helper()
	c := NewColors(path, sliceLines(lines))
	runJobs(t, c, 0, 1<<30)
	return c
}

// Every chunk of a long component starts in its own language.
func TestNestedLanguagesAcrossChunks(t *testing.T) {
	t.Parallel()
	lines := vueLines(4000)
	c := colorsOf(t, "Big.vue", lines)
	if n := len(c.chunkList()); n < 8 {
		t.Fatalf("%d chunks: the script crosses none", n)
	}
	seen := map[string]int{}
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "function "):
			wantKind(t, c, lines, i, "function", KindKeyword)
			wantKind(t, c, lines, i, "number", KindBuiltin)
			seen["script"]++
		case strings.HasPrefix(line, ".row"):
			wantKind(t, c, lines, i, "row", KindProperty)
			seen["style"]++
		case strings.Contains(line, "{{"):
			wantKind(t, c, lines, i, "label", KindMethod)
			wantKind(t, c, lines, i, "v-if", KindAttribute)
			wantKind(t, c, lines, i, "p v-if", KindTag)
			seen["template"]++
		}
	}
	if seen["script"] < 200 || seen["style"] < 100 || seen["template"] < 300 {
		t.Fatalf("looked at %v", seen)
	}
}

// A chunk that starts inside a tag, a value, a comment or an expression
// goes on with it.
func TestNestedChunkStartsInside(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		lang, before, line, text string
		want                     Kind
	}{
		{"vue", "<template>\n<a", `  class="x">`, "class", KindAttribute},
		{"vue", "<template>\n<a :b=\"", `  one(1)">`, "one", KindMethod},
		{"vue", "<template>\n<a b=\"", `  one two">`, "one", KindString},
		{"vue", "<template>\n{{", `  one(1) }}`, "one", KindMethod},
		{"vue", "<!-- a", `  b -->`, "b", KindComment},
		{"svelte", "<a on:x={() => {", `  one(1) }}>`, "one", KindMethod},
		{"astro", "---", "const a = 1", "const", KindKeyword},
		{"astro", "<p>{a.map((x) => (", "  <li>{x}</li>", "li", KindTag},
		{"html", "<script>", "const a = 1", "const", KindKeyword},
	} {
		h := hosts[tt.lang]
		before := strings.Split(tt.before, "\n")
		st := h.scan(h.start(), sliceLines(before), 0, len(before), nil)
		r, ok := highlightFrom(tt.lang, []string{tt.line, ""}, st)
		if !ok {
			t.Fatalf("%s did not highlight", tt.lang)
		}
		if got := kindOfText(t, tt.line, r.Lines[0], tt.text); got != tt.want {
			t.Errorf("%s after %q: %q in %q is %d, want %d", tt.lang, tt.before, tt.text, tt.line, got, tt.want)
		}
	}
}

// What is half typed in the template never takes the colors of the rest.
func TestHalfTypedTagKeepsTheRest(t *testing.T) {
	t.Parallel()
	for _, typed := range []string{
		"<", "<sp", "<span", "<span cl", "<span class=", `<span class="`, `<span class="a`, `<span :class="{`, `<span class='`,
		"{{", "{{ na", "{{ name }", "</", "</di", "<span>{{ a</span>", "<span @click=", `<span @click="go(`,
	} {
		lines := []string{
			"<template>", "  <div>", "    " + typed, "    <b title=\"t\">x</b>", "  </div>", "</template>", "",
			"<script>", "const a = 1", "</script>", "", "<style>", ".a { color: red; }", "</style>",
		}
		c := colorsOf(t, "Half.vue", lines)
		wantKind(t, c, lines, 3, "b ", KindTag)
		wantKind(t, c, lines, 3, "title", KindAttribute)
		wantKind(t, c, lines, 7, "script", KindTag)
		wantKind(t, c, lines, 8, "const", KindKeyword)
		wantKind(t, c, lines, 12, "color", KindProperty)
		if t.Failed() {
			t.Fatalf("after typing %q", typed)
		}
	}
	// A script whose end tag is gone ends where the next part starts.
	lines := []string{"<script>", "const a = 1", "", "<style>", ".a { color: red; }", "</style>", "", "<template>", "  <b>x</b>", "</template>"}
	c := colorsOf(t, "Half.vue", lines)
	wantKind(t, c, lines, 1, "const", KindKeyword)
	wantKind(t, c, lines, 4, "color", KindProperty)
	wantKind(t, c, lines, 8, "b>", KindTag)
}

// An edit in a component costs its chunk, and one that changes what
// follows is right everywhere once highlighted.
func TestNestedColorsFollowEdits(t *testing.T) {
	t.Parallel()
	lines := vueLines(4000)
	c := colorsOf(t, "Big.vue", lines)
	check := func(when string) {
		t.Helper()
		runJobs(t, c, 0, 1<<30)
		ref := colorsOf(t, "Big.vue", lines)
		for i := range lines {
			if c.snaps == 0 && !reflect.DeepEqual(c.Line(i), ref.Line(i)) {
				t.Fatalf("%s: line %d %q colors %v, want %v", when, i+1, lines[i], c.Line(i), ref.Line(i))
			}
		}
	}
	edit := func(at int, line string) {
		lines = slices.Clone(lines)
		lines[at] = line
		c.Edit(sliceLines(lines), at, at+1, at+1)
	}
	script := slices.Index(lines, `<script setup lang="ts">`)

	at := script + 1500
	edit(at, lines[at]+" ")
	if c.restated != 0 || c.lastMade > resyncChunks {
		t.Fatalf("typing in the script restated %d chunks and rebuilt %d", c.restated, c.lastMade)
	}
	if jobs := c.Want(at, 1<<30); len(jobs) > 3 {
		t.Fatalf("typing in the script wants %d chunks", len(jobs))
	} else {
		c.Apply(jobs, RunJobs("Big.vue", jobs, nil))
	}
	check("typing")

	was := lines[script]
	edit(script, `<script setup lang="js">`) // all of the script's chunks
	if c.restated == 0 {
		t.Fatal("another language restated no chunk")
	}
	if c.Line(at-3) == nil {
		t.Fatal("the lines after went blank until highlighted")
	}
	check("another language")
	edit(script, was)
	check("and back")
	end := slices.Index(lines, "</script>")
	edit(end, "")
	check("no end tag")
	edit(1, `  <div :class="{ on: open }`)
	check("an open quote")
}

// languageAt is the language at pos in lines, a file in lang.
func languageAt(lang string, lines []string, pos buffer.Pos) string {
	return NewColorsForLanguage("x", sliceLines(lines), lang).LanguageAt(pos)
}

func TestNestedLanguageNames(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ lang, tag, want string }{
		{"vue", "<script>", "javascript"}, {"vue", `<script lang="ts">`, "typescript"}, {"vue", "<script lang='tsx'>", "tsx"},
		{"vue", "<script lang=ts setup>", "typescript"}, {"vue", `<script lang="jsx">`, "javascript"},
		{"html", `<script type="module">`, "javascript"}, {"html", `<script type="application/json">`, "json"},
		{"html", `<script type="text/typescript">`, "typescript"}, {"html", `<SCRIPT>`, "javascript"},
		{"html", `<script type="text/x-template">`, "html"}, {"html", `<script type="text/nope">`, PlainText},
		{"astro", "<script>", "typescript"}, {"svelte", `<script context="module" lang="ts">`, "typescript"},
		{"vue", "<style>", "css"}, {"vue", `<style scoped lang="scss">`, "scss"}, {"vue", `<style lang="less">`, "less"},
		{"vue", `<style lang="postcss">`, "css"}, {"vue", `<style lang="sass">`, PlainText}, {"vue", `<style lang="stylus">`, PlainText},
		{"vue", `<template lang="pug">`, "pug"}, {"vue", "<template>", "vue"}, {"vue", `<i18n lang="json">`, "json"}, {"vue", "<docs>", "vue"},
		{"vue", `<script src="./a.js" />`, "vue"}, {"html", `<html lang="en">`, "html"}, {"vue", "<script\n  setup\n  lang=\"ts\"\n>", "typescript"},
	} {
		lines := append(strings.Split(tt.tag, "\n"), "x", "")
		if got := languageAt(tt.lang, lines, buffer.Pos{Line: len(lines) - 2, Col: 1}); got != tt.want {
			t.Errorf("%s after %s: %q, want %q", tt.lang, tt.tag, got, tt.want)
		}
	}
	line := `<p :a="b + 1" c="d">{{ e }} f</p>`
	for col, want := range map[int]string{1: "vue", 8: "typescript", 18: "vue", 24: "typescript", 28: "vue"} {
		if got := languageAt("vue", []string{line}, buffer.Pos{Col: col}); got != want {
			t.Errorf("column %d of %s: %q, want %q", col, line, got, want)
		}
	}
	lines := vueLines(4000)
	c := NewColors("Big.vue", sliceLines(lines))
	for _, i := range []int{1, 300, 2500, 3990} {
		if got, want := c.LanguageAt(buffer.Pos{Line: i}), map[int]string{1: "vue", 300: "vue", 2500: "typescript", 3990: "scss"}[i]; got != want {
			t.Errorf("line %d: %q, want %q", i+1, got, want)
		}
	}
}

func TestNestedWithCRLF(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"kinds.vue", "kinds.astro", "kinds.svelte", "kinds-nested.html"} {
		lines := fixture(t, path)
		crlf := make([]string, len(lines))
		for i, l := range lines {
			crlf[i] = l + "\r"
		}
		lang, _ := Language(path)
		want, got := NestedIn(lang, lines), NestedIn(lang, crlf)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
		plain, _ := Highlight(path, lines)
		r, _ := Highlight(path, crlf)
		for i := range lines {
			if a, b := kindsOf(lines[i], plain.Lines[i]), kindsOf(lines[i], r.Lines[i]); a != b {
				t.Errorf("%s:%d with CRLF: %s\nwant %s", path, i+1, b, a)
			}
		}
	}
}

// kindsOf is each character's kind, blanks left out.
func kindsOf(line string, spans []Span) string {
	var b strings.Builder
	for i := range line {
		if line[i] == ' ' {
			continue
		}
		k := KindNone
		for _, s := range spans {
			if s.Start <= i && i < s.End {
				k = s.Kind
			}
		}
		fmt.Fprintf(&b, "%c%d ", line[i], k)
	}
	return b.String()
}

func TestElements(t *testing.T) {
	t.Parallel()
	lines := strings.Split(`<!-- a
 b -->
<div
  id="x">
  <br>
  <img
    src="a">
  <p>one
  <ul>
    <li>x</li>
  </ul>
  <Own
    a="b" />
</div>
{#if a}
  {b}
{/if}
<script>
  if (a < b) {}
</script>`, "\n")
	got := NestedIn("svelte", lines).Elements
	want := []Element{{0, 1}, {8, 10}, {11, 12}, {2, 13}, {14, 16}, {17, 19}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("elements %v, want %v", got, want)
	}
}

func FuzzHostScan(f *testing.F) {
	for _, s := range []string{"<a b='{c}'>{{ d }}</a>", "---\nx\n---\n<A {...b}/>", "<script lang=ts>\n</script", "{#if a}{:else if b}{/if}", "<!--", "<a\n<b\n\"", "<style>\n<script>"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		lines := strings.Split(s, "\n")
		for lang, h := range hosts {
			st := NestedIn(lang, lines)
			last := buffer.Pos{}
			for _, n := range st.Nested {
				if n.Start.Less(last) || !n.Start.Less(n.End) || n.End.Line >= len(lines) || n.End.Col > len(lines[n.End.Line]) || n.Start.Col > len(lines[n.Start.Line]) {
					t.Fatalf("%s: range %v after %v in %q", lang, n, last, s)
				}
				last = n.End
			}
			// Cut anywhere, the state carries what follows.
			whole := h.scan(h.start(), sliceLines(lines), 0, len(lines), nil)
			mid := len(lines) / 2
			if cut := h.scan(h.scan(h.start(), sliceLines(lines), 0, mid, nil), sliceLines(lines), mid, len(lines), nil); cut != whole {
				t.Fatalf("%s: cut at %d %+v, whole %+v", lang, mid, cut, whole)
			}
		}
	})
}

// A 5,000-line component highlighted whole, as its chunks are.
func BenchmarkVue5000(b *testing.B) {
	lines := vueLines(5000)
	for b.Loop() {
		c := NewColors("Big.vue", sliceLines(lines))
		for {
			jobs := c.Want(0, 1<<30)
			if len(jobs) == 0 {
				break
			}
			c.Apply(jobs, RunJobs("Big.vue", jobs, nil))
		}
	}
}

// What an edit that turns the rest of the file into something else costs
// the loop.
func BenchmarkVueRestate(b *testing.B) {
	lines := vueLines(5000)
	c := NewColors("Big.vue", sliceLines(lines))
	other := slices.Clone(lines)
	other[0] = "<!--"
	for b.Loop() {
		c.Edit(sliceLines(other), 0, 1, 1)
		c.Edit(sliceLines(lines), 0, 1, 1)
	}
}

// vuePage is a component whose template has n expressions, each its own.
func vuePage(n int) []string {
	lines := []string{"<template>", "  <div>"}
	for i := range n {
		lines = append(lines, fmt.Sprintf("    <p :id=\"memoId%d\">text</p>", i))
	}
	return append(lines, "  </div>", "</template>")
}

// A key typed in one of a template's expressions has that one read again,
// not the hundred beside it, and asks where the nested ranges are without
// another reading of the chunk.
func TestTypingReadsOnlyTheExpressionTyped(t *testing.T) {
	lines := vuePage(100)
	c := NewColorsForLanguage("a.vue", lineSlice(lines), "vue")
	color := func() int {
		was := readParts.parsed
		jobs := c.Want(0, 600)
		c.Apply(jobs, RunJobsForLanguage("a.vue", "vue", jobs, nil))
		return readParts.parsed - was
	}
	if n := color(); n < 100 {
		t.Fatalf("%d expressions read at first", n)
	}
	for k := range 3 {
		lines = slices.Clone(lines)
		lines[50] = strings.Replace(lines[50], "memoId", "memoIdx", 1)
		c.Edit(lineSlice(lines), 50, 51, 51)
		at := buffer.Pos{Line: 50, Col: 12}
		for range 5 {
			if got := c.LanguageAt(at); got != "typescript" {
				t.Fatalf("key %d: %s at the expression", k, got)
			}
		}
		if n := color(); n != 1 {
			t.Errorf("key %d: %d expressions read", k, n)
		}
	}
	if c.asked != 0 {
		t.Errorf("the chunk was read %d times more", c.asked)
	}
	fresh := NewColorsForLanguage("a.vue", lineSlice(lines), "vue")
	jobs := fresh.Want(0, 600)
	fresh.Apply(jobs, RunJobsForLanguage("a.vue", "vue", jobs, nil))
	for i := range lines {
		if !slices.Equal(c.Line(i), fresh.Line(i)) {
			t.Fatalf("line %d: %v, afresh %v", i, c.Line(i), fresh.Line(i))
		}
		for col := range len(lines[i]) + 1 {
			at := buffer.Pos{Line: i, Col: col}
			a, aok := c.NestedAt(at)
			b, bok := fresh.NestedAt(at)
			if a != b || aok != bok {
				t.Fatalf("%v: %+v, afresh %+v", at, a, b)
			}
		}
	}
}
