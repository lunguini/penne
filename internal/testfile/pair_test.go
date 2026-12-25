package testfile

import "testing"

func TestPair(t *testing.T) {
	t.Parallel()
	files := []string{
		"a/level.go", "a/level_test.go", "a/wheel_darwin.go", "a/wheel_test.go", "a/lone.go", "b/lone_test.go",
		"src/Button.vue", "src/Button.spec.ts", "src/button.ts", "src/cart/total.ts", "tests/unit/cart/total.test.ts",
		"src/one/index.ts", "src/two/index.ts", "tests/index.test.ts", "src/deep/far.ts", "e2e/far.spec.ts",
		"lib/util.js", "lib/__tests__/util.test.js",
	}
	for p, want := range map[string]string{
		"a/level.go": "a/level_test.go", "a/level_test.go": "a/level.go",
		"a/wheel_darwin.go": "a/wheel_test.go", "a/wheel_test.go": "a/wheel_darwin.go",
		"a/lone.go": "", "b/lone_test.go": "",
		"src/Button.vue": "src/Button.spec.ts", "src/Button.spec.ts": "src/Button.vue", "src/button.ts": "",
		"src/cart/total.ts": "tests/unit/cart/total.test.ts", "tests/unit/cart/total.test.ts": "src/cart/total.ts",
		"tests/index.test.ts": "", "src/deep/far.ts": "e2e/far.spec.ts", "e2e/far.spec.ts": "src/deep/far.ts",
		"lib/util.js": "lib/__tests__/util.test.js", "lib/__tests__/util.test.js": "lib/util.js",
	} {
		if got := Pair(p, files); got != want {
			t.Errorf("%s pairs with %q, want %q", p, got, want)
		}
	}
}

func TestNew(t *testing.T) {
	t.Parallel()
	specs := []string{"x.spec.ts", "y.spec.ts", "z.test.ts", "a_test.go"}
	for _, c := range []struct {
		p     string
		files []string
		want  string
	}{
		{"a/level.go", nil, "a/level_test.go"},
		{"src/Button.vue", specs, "src/Button.spec.ts"},
		{"src/total.tsx", nil, "src/total.test.tsx"},
		{"notes.md", nil, ""},
	} {
		if got := New(c.p, c.files); got != c.want {
			t.Errorf("a test of %s is %q, want %q", c.p, got, c.want)
		}
	}
}
