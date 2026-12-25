package codestyle

import (
	"os"
	"path/filepath"
	"testing"
)

func project(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if _, ok := files[".editorconfig"]; !ok { // nothing above the test's folder counts
		files[".editorconfig"] = "root = true\n"
	}
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestEditorConfig(t *testing.T) {
	t.Parallel()
	dir := project(t, map[string]string{
		".editorconfig": "\ufeff; ours\r\nroot = true\r\n\r\n[*]\r\nindent_style = space\r\nindent_size = 4 # wide\r\ntrim_trailing_whitespace = true\r\ninsert_final_newline = true\r\n" +
			"[*.{ts,vue}]\nindent_size = 2\n[*.md]\ntrim_trailing_whitespace = false\n[Makefile]\nindent_style = tab\ntab_width = 8\n[/lib/**.js]\nindent_size = 3\n",
		"web/.editorconfig":     "[*.ts]\nINDENT_STYLE = Tab\n[*.vue]\nindent_size = tab\ntab_width = 6\ninsert_final_newline = unset\n",
		"other/.editorconfig":   "root = true\n[*]\nindent_style = tab\nindent_size = 2\n",
		"nothing/.editorconfig": "root = true\n[*]\nindent_size = 999\n",
	})
	for path, want := range map[string]Style{
		"a.go":        {Spaces, 4, 4, Yes, Yes},
		"src/a.ts":    {Spaces, 2, 2, Yes, Yes},
		"README.md":   {Spaces, 4, 4, No, Yes},
		"Makefile":    {Tabs, 4, 8, Yes, Yes},
		"lib/x/a.js":  {Spaces, 3, 3, Yes, Yes},
		"x/lib/a.js":  {Spaces, 4, 4, Yes, Yes},
		"web/a.ts":    {Tabs, 2, 2, Yes, Yes},
		"web/b/a.vue": {Spaces, 6, 6, Yes, 0},
		"other/a.ts":  {Tabs, 2, 2, 0, 0},
		"nothing/a":   {},
	} {
		if got := NewReader().For(filepath.Join(dir, filepath.FromSlash(path))); got != want {
			t.Errorf("%s: %+v, want %+v", path, got, want)
		}
	}
}

func TestEditorConfigGlobs(t *testing.T) {
	t.Parallel()
	r := NewReader()
	for _, c := range []struct {
		glob, path string
		want       bool
	}{
		{"*", "a/b.c", true}, {"*.js", "a/b.js", true}, {"*.js", "a/b.jsx", false}, {"a/*.js", "a/b.js", true}, {"a/*.js", "a/b/c.js", false},
		{"a/**.js", "a/b/c.js", true}, {"a/**/c.js", "a/c.js", true}, {"/b.js", "b.js", true}, {"/b.js", "a/b.js", false},
		{"?.js", "a.js", true}, {"[ab].js", "b.js", true}, {"[!ab].js", "b.js", false}, {"[a-c].js", "b.js", true},
		{"{a,b}.js", "b.js", true}, {"{a,b{c,d}}.js", "bd.js", true}, {"*.{js}", "a.js", false}, {"*.{js}", "a.{js}", true},
		{"f{1..3}", "f2", true}, {"f{1..3}", "f4", false}, {"{package.json,.travis.yml}", "package.json", true},
		{"{a", "{a", true}, {"[a", "[a", true}, {`\*`, "*", true}, {`\*`, "a", false}, {"a.b", "aXb", false}, {"é*", "éa", true},
		{"[]", "[]", true}, {"{", "{", true}, {"{}", "{}", true},
	} {
		if got := r.matches(c.glob, c.path); got != c.want {
			t.Errorf("%q covers %q: %v, want %v", c.glob, c.path, got, c.want)
		}
	}
}

func TestPrettier(t *testing.T) {
	t.Parallel()
	dir := project(t, map[string]string{
		"json/.prettierrc":        "// ours\n{\"tabWidth\": 3, \"overrides\": [{\"options\": {\"useTabs\": true}}]}\n",
		"comment/.prettierrc":     "{\n  // ours\n  \"tabWidth\": 3,\n}\n",
		"yaml/.prettierrc":        "semi: false\nuseTabs: true # yes\ntabWidth: 4\noverrides:\n  - options:\n      tabWidth: 8\n",
		"empty/.prettierrc.json":  "{}",
		"pkg/package.json":        `{"name": "x", "prettier": {"useTabs": true}}`,
		"shared/package.json":     `{"prettier": "@acme/prettier"}`,
		"code/prettier.config.js": "export default {tabWidth: 8}",
		"both/.editorconfig":      "root = true\n[*]\nindent_size = 4\n",
		"both/.prettierrc":        "tabWidth: 8\n",
		"said/.editorconfig":      "root = true\n[*]\nindent_style = space\nindent_size = 4\n",
		"said/.prettierrc":        "useTabs: true\n",
	})
	for path, want := range map[string]Style{
		"json/a.ts":        {Indent: Spaces, Size: 3, TabWidth: 3},
		"comment/a.ts":     {Indent: Spaces, Size: 3, TabWidth: 3},
		"yaml/src/a.vue":   {Indent: Tabs, Size: 4, TabWidth: 4},
		"yaml/a.go":        {}, // not Prettier's
		"empty/a.css":      {Indent: Spaces, Size: 2, TabWidth: 2},
		"pkg/a.ts":         {Indent: Tabs, Size: 2, TabWidth: 2},
		"shared/a.ts":      {}, // elsewhere
		"code/a.ts":        {}, // a program
		"both/a.ts":        {Indent: Spaces, Size: 4, TabWidth: 4},
		"said/a.ts":        {Indent: Spaces, Size: 4, TabWidth: 4},
		"none/of/them.tsx": {},
	} {
		if got := NewReader().For(filepath.Join(dir, filepath.FromSlash(path))); got != want {
			t.Errorf("%s: %+v, want %+v", path, got, want)
		}
	}
}
