package symbols

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Top-level const and let are definitions of a script: functions when they
// hold one. Locals, class fields and destructured names are not.
func TestTopLevelConstAndLet(t *testing.T) {
	t.Parallel()
	const script = `export const limit = 1, twice = (n) => {
  const local = n
  return local * 2
}
let load = async function () { let inner = 1 }
const { a, b } = limit
export default () => 3
function plain() { const nested = () => 1 }
class Box { open = () => 1 }
if (limit) { const blocked = 2 }
let later
`
	want := []string{"limit constant 0-0", "twice function 0-3", "load function 4-4", "plain function 7-7", "Box class 8-8", "later constant 10-10"}
	for _, c := range []struct {
		lang, source string
		at           int
	}{
		{"javascript", script, 0}, {"typescript", script, 0}, {"tsx", script, 0},
		{"vue", "<script setup lang=\"ts\">\n" + script + "</script>\n\n<template>\n  <p />\n</template>\n", 1},
	} {
		var got []string
		for _, s := range Extract(c.lang, c.source) {
			got = append(got, fmt.Sprintf("%s %s %d-%d", s.Name, s.Kind, s.Line-c.at, s.EndLine-c.at))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s has\n%s\nwant\n%s", c.lang, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}
