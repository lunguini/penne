package agent

import (
	"path/filepath"
	"strings"
	"testing"
)

// A shell that outlives its Penne is of the window its hook file names now.
func TestWindowOf(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "hook")
	if err := WriteHookFile(file, "http://new", 3, "key"); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		env  map[string]string
		want string
	}{
		"no terminal of Penne's": {nil, ""},
		"a plain shell":          {map[string]string{EnvHookURL: "http://old"}, WindowID("http://old")},
		"one kept by zmx":        {map[string]string{EnvHookURL: "http://old", EnvHookFile: file}, WindowID("http://new")},
		"its file gone":          {map[string]string{EnvHookURL: "http://old", EnvHookFile: file + "x"}, WindowID("http://old")},
	} {
		if got := WindowOf(func(k string) string { return c.env[k] }); got != c.want || strings.Contains(got, "http") {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
