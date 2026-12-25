package symbols

import (
	"reflect"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

// at is where | is in source, and source without it.
func atMark(t *testing.T, source string) (string, buffer.Pos) {
	t.Helper()
	before, after, ok := strings.Cut(source, "|")
	if !ok {
		t.Fatalf("no | in %q", source)
	}
	return before + after, buffer.Pos{Line: strings.Count(before, "\n"), Col: len(before) - strings.LastIndexByte(before, '\n') - 1}
}

func TestUseAt(t *testing.T) {
	t.Parallel()
	page := func(expr string) string {
		return "<script setup lang=\"ts\">\nconst a = 1\n</script>\n\n<template>\n  <Row " + expr + " />\n</template>\n"
	}
	for _, c := range []struct {
		source string
		want   Use
		ok     bool
	}{
		{page(`@pick="|onPick"`), Use{Name: "onPick"}, true},
		{page(`@pick="|onPick(item.id, 'a', 2, $event)"`), Use{Name: "onPick", Called: true, Args: []Param{{Name: "id"}, {"value", "string"}, {"value2", "number"}, {Name: "$event"}}}, true},
		{page(`:value="|total"`), Use{Name: "total"}, true},
		{page(`:value="{ |total }"`), Use{Name: "total"}, true},
		{page(`:value="a.|total"`), Use{}, false},
		{page(`:value="|total.sum"`), Use{Name: "total"}, true},
		{page(`:value="new |Total()"`), Use{}, false},
		{page(`:value="load(|total)"`), Use{Name: "total"}, true},
		{"<script setup>\nasync function a() {\n  await |go(...b)\n}\n</script>\n", Use{Name: "go", Called: true, Awaits: true, Args: []Param{{"...rest", "unknown[]"}}}, true},
	} {
		source, at := atMark(t, c.source)
		for _, l := range []Lines{{}, ReadLines("vue", source)} { // none: read here; else the caller's
			if got, ok := UseAt("vue", source, at, l); ok != c.ok || !reflect.DeepEqual(got, c.want) && (len(got.Args)+len(c.want.Args) > 0 || got.Name != c.want.Name) {
				t.Errorf("%s\n got %+v %v, want %+v %v", c.source, got, ok, c.want, c.ok)
			}
		}
	}
}

func TestEventsSayWhatAListenerTakes(t *testing.T) {
	t.Parallel()
	for script, want := range map[string]map[string][]Param{
		"defineEmits<{ pick: [id: number, name?: string]; pickAll: []; one: [string] }>()": {"pick": {{"id", "number"}, {"name?", "string"}}, "pick-all": {}, "one": {{"value", "string"}}},
		"defineEmits<{ (e: 'pick' | 'drop', id: number): void }>()":                        {"pick": {{"id", "number"}}, "drop": {{"id", "number"}}},
		"defineEmits<{ pick: (id: number) => void }>()":                                    {"pick": {{"id", "number"}}},
		"defineEmits({ pick: (id: number) => id > 0, drop: null })":                        {"pick": {{"id", "number"}}},
		"const emit = defineEmits(['pick', 'drop'])\nemit('pick', item.id, true)":          {"pick": {{Name: "id"}, {"value", "boolean"}}},
		"const emit = defineEmits<{ pick: [id: number] }>()\nemit('pick', 1)":              {"pick": {{"id", "number"}}},
		"const open = defineModel<boolean>('open')":                                        {"update:open": {{"value", "boolean"}}},
	} {
		if got := EventsIn("vue", "<script setup lang=\"ts\">\n"+script+"\n</script>\n", Lines{}).Takes; !reflect.DeepEqual(got, want) {
			t.Errorf("%s\n got %v\nwant %v", script, got, want)
		}
	}
}

func TestSetupIn(t *testing.T) {
	t.Parallel()
	source := "<script lang=\"ts\">\nexport const a = 1\n</script>\n<script setup lang=\"ts\">\n  import { computed } from \"vue\";\n  import Row from './Row.vue';\n\n  const n = ref(1);\n  function go() {}\n  // done\n</script>\n"
	s, ok := SetupIn("vue", source, Lines{})
	if given, _ := SetupIn("vue", source, ReadLines("vue", source)); !reflect.DeepEqual(given, s) {
		t.Errorf("with its lines given: %+v, without: %+v", given, s)
	}
	at := func(mark string) buffer.Pos {
		_, p := atMark(t, strings.Replace(source, mark, mark+"|", 1))
		return p
	}
	want := Setup{Lang: "typescript", Span: Span{From: at("<script setup lang=\"ts\">"), To: buffer.Pos{Line: 10}}, Indent: "  ", Semi: true, Quote: "'",
		Last: at("// done"), Refs: at("ref(1);"), Imports: at("Row.vue';"), Vue: at("{ computed"), Bare: true}
	if !ok || s != want {
		t.Errorf("got  %+v\nwant %+v", s, want)
	}
	for _, none := range []string{"<script>\nexport default {}\n</script>\n", "<template><p /></template>\n"} {
		if _, ok := SetupIn("vue", none, Lines{}); ok {
			t.Errorf("%q has a setup", none)
		}
	}
}
