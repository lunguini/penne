package syntax

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/grammars"
)

// Every fold query is named after a grammar, resolves its bases and has
// their lines.
func TestShippedFoldQueries(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("../lang/languages/*/folds.scm")
	if err != nil || len(files) == 0 {
		t.Fatal("no queries", err)
	}
	for _, f := range files {
		name := filepath.Base(filepath.Dir(f))
		if q, ok := FoldQuery(name); !ok || !strings.Contains(q, "@fold") {
			t.Errorf("%s has no fold query: %q", name, q)
		}
		if e := grammars.DetectLanguageByName(name); !strings.HasPrefix(name, "_") && (e == nil || e.Name != name) {
			t.Errorf("no grammar is named %s", name)
		}
	}
	for lang, part := range map[string]string{"tsx": "(jsx_element)", "typescript": "(arrow_function)", "cpp": "(preproc_ifdef)", "scss": "(keyframe_block_list)"} {
		if q, _ := FoldQuery(lang); !strings.Contains(q, part) {
			t.Errorf("%s's query is without %s", lang, part)
		}
	}
	if _, ok := FoldQuery("nim"); ok {
		t.Error("nim has a fold query")
	}
}
