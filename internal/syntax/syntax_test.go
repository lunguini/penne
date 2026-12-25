package syntax

import (
	"strings"
	"sync"
	"testing"
)

// kinds returns the text of each span in line i keyed by kind.
func kinds(r Result, lines []string, i int) map[Kind][]string {
	out := map[Kind][]string{}
	for _, s := range r.Lines[i] {
		out[s.Kind] = append(out[s.Kind], lines[i][s.Start:s.End])
	}
	return out
}

func has(m map[Kind][]string, k Kind, text string) bool {
	for _, t := range m[k] {
		if t == text {
			return true
		}
	}
	return false
}

func TestHighlightGo(t *testing.T) {
	lines := []string{
		"package main",
		"",
		"// Hello says hi.",
		"func Hello(n int) string {",
		"\treturn \"hi\\n\" + strconv.Itoa(42)",
		"}",
		"/* block",
		"   comment */",
	}
	r, ok := Highlight("x.go", lines)
	if !ok || r.Lang != "go" || len(r.Lines) != len(lines) {
		t.Fatalf("ok=%v lang=%q lines=%d", ok, r.Lang, len(r.Lines))
	}
	if k := kinds(r, lines, 0); !has(k, KindKeyword, "package") {
		t.Errorf("line 0: %v", k)
	}
	if k := kinds(r, lines, 2); !has(k, KindDocComment, "// Hello says hi.") {
		t.Errorf("line 2: %v", k)
	}
	if k := kinds(r, lines, 3); !has(k, KindKeyword, "func") || !has(k, KindBuiltin, "int") || !has(k, KindBuiltin, "string") {
		t.Errorf("line 3: %v", k)
	}
	k := kinds(r, lines, 4)
	if !has(k, KindControl, "return") || !has(k, KindNumber, "42") || !has(k, KindEscape, `\n`) {
		t.Errorf("line 4: %v", k)
	}
	// The escape keeps its own kind inside the string: the string's other
	// bytes are still string-colored.
	if len(k[KindString]) == 0 {
		t.Errorf("line 4 lost the string around the escape: %v", k)
	}
	// A block comment spanning lines yields a span on each line.
	if k := kinds(r, lines, 6); !has(k, KindComment, "/* block") {
		t.Errorf("line 6: %v", k)
	}
	if k := kinds(r, lines, 7); !has(k, KindComment, "   comment */") {
		t.Errorf("line 7: %v", k)
	}
}

func TestSpansAreSortedNonOverlappingAndInBounds(t *testing.T) {
	lines := strings.Split(goSample, "\n")
	r, ok := Highlight("sample.go", lines)
	if !ok {
		t.Fatal("not highlighted")
	}
	for i, spans := range r.Lines {
		prev := 0
		for _, s := range spans {
			if s.Start < prev || s.Start >= s.End || s.End > len(lines[i]) || s.Kind == KindNone {
				t.Fatalf("line %d: bad span %+v (prev end %d, len %d)", i, s, prev, len(lines[i]))
			}
			prev = s.End
		}
	}
}

func TestHighlightUnknownAndOversize(t *testing.T) {
	if _, ok := Highlight("notes.unknown-ext-xyz", []string{"hello"}); ok {
		t.Error("unknown extension highlighted")
	}
	big := []string{strings.Repeat("x", MaxBytes+1)}
	if _, ok := Highlight("big.go", big); ok {
		t.Error("oversize file highlighted")
	}
}

// TestFileLanguages pins Penne's own file naming over the grammars' detection.
func TestFileLanguages(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{
		".env": "properties", ".env.local": "properties", ".ENV": "properties", "app.env": "properties",
		".envrc": "bash", ".environment": "",
		".npmrc": "ini", "x.conf": "ini", "x.CONF": "ini", "php.ini": "ini", "x.cfg": "ini", "nginx.conf": "nginx", "hyprland.conf": "ini",
		"dockerfile": "dockerfile", "Dockerfile": "dockerfile", "Dockerfile.dev": "dockerfile", "Containerfile.build": "dockerfile", "web.Dockerfile": "dockerfile",
		".gitignore": "gitignore", ".dockerignore": "gitignore", ".gitattributes": "gitattributes", ".gitmodules": "git_config", ".gitconfig": "git_config",
		".babelrc": "json", ".prettierrc": "json", ".eslintrc.json": "json", "x.jsonc": "json", "x.ndjson": "json", "x.json5": "json5", "tsconfig.json": "json",
		"x.plist": "xml", "Info.plist": "xml", "x.svg": "xml", "x.xsl": "xml", "x.xsd": "xml", "x.xml": "xml",
		"x.tf": "terraform", "x.tfvars": "terraform_vars", "x.hcl": "hcl", "x.nomad": "hcl",
		"Makefile": "make", "x.mk": "make", "go.mod": "gomod", "go.work": "gomod", "go.sum": "", "go.work.sum": "",
		".editorconfig": "editorconfig", "x.properties": "properties", ".flake8": "ini", "x.desktop": "desktop",
		"x.jsx": "javascript", "x.mjs": "javascript", "x.cjs": "javascript", "x.vue": "vue", "x.svelte": "svelte",
		"notes.txt": "", "x.log": "", "x.unknown": "", "a.go": "go",
	} {
		if got, ok := Language(path); got != want || ok != (want != "") {
			t.Errorf("Language(%q) = %q, %v; want %q", path, got, ok, want)
		}
	}
}

