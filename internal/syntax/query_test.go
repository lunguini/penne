package syntax

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/odvcencio/gotreesitter/grammars"
)

func TestComposeQuery(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{
		"queries/own.scm":    {Data: []byte("(own) @own\n")},
		"queries/plus.scm":   {Data: []byte("; extends\n(plus) @plus\n")},
		"queries/_base.scm":  {Data: []byte("(base) @base\n")},
		"queries/mid.scm":    {Data: []byte("; extends _base\n(mid) @mid\n")},
		"queries/leaf.scm":   {Data: []byte("; extends mid\n(leaf) @leaf\n")},
		"queries/loop.scm":   {Data: []byte("; extends loop2\n")},
		"queries/loop2.scm":  {Data: []byte("; extends loop\n")},
		"queries/orphan.scm": {Data: []byte("; extends nowhere\n(x) @x\n")},
	}
	tests := []struct {
		name, want string
		err        bool
	}{
		{name: "absent", want: "BUNDLED"},
		{name: "own", want: "(own) @own\n"},
		{name: "plus", want: "BUNDLED\n(plus) @plus\n"},
		// A base adds its own lines only: never its grammar's bundled query.
		{name: "mid", want: "BUNDLED\n(base) @base\n(mid) @mid\n"},
		{name: "leaf", want: "BUNDLED\n(base) @base\n(mid) @mid\n(leaf) @leaf\n"},
		{name: "loop", err: true},
		{name: "orphan", err: true},
	}
	for _, tt := range tests {
		got, err := composeQuery(fsys, tt.name, "BUNDLED")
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
}

// TestShippedQueriesCompose checks every query file resolves its bases,
// and that the languages sharing one really inherit it.
func TestShippedQueriesCompose(t *testing.T) {
	t.Parallel()
	entries, err := queries.ReadDir("queries")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".scm")
		if _, err := composeQuery(queries, name, ""); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for lang, base := range map[string]string{"tsx": "typescript", "typescript": "_ecma", "javascript": "_ecma", "cpp": "c"} {
		q, err := queries.ReadFile("queries/" + lang + ".scm")
		if err != nil {
			t.Fatal(err)
		}
		if first, _, _ := strings.Cut(string(q), "\n"); first != "; extends "+base {
			t.Errorf("%s starts %q, want it to extend %s", lang, first, base)
		}
		if _, _, ok := highlighterForEntry(grammars.DetectLanguageByName(lang)); !ok {
			t.Errorf("%s's composed query does not compile", lang)
		}
	}
}
