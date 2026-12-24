package syntax

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestQueryCaptureGoldens pins what every Penne query captures on its
// sample file: the raw captures the composed query yields, then the
// highlight spans after the post-passes. A query refactor (sharing a base
// with "; extends <lang>") must leave both byte-identical; an intended
// change rewrites the golden from the .actual file the failure leaves.
func TestQueryCaptureGoldens(t *testing.T) {
	samples := []struct{ name, lang, path string }{
		{"go", "go", "kinds.go"}, {"typescript", "typescript", "kinds.ts"}, {"tsx", "tsx", "kinds.tsx"},
		{"javascript", "javascript", "kinds.js"}, {"python", "python", "kinds.py"}, {"rust", "rust", "kinds.rs"},
		{"java", "java", "kinds.java"}, {"c", "c", "kinds.c"}, {"cpp", "cpp", "kinds.cpp"},
		{"ruby", "ruby", "kinds.rb"}, {"swift", "swift", "kinds.swift"}, {"kotlin", "kotlin", "kinds.kt"},
		{"bash", "bash", "kinds.sh"}, {"json", "json", "kinds.json"}, {"yaml", "yaml", "kinds.yaml"},
		{"toml", "toml", "kinds.toml"}, {"html", "html", "kinds.html"}, {"css", "css", "kinds.css"},
		{"sql", "sql", "kinds.sql"}, {"markdown", "markdown", "kinds.md"},
		// Configuration formats.
		{"json-c", "json", "kinds.jsonc"}, {"json5", "json5", "kinds.json5"},
		{"ini", "ini", "kinds.ini"}, {"properties", "properties", "kinds.properties"}, {"editorconfig", "editorconfig", "kinds.editorconfig"},
		{"git-config", "git_config", "kinds.gitconfig"}, {"desktop", "desktop", "kinds.desktop"},
		{"dockerfile", "dockerfile", "kinds.dockerfile"}, {"make", "make", "kinds.makefile"},
		{"xml", "xml", "kinds.xml"}, {"xml-plist", "xml", "kinds.plist"}, {"hcl", "hcl", "kinds.tf"}, {"gomod", "gomod", "kinds.gomod"},
		{"nginx", "nginx", "kinds.nginx"},
		// Languages that hold others, and what only they brought in.
		{"vue", "vue", "kinds.vue"}, {"svelte", "svelte", "kinds.svelte"}, {"astro", "astro", "kinds.astro"},
		{"html-nested", "html", "kinds-nested.html"}, {"scss", "scss", "kinds.scss"},
		// Wider samples for the languages that share query bases.
		{"ecma-ts", "typescript", "captures/ecma.ts"}, {"ecma-tsx", "tsx", "captures/ecma.tsx"},
		{"ecma-js", "javascript", "captures/ecma.js"},
		{"cfamily-c", "c", "captures/cfamily.c"}, {"cfamily-cpp", "cpp", "captures/cfamily.cpp"},
	}
	for _, sample := range samples {
		t.Run(sample.name, func(t *testing.T) {
			t.Parallel()
			lines := fixture(t, sample.path)
			got := captureDump(t, sample.lang, sample.path, lines)
			golden := filepath.Join("testdata", "captures", sample.name+".golden")
			want, _ := os.ReadFile(golden) // a missing golden fails and leaves its .actual
			if got != string(want) {
				actual := golden + ".actual"
				_ = os.WriteFile(actual, []byte(got), 0o644)
				t.Fatalf("%s captures changed; see %s", sample.lang, actual)
			}
		})
	}
}

// captureDump lists lang's raw captures on lines and the spans Highlight
// makes of them, one per line, with the text each covers.
func captureDump(t *testing.T, lang, path string, lines []string) string {
	t.Helper()
	hl, name, ok := highlighterForName(lang)
	if !ok {
		t.Fatalf("no highlighter for %s", lang)
	}
	src := append([]byte(strings.Join(lines, "\n")), '\n') // as HighlightLanguage parses it
	hl.mu.Lock()
	ranges := hl.h.Highlight(src)
	hl.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "# %s captures\n", name)
	for _, r := range ranges {
		fmt.Fprintf(&b, "%d-%d %s %q\n", r.StartByte, r.EndByte, r.Capture, src[r.StartByte:r.EndByte])
	}
	res, ok := HighlightLanguage(path, lang, lines)
	if !ok {
		t.Fatalf("%s did not highlight", lang)
	}
	b.WriteString("# spans\n")
	for i, spans := range res.Lines {
		for _, s := range spans {
			fmt.Fprintf(&b, "%d:%d-%d kind=%d %q\n", i+1, s.Start, s.End, s.Kind, lines[i][s.Start:s.End])
		}
	}
	return b.String()
}
