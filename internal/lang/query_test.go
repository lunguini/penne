package lang

import (
	"testing"
	"testing/fstest"
)

func TestComposeQuery(t *testing.T) {
	t.Parallel()
	query := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	folders, err := builtinFolders(fstest.MapFS{
		"_default/language.json": query("{}"),
		"own/highlights.scm":     query("(own) @own\n"),
		"plus/highlights.scm":    query("; extends\n(plus) @plus\n"),
		"_base/highlights.scm":   query("(base) @base\n"),
		"mid/highlights.scm":     query("; extends _base\n(mid) @mid\n"),
		"leaf/highlights.scm":    query("; extends mid\n(leaf) @leaf\n"),
		"loop/highlights.scm":    query("; extends loop2\n"),
		"loop2/highlights.scm":   query("; extends loop\n"),
		"orphan/highlights.scm":  query("; extends nowhere\n(x) @x\n"),
		"orphan/folds.scm":       query("(x) @fold\n"),
		"stranger/folds.scm":     query("; extends own\n(x) @fold\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := assemble(folders, map[string]folder{
		"own":  {queries: map[string]string{"highlights": "; extends\n(mine) @mine\n"}},
		"plus": {queries: map[string]string{"highlights": "(mine) @mine\n"}},
		"leaf": {queries: map[string]string{"highlights": "; extends\r\n(mine) @mine\n"}},
		"new":  {queries: map[string]string{"highlights": "; extends mid\n(mine) @mine\n"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	penne, err := assemble(folders, nil)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		s          *Set
		name, want string
		err        bool
	}{
		{s: penne, name: "absent", want: "BUNDLED"},
		{s: penne, name: "own", want: "(own) @own\n"},
		{s: penne, name: "plus", want: "BUNDLED\n(plus) @plus\n"},
		// A base adds its own lines only: never its grammar's bundled query.
		{s: penne, name: "mid", want: "BUNDLED\n(base) @base\n(mid) @mid\n"},
		{s: penne, name: "leaf", want: "BUNDLED\n(base) @base\n(mid) @mid\n(leaf) @leaf\n"},
		{s: penne, name: "loop", err: true},
		{s: penne, name: "orphan", err: true},
		// The user's goes over Penne's: in its place, or after it.
		{s: s, name: "own", want: "(own) @own\n(mine) @mine\n"},
		{s: s, name: "plus", want: "(mine) @mine\n"},
		{s: s, name: "leaf", want: "BUNDLED\n(base) @base\n(mid) @mid\n(leaf) @leaf\n(mine) @mine\n"},
		{s: s, name: "new", want: "BUNDLED\n(base) @base\n(mid) @mid\n(mine) @mine\n"},
	}
	for _, tt := range tests {
		got, err := tt.s.Query(tt.name, "highlights", "BUNDLED")
		if tt.err {
			if err == nil {
				t.Errorf("%s: no error, query %q", tt.name, got)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("%s: %q, %v; want %q", tt.name, got, err, tt.want)
		}
	}
	if q, err := penne.Query("orphan", "folds", ""); err != nil || q != "(x) @fold\n" {
		t.Errorf("folds: %q, %v", q, err)
	}
	if _, err := penne.Query("stranger", "folds", ""); err == nil {
		t.Error("a base without that query is not said")
	}
}

func BenchmarkBuiltin(b *testing.B) {
	for b.Loop() {
		folders, err := builtinFolders(shipped())
		if err != nil {
			b.Fatal(err)
		}
		if _, err := assemble(folders, nil); err != nil {
			b.Fatal(err)
		}
	}
}
