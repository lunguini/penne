package symbols

import "testing"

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

	got := Extract("fixture.go", goFixture)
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
		path, source, name, kind string
	}{
		{"fixture.js", "function run() {} class Box { read() {} }", "run", "function"},
		{"fixture.ts", "interface Reader { read(): string } class Box {}", "Reader", "interface"},
		{"fixture.tsx", "function view() { return <div /> }", "view", "function"},
		{"fixture.py", "def run(): pass\nclass Box:\n    def read(self): pass", "run", "function"},
		{"fixture.rs", "fn run() {} struct Box;", "run", "function"},
		{"fixture.java", "class Box { void read() {} }", "Box", "class"},
		{"fixture.c", "void run(void) {}", "run", "function"},
		{"fixture.cpp", "class Box { public: void read() {} };", "Box", "class"},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			got := Extract(tc.path, tc.source)
			for _, symbol := range got {
				if symbol.Name == tc.name && symbol.Kind == tc.kind {
					return
				}
			}
			t.Fatalf("Extract(%q) = %+v, want %s %s", tc.path, got, tc.kind, tc.name)
		})
	}
}

func TestExtractRustTraitMethodsAsChildren(t *testing.T) {
	t.Parallel()
	got := Extract("fixture.rs", "trait Reader { fn read(&self); }")
	for _, symbol := range got {
		if symbol.Name == "read" && symbol.Kind == "method" && symbol.Container == "Reader" {
			return
		}
	}
	t.Fatalf("Rust trait methods: %+v", got)
}

func TestSourceFilesSkipsGeneratedAndVendoredSources(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"vendor/example.go", "node_modules/pkg/index.js", "build/out.go", "x.generated.go", "x.pb.go", "README.md"} {
		if SourceFiles(path) {
			t.Errorf("SourceFiles(%q) = true, want false", path)
		}
	}
	if !SourceFiles("internal/app/app.go") {
		t.Fatal("SourceFiles skipped a regular Go file")
	}
}
