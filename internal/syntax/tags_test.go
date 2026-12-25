package syntax

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

func TestTagsIn(t *testing.T) {
	t.Parallel()
	lines := strings.Split(`<script setup lang="ts">
const a = b < c
</script>
<template>
  <my-card
    :item="it"
    @pick.once="chosen" plain
    ref='card'>
    <Row @update:open = "x"/></my-card>
</template>`, "\n")
	var got []string
	for _, tag := range TagsIn("vue", lines) {
		got = append(got, fmt.Sprintf("%s %d:%d", tag.Name, tag.At.Line, tag.At.Col))
		for _, a := range tag.Attributes {
			if !strings.HasPrefix(lines[a.At.Line][a.At.Col:], a.Name) || a.ValueAt != (buffer.Pos{}) && !strings.HasPrefix(lines[a.ValueAt.Line][a.ValueAt.Col:], a.Value) {
				t.Errorf("%+v is not where it says", a)
			}
			got = append(got, " "+a.Name+"="+a.Value)
		}
	}
	want := []string{"script 0:1", " setup=", " lang=ts", "template 3:1", "my-card 4:3", " :item=it", " @pick.once=chosen", " plain=", " ref=card", "Row 8:5", " @update:open=x"}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
