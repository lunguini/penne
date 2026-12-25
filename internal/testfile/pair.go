package testfile

import (
	"path"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/lang"
)

// scripts are the extensions a script's or a component's test may have, and
// the files it may test.
var scripts = []string{".vue", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".svelte", ".astro"}

// Subject is what the test file p tests, by its name without the extension:
// "level" of level_test.go. ok is false for a file that is no test.
func Subject(p string) (stem string, ok bool) {
	name := path.Base(p)
	for _, pattern := range lang.Now().Tests(path.Ext(name)) {
		before, after, any := strings.Cut(pattern, "*")
		if stem, ok = strings.CutPrefix(name, before); !any || !ok {
			continue
		}
		if stem, ok = strings.CutSuffix(stem, after); ok && stem != "" {
			return stem, true
		}
	}
	return "", false
}

// stem is p's name without its extension, or what it tests.
func stem(p string) (string, bool) {
	if s, ok := Subject(p); ok {
		return s, true
	}
	return strings.TrimSuffix(path.Base(p), path.Ext(p)), false
}

// Pair is, among files, the test of p, or the file that p tests: beside it,
// in a folder of tests that mirrors p's, or the only one of the name. "" when
// there is none. Paths are slash-separated.
func Pair(p string, files []string) string {
	name, isTest := stem(p)
	best, score, twice := "", 0, false
	for _, f := range files {
		other, test := stem(f)
		if test == isTest || !sameFamily(p, f) {
			continue
		}
		var n int
		switch same := other == name; {
		case path.Dir(f) == path.Dir(p) && same:
			n = 4
		case path.Dir(f) == path.Dir(p) && path.Ext(p) == ".go" && (goBase(other) == name || other == goBase(name)):
			n = 3 // level_darwin.go and level_test.go
		case path.Ext(p) == ".go" || !same:
			continue
		case mirrored(f) == mirrored(p):
			n = 2
		default:
			n = 1
		}
		switch {
		case n > score || n == score && n > 1 && better(f, best):
			best, score, twice = f, n, false
		case n == score && n == 1:
			twice = true
		}
	}
	if twice { // two of the name, neither near
		return ""
	}
	return best
}

// better orders two files as near: a component before a script of its name.
func better(a, b string) bool {
	if x, y := slices.Index(scripts, path.Ext(a)), slices.Index(scripts, path.Ext(b)); x != y {
		return x < y
	}
	return a < b
}

func sameFamily(a, b string) bool {
	return path.Ext(a) == path.Ext(b) || slices.Contains(scripts, path.Ext(a)) && slices.Contains(scripts, path.Ext(b))
}

// goBase is a Go file's name without what it is built for: level of
// level_darwin.
func goBase(name string) string {
	if i := strings.LastIndexByte(name, '_'); i > 0 {
		return name[:i]
	}
	return name
}

// mirrored is p's folder without those that part tests from code:
// tests/unit/cart and src/cart are one.
func mirrored(p string) string {
	kept := slices.DeleteFunc(strings.Split(path.Dir(p), "/"), func(folder string) bool {
		return slices.Contains([]string{"tests", "test", "__tests__", "spec", "specs", "unit", "src", "."}, folder)
	})
	return strings.Join(kept, "/")
}

// New is the test file to make for p, beside it, named as the tests among
// files are: a script's .spec where most are, else .test. "" where tests are
// not files of their own.
func New(p string, files []string) string {
	ext := path.Ext(p)
	base := strings.TrimSuffix(p, ext)
	if ext == ".go" {
		return base + "_test.go"
	}
	if !slices.Contains(scripts, ext) {
		return ""
	}
	if ext == ".vue" || ext == ".svelte" || ext == ".astro" {
		ext = ".ts"
	}
	specs := 0
	for _, f := range files {
		if _, ok := Subject(f); ok && slices.Contains(scripts, path.Ext(f)) {
			if strings.Contains(path.Base(f), ".spec.") {
				specs++
			} else {
				specs--
			}
		}
	}
	if specs > 0 {
		return base + ".spec" + ext
	}
	return base + ".test" + ext
}
