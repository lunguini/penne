package syntax

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lunguini/penne/internal/lang"
)

// languageFiles writes files under a folder of languages, and is that.
func languageFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		at := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func said(wrong []lang.Problem) (out []string) {
	for _, p := range wrong {
		out = append(out, p.String())
	}
	return out
}

// A query or a grammar that is wrong is left out, with the file and line
// said, and the language is read as it was.
func TestReadLanguagesLeavesOutWhatIsWrong(t *testing.T) {
	t.Parallel()
	langs, wrong := ReadLanguages(languageFiles(t, map[string]string{
		"json/highlights.scm":   "; extends\n(object) @x\n\n(nope) @keyword\n",
		"yaml/highlights.scm":   "; extends\n(comment) @keyword\n",
		"_ecma/highlights.scm":  "(array) @type\n(nothing_of_it) @type\n",
		"cpp/highlights.scm":    "; extends nowhere\n",
		"brew/language.json":    "{\n\t\"grammar\": \"brewish\",\n\t\"name\": \"Brew\"}",
		"plum/language.json":    `{"grammar": "json", "extensions": [".plum"]}`,
		"plum/folds.scm":        "(object) @fold",
		"bare/highlights.scm":   "(object) @x",
		"rust/language.json":    `{"templates": {"x": "y"}}`,
		"toml/highlights.scm":   "(pair",
		"python/highlights.scm": "(comment) @comment\n(#eq? @a)\n",
	}))
	want := []string{
		"brew/language.json:2: Penne has no grammar called brewish",
		`bare/highlights.scm: a query needs a grammar: name one with "grammar" in language.json`,
		`json/highlights.scm:4: unknown node type "nope"`,
		`toml/highlights.scm:1: unexpected end of input, expected ')'`,
		"cpp/highlights.scm:1: there is no highlights.scm of nowhere to extend",
	}
	got := said(wrong)
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("not said: %s", w)
		}
	}
	shared := false
	for _, g := range got {
		shared = shared || g[:21] == "_ecma/highlights.scm:"
	}
	if !shared {
		t.Error("a shared query that breaks the languages using it is not said")
	}
	if t.Failed() {
		t.Logf("said %q", got)
	}
	for _, id := range []string{"json", "javascript", "typescript", "tsx", "cpp", "toml", "yaml", "plum", "python"} {
		e := grammarIn(langs, id)
		if e == nil {
			t.Errorf("%s lost its grammar", id)
			continue
		}
		q := highlightQuery(langs, id, e)
		if line, wrong := wrongIn(q, e.Language()); wrong != "" {
			t.Errorf("%s is left with a query that does not compile: %d %s", id, line, wrong)
		}
		if id == "json" && q != highlightQuery(lang.Builtin(), id, e) {
			t.Error("json is not highlighted as it was")
		}
	}
	if langs.Revision() == "" || lang.Builtin().Revision() != "" {
		t.Error("the queries' revision does not say they changed")
	}
	if langs.Claimed("a.plum") != "plum" || langs.For("rust").Templates["x"] != "y" || langs.For("brew").Name != "Brew" {
		t.Error("what is right was left out")
	}
}

func TestReadLanguagesWithoutAFolder(t *testing.T) {
	t.Parallel()
	langs, wrong := ReadLanguages(filepath.Join(t.TempDir(), "none"))
	if langs != lang.Builtin() || len(wrong) != 0 {
		t.Errorf("%v, %v", langs, wrong)
	}
}
