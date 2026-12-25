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

// What a function is written to give back is listed under it: a store's
// state, a composable's names. Plain data is not.
func TestMembersOfAFunction(t *testing.T) {
	t.Parallel()
	const script = `export const useAuth = defineStore('auth', () => {
  const token = ref(''), local = 1
  const { loading: busy } = useLoading()
  const login = async () => {
    const inner = 1
  }
  function reset() {}
  function helper() {}
  return { token, busy, login, reset, more: computed(() => 1) }
})
export function useOne(given: string) {
  const one = 1
  // the end
  return { one } as const
}
const api = (x) => ({ get() {}, post: () => 1, x })
function plain() {
  const a = 1
  return { a, b: 2, c: 'three' }
}
function early() {
  const a = 1
  if (a) return { a }
  return a
}
export type Alias = string
`
	want := []string{"useAuth", "+token constant 1-1", "+busy constant 2-2", "+login function 3-5", "+reset function 6-6", " helper", "+more constant 8-8",
		"useOne", "+one constant 11-11", "api", "+get method 15-15", "+post function 15-15", "+x constant 15-15", "plain", "early", "Alias"}
	for lang, source := range map[string]string{"typescript": script, "vue": "<script lang=\"ts\">" + script + "</script>\n"} {
		var got []string
		for _, s := range Extract(lang, source) {
			switch {
			case s.Member:
				got = append(got, fmt.Sprintf("+%s %s %d-%d", s.Name, s.Kind, s.Line, s.EndLine))
			case s.Container != "":
				got = append(got, " "+s.Name)
			default:
				got = append(got, s.Name)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s has\n%s\nwant\n%s", lang, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}
