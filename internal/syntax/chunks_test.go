package syntax

import (
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func goLines(funcs int) []string {
	lines := []string{"package big", ""}
	for i := range funcs {
		s := strconv.Itoa(i)
		lines = append(lines,
			"// handler"+s+" answers.",
			"func handler"+s+"(x int) (string, error) {",
			"\tif x > "+s+" {",
			"\t\treturn \"\", fmt.Errorf(\"too big: %d\", x)",
			"\t}",
			"\treturn strconv.Itoa(x * "+s+"), nil",
			"}",
			"",
		)
	}
	return lines
}

func TestChunksCoverTheFileInOrder(t *testing.T) {
	for _, lines := range [][]string{nil, {""}, goLines(3), goLines(2000), make([]string, 9000)} {
		cs := Chunks(lines)
		if len(lines) == 0 {
			if len(cs) != 0 {
				t.Fatalf("empty file: %v", cs)
			}
			continue
		}
		at := 0
		for _, c := range cs {
			if c.Start != at || c.End <= c.Start {
				t.Fatalf("%d lines: chunk %+v after %d", len(lines), c, at)
			}
			at = c.End
		}
		if at != len(lines) {
			t.Fatalf("%d lines: chunks end at %d", len(lines), at)
		}
	}
	if n := len(Chunks(goLines(100))); n != 1 {
		t.Fatalf("a small file is %d chunks, want 1 (highlighted whole)", n)
	}
	cs := Chunks(goLines(12_500)) // 100k lines
	if len(cs) < 50 {
		t.Fatalf("100k lines in %d chunks", len(cs))
	}
	for _, c := range cs[:len(cs)-1] {
		if n := c.End - c.Start; n < chunkMinLines || n > chunkMaxLines {
			t.Fatalf("chunk of %d lines", n)
		}
	}
}

// An edit changes only the chunks near it: boundaries are chosen by
// content, so they fall back into step right after the edit.
func TestChunksResyncAfterAnEdit(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	base := goLines(12_500)
	old := hashes(Chunks(base))
	for range 50 {
		lines := slices.Clone(base)
		at := r.Intn(len(lines))
		switch r.Intn(3) {
		case 0:
			lines = slices.Insert(lines, at, "\tx := 1", "")
		case 1:
			lines = slices.Delete(lines, at, min(at+3, len(lines)))
		default:
			lines[at] += " // edited"
		}
		changed := 0
		for h := range hashes(Chunks(lines)) {
			if !old[h] {
				changed++
			}
		}
		if changed > 3 {
			t.Fatalf("an edit at line %d changed %d chunks", at, changed)
		}
	}
}

func hashes(cs []Chunk) map[uint64]bool {
	m := map[uint64]bool{}
	for _, c := range cs {
		m[c.Hash] = true
	}
	return m
}

func TestUnsupportedLanguageHasNoChunksToDo(t *testing.T) {
	lines := strings.Split("just\ntext", "\n")
	if jobs := NewColors("notes.unknownext", sliceLines(lines)).Want(0, 1<<30); len(jobs) != 0 {
		t.Fatalf("unknown language wants %d jobs", len(jobs))
	}
	if _, ok := Language("notes.unknownext"); ok {
		t.Fatal("Language reported an unknown extension")
	}
	if name, ok := Language("a/b.go"); !ok || name != "go" {
		t.Fatalf("Language(go) = %q %v", name, ok)
	}
}

func TestLanguageListAndExplicitHighlighting(t *testing.T) {
	langs := Languages()
	seen := map[string]bool{}
	for _, lang := range langs {
		seen[lang.Name] = true
	}
	if !seen["go"] || !seen["python"] {
		t.Fatalf("language list lacks Go or Python: %v", langs)
	}
	if got, ok := ResolveLanguage("Python"); !ok || got != "python" {
		t.Fatalf("ResolveLanguage(Python) = %q %v", got, ok)
	}
	if got, ok := ResolveLanguage("not-a-language"); ok || got != "" {
		t.Fatalf("unknown language resolved to %q %v", got, ok)
	}
	if got, ok := ResolveLanguage(PlainText); !ok || got != PlainText {
		t.Fatalf("Plain Text = %q %v", got, ok)
	}

	text := sliceLines([]string{"def hello():", "    return 1"})
	c := NewColorsForLanguage("sample.go", text, "python")
	jobs := c.Want(0, 100)
	c.Apply(jobs, RunJobsForLanguage("sample.go", "python", jobs, nil))
	keyword := ""
	for _, span := range c.Line(0) {
		if span.Kind == KindKeyword {
			keyword += text.Line(0)[span.Start:span.End]
		}
	}
	if keyword != "def" {
		t.Fatalf("Python override did not highlight def: %v", c.Line(0))
	}
	if got := DisplayName(PlainText); got != "Plain Text" {
		t.Fatalf("Plain Text display name = %q", got)
	}
}

func TestPlainTextAndDisplayNames(t *testing.T) {
	if _, ok := Language("notes/long.txt"); ok {
		t.Fatal(".txt highlighted as a grammar (vimdoc)")
	}
	if lang, ok := Language("main.go"); !ok || DisplayName(lang) != "Go" {
		t.Fatalf("main.go: %q %v", lang, ok)
	}
	for in, want := range map[string]string{
		"": "Plain Text", "markdown": "Markdown", "cpp": "C++", "elm": "Elm",
		"json5": "JSON5", "git_config": "Git Config", "ini": "INI", "desktop": "Desktop Entry",
	} {
		if got := DisplayName(in); got != want {
			t.Errorf("DisplayName(%q) = %q, want %q", in, got, want)
		}
	}
}
