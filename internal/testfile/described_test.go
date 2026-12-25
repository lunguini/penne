package testfile

import (
	"os"
	"strings"
	"testing"
)

// TestNamesSaid holds which names of each kind of file are tests to the
// golden.
func TestNamesSaid(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	for _, ext := range strings.Fields("go py pyi js jsx mjs cjs ts tsx mts cts vue svelte rs java kt kts cs swift php rb c cc cpp cxx h hpp lua ex GO") {
		var tests []string
		for _, stem := range strings.Fields("x x_test x_spec test_x x.test x.spec xTest xTests xIT x_unittest conftest tests vitest.setup vitestSetup setupTests jest.setup") {
			if IsTestFile("src/" + stem + "." + ext) {
				tests = append(tests, stem)
			}
		}
		b.WriteString(ext + ": " + strings.Join(tests, " ") + "\n")
	}
	const file = "testdata/names.golden"
	want, err := os.ReadFile(file)
	if err != nil || b.String() != string(want) {
		t.Errorf("%s (%v) is not what is said now:\n%s", file, err, b.String())
	}
}
