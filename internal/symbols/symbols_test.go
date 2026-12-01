package symbols

import (
	"slices"
	"strings"
	"testing"
)

const goFixture = `package fixture

type Box[T any] struct {
	Value T
	Left, Right string
	Logger
	io.Closer
	*Node[T]
	*PointerNode
}

type Reader interface {
	Read([]byte) (int, error)
}

type Alias[T any] = Box[T]
type Amount int

const First, Second = 1, 2
var Global, Another int

func Identity[T any](value T) T { return value }
func (b *Box[T]) Pointer() T { return b.Value }
`

func TestExtractGoDefinitions(t *testing.T) {
	t.Parallel()

	want := map[string]Symbol{
		"Box":         {Name: "Box", Kind: "struct", Line: 2, Col: 5, EndLine: 9},
		"Value":       {Name: "Value", Kind: "field", Container: "Box", Line: 3, Col: 1, EndLine: 3},
		"Left":        {Name: "Left", Kind: "field", Container: "Box", Line: 4, Col: 1, EndLine: 4},
		"Right":       {Name: "Right", Kind: "field", Container: "Box", Line: 4, Col: 7, EndLine: 4},
		"Logger":      {Name: "Logger", Kind: "field", Container: "Box", Line: 5, Col: 1, EndLine: 5},
		"Closer":      {Name: "Closer", Kind: "field", Container: "Box", Line: 6, Col: 4, EndLine: 6},
		"Node":        {Name: "Node", Kind: "field", Container: "Box", Line: 7, Col: 2, EndLine: 7},
		"PointerNode": {Name: "PointerNode", Kind: "field", Container: "Box", Line: 8, Col: 2, EndLine: 8},
		"Reader":      {Name: "Reader", Kind: "interface", Line: 11, Col: 5, EndLine: 13},
		"Read":        {Name: "Read", Kind: "interface method", Container: "Reader", Line: 12, Col: 1, EndLine: 12},
		"Alias":       {Name: "Alias", Kind: "type", Line: 15, Col: 5, EndLine: 15},
		"Amount":      {Name: "Amount", Kind: "type", Line: 16, Col: 5, EndLine: 16},
		"First":       {Name: "First", Kind: "constant", Line: 18, Col: 6, EndLine: 18},
		"Second":      {Name: "Second", Kind: "constant", Line: 18, Col: 13, EndLine: 18},
		"Global":      {Name: "Global", Kind: "variable", Line: 19, Col: 4, EndLine: 19},
		"Another":     {Name: "Another", Kind: "variable", Line: 19, Col: 12, EndLine: 19},
		"Identity":    {Name: "Identity", Kind: "function", Line: 21, Col: 5, EndLine: 21},
		"Pointer":     {Name: "Pointer", Kind: "method", Container: "Box", Line: 22, Col: 17, EndLine: 22},
	}

	got := Extract("go", goFixture)
	if len(got) != len(want) {
		t.Fatalf("Extract returned %d symbols, want %d: %+v", len(got), len(want), got)
	}
	for _, symbol := range got {
		wantSymbol, ok := want[symbol.Name]
		if !ok {
			t.Errorf("unexpected symbol %+v", symbol)
			continue
		}
		if symbol != wantSymbol {
			t.Errorf("symbol %q = %+v, want %+v", symbol.Name, symbol, wantSymbol)
		}
		delete(want, symbol.Name)
	}
	for i := 1; i < len(got); i++ {
		before, after := got[i-1], got[i]
		if after.Line < before.Line || after.Line == before.Line && after.Col < before.Col {
			t.Fatalf("symbols are not in source order: %+v then %+v", before, after)
		}
	}
	for name := range want {
		t.Errorf("missing symbol %q", name)
	}
}

func TestExtractBundledLanguageTags(t *testing.T) {
	t.Parallel()
	tests := []struct {
		lang, source, name, kind string
	}{
		{"javascript", "function run() {} class Box { read() {} }", "run", "function"},
		{"typescript", "interface Reader { read(): string } class Box {}", "Reader", "interface"},
		{"tsx", "function view() { return <div /> }", "view", "function"},
		{"python", "def run(): pass\nclass Box:\n    def read(self): pass", "run", "function"},
		{"rust", "fn run() {} struct Box;", "run", "function"},
		{"java", "class Box { void read() {} }", "Box", "class"},
		{"c", "void run(void) {}", "run", "function"},
		{"cpp", "class Box { public: void read() {} };", "Box", "class"},
	}
	for _, tc := range tests {
		t.Run(tc.lang, func(t *testing.T) {
			got := Extract(tc.lang, tc.source)
			for _, symbol := range got {
				if symbol.Name == tc.name && symbol.Kind == tc.kind {
					return
				}
			}
			t.Fatalf("Extract(%q) = %+v, want %s %s", tc.lang, got, tc.kind, tc.name)
		})
	}
}

func TestExtractRustTraitMethodsAsChildren(t *testing.T) {
	t.Parallel()
	got := Extract("rust", "trait Reader { fn read(&self); }")
	for _, symbol := range got {
		if symbol.Name == "read" && symbol.Kind == "method" && symbol.Container == "Reader" {
			return
		}
	}
	t.Fatalf("Rust trait methods: %+v", got)
}

func TestIndexableSkipsGeneratedVendoredAndUntaggedFiles(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ path, lang string }{
		{"vendor/example.go", "go"}, {"node_modules/pkg/index.js", "javascript"}, {"build/out.go", "go"},
		{"x.generated.go", "go"}, {"x.pb.go", "go"}, {"README.md", "markdown"}, {"notes.txt", "plain"},
	} {
		if Indexable(tc.path, tc.lang) {
			t.Errorf("Indexable(%q, %q) = true, want false", tc.path, tc.lang)
		}
	}
	if !Indexable("internal/app/app.go", "go") {
		t.Fatal("Indexable skipped a regular Go file")
	}
	// The language decides, not the name: a header the user set to C++.
	if !Indexable("include/widget.h", "cpp") || Indexable("main.go", "plain") {
		t.Fatal("Indexable follows the path, not the language")
	}
}

func TestExtractFollowsTheLanguageNotThePath(t *testing.T) {
	t.Parallel()
	cpp := "namespace ui {\nclass Widget {\npublic:\n  void draw();\n};\n}\n"
	if got := Extract("cpp", cpp); !slices.ContainsFunc(got, func(s Symbol) bool { return s.Name == "Widget" && TypeKind(s.Kind) }) {
		t.Fatalf("C++ definitions: %+v", got)
	}
	if got := Extract("plain", "func main() {}\n"); len(got) != 0 {
		t.Fatalf("plain text has definitions: %+v", got)
	}
}

func TestGeneratedReadsTheHeader(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]bool{
		"// Code generated by protoc. DO NOT EDIT.\npackage p\n": true,
		"/* @generated */\n":                                true,
		"// This is an auto-generated file\n":               true,
		"package p\n// generated code is fine to mention\n": false,
		strings.Repeat("x", 5000) + "@generated":            false,
	} {
		if got := Generated(source); got != want {
			t.Errorf("Generated(%.40q) = %v, want %v", source, got, want)
		}
	}
}