// TestHighlightLastLine pins the line break after the last line: a grammar
// that ends a node at the break (INI's setting, nginx's block) reads the
// last line only with it.
func TestHighlightLastLine(t *testing.T) {
	t.Parallel()
	r, ok := Highlight("x.ini", []string{"[a]", "key=value"})
	if !ok || kindAt(r, 1, 0, 3) != KindProperty || kindAt(r, 1, 4, 9) != KindString {
		t.Errorf("ini last line: ok=%v spans %v", ok, r.Lines[1])
	}
	if r, ok := Highlight("nginx.conf", []string{"server {", "    listen 80;", "}"}); !ok || kindAt(r, 0, 0, 6) != KindKeyword {
		t.Errorf("nginx first line: ok=%v spans %v", ok, r.Lines[0])
	}
}

func TestHighlightEmptyAndConcurrent(t *testing.T) {
	if r, ok := Highlight("e.go", []string{""}); !ok || len(r.Lines) != 1 || len(r.Lines[0]) != 0 {
		t.Fatalf("empty: ok=%v %+v", ok, r)
	}
	if r, ok := HighlightLanguage("e.md", "markdown", []string{""}); !ok || len(r.Lines) != 1 || len(r.Lines[0]) != 0 {
		t.Fatalf("empty markdown: ok=%v %+v", ok, r)
	}
	if r, ok := HighlightLanguage("e.md", "markdown", []string{"plain text"}); !ok || len(r.Lines) != 1 {
		t.Fatalf("plain markdown: ok=%v %+v", ok, r)
	}
	lines := strings.Split(goSample, "\n")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok := Highlight("c.go", lines); !ok {
				t.Error("concurrent highlight failed")
			}
		}()
	}
	wg.Wait()
}

func TestKindOf(t *testing.T) {
	cases := map[string]Kind{
		"keyword": KindKeyword, "keyword.import": KindKeyword, "keyword.function": KindKeyword,
		"keyword.return": KindControl, "keyword.control": KindControl, "keyword.conditional": KindControl, "conditional": KindControl, "repeat": KindControl,
		"keyword.operator": KindOperator, "keyword.directive": KindPreprocessor, "include": KindPreprocessor,
		"keyword.control.conditional": KindControl, "keyword.control.repeat": KindControl,
		"keyword.control.exception": KindControl, "keyword.control.return": KindControl, "keyword.control.import": KindKeyword,
		"keyword.conditional.ternary": KindControl, "keyword.repeat": KindControl, "keyword.exception": KindControl,
		"string": KindString, "string.special": KindEscape, "string.special.key": KindProperty, "string.special.url": KindLink, "string.escape": KindEscape, "string.regexp": KindEscape, "regex": KindEscape, "escape": KindEscape,
		"string.special.regex": KindEscape, "string.special.uri": KindLink, "delimiter": KindPunctuation,
		"comment": KindComment, "comment.block": KindComment, "comment.documentation": KindDocComment, "comment.documentation.block": KindDocComment, "comment.doc": KindDocComment,
		"number": KindNumber, "float": KindNumber,
		"constant": KindConstant, "boolean": KindConstant, "constant.numeric": KindNumber, "constant.numeric.integer": KindNumber,
		"constant.character": KindString, "constant.character.escape": KindEscape, "constant.language": KindBuiltin,
		"constant.builtin.boolean": KindBuiltin, "constant.null": KindBuiltin,
		"type": KindType, "type.builtin": KindBuiltin, "constructor": KindType,
		"function": KindFunction, "function.definition": KindFunction, "function.method": KindFunction, "function.method.definition": KindFunction, "function.call": KindMethod, "method": KindFunction, "method.call": KindMethod, "function.builtin": KindBuiltin, "function.method.builtin": KindBuiltin,
		"variable": KindVariable, "variable.member": KindProperty, "variable.other.member": KindProperty, "variable.parameter": KindParameter, "variable.parameter.reference": KindParameter, "parameter": KindParameter,
		"variable.builtin": KindBuiltin, "constant.builtin": KindBuiltin, "module.builtin": KindBuiltin,
		"property": KindProperty, "field": KindProperty,
		"operator": KindOperator, "punctuation.bracket": KindPunctuation,
		"tag": KindTag, "attribute": KindAttribute, "decorator": KindAnnotation, "annotation": KindAnnotation, "attribute.decorator": KindAnnotation,
		"preproc": KindPreprocessor, "preprocessor": KindPreprocessor, "preproc.include": KindPreprocessor, "preprocessor.directive": KindPreprocessor,
		"text.title": KindHeading, "markup.heading.1": KindHeading, "text.uri": KindLink, "markup.link.label": KindLink, "markup.raw": KindString, "markup.raw.block": KindString,
		"function.method.call": KindMethod, "function.call.builtin": KindBuiltin,
		"module": KindNamespace, "namespace": KindNamespace, "label": KindLabel, "comment.todo": KindTodo,
		"format.verb": KindFormatVerb, "struct.tag": KindStructTag, "type.parameter": KindTypeParameter,
		"embedded": KindNone, "identifier": KindNone, "": KindNone,
	}
	for capture, want := range cases {
		if got := KindOf(capture); got != want {
			t.Errorf("KindOf(%q) = %d, want %d", capture, got, want)
		}
	}
}

const goSample = `package sample

import "fmt"

type T struct {
	Name string ` + "`json:\"name\"`" + `
}

func (t *T) Greet(times int) {
	for i := 0; i < times; i++ {
		fmt.Printf("hi %s %d\n", t.Name, i) // greet
	}
	var ok = true && nil == nil
	_ = ok
}
`
