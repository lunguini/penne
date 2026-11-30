// Package symbols extracts navigable definitions from source files.
package symbols

import (
	"embed"
	"strings"
	"sync"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// MaxBytes bounds parsing to a source file size suitable for an interactive
// outline. Larger files are left out of the project index.
const MaxBytes = 2 << 20

// Symbol is a definition in a source file. Line and Col are zero-based;
// Col counts bytes, as editor positions do.
type Symbol struct {
	Name      string
	Kind      string
	Container string
	Line      int
	Col       int
}

//go:embed queries/*.tags.scm
var tagQueries embed.FS

type outlinerResult struct {
	outliner *gotreesitter.Outliner
	ok       bool
}

var (
	outlinersMu sync.Mutex
	outliners   = map[string]outlinerResult{}
)

var taggedLanguages = map[string]bool{
	"go": true, "javascript": true, "typescript": true, "tsx": true,
	"python": true, "rust": true, "java": true, "c": true, "cpp": true,
}

// Extract parses source according to path's registered grammar and returns
// its tagged definitions in source order. Unsupported languages and files
// larger than MaxBytes have no outline.
func Extract(path, source string) []Symbol {
	if len(source) > MaxBytes {
		return nil
	}
	entry := grammars.DetectLanguage(path)
	if entry == nil {
		return nil
	}
	outliner, ok := outlinerFor(entry)
	if !ok {
		return nil
	}
	tree, err := parse(entry, []byte(source))
	if err != nil || tree == nil {
		return nil
	}
	defer tree.Release()
	outline, _ := outliner.OutlineTree(tree)

	var result []Symbol
	flatten(&result, outline, "", "", []byte(source))
	return result
}

func parse(entry *grammars.LangEntry, source []byte) (*gotreesitter.Tree, error) {
	lang := entry.Language()
	parser := gotreesitter.NewParser(lang)
	parser.SetTimeoutMicros(500_000)
	parser.SetMemoryBudgetBytes(16 << 20)
	parser.SetParseWorkLimits(gotreesitter.ParseWorkLimits{StackDepthLimit: 10_000, NodeLimit: 1_000_000})
	if entry.TokenSourceFactory != nil {
		return parser.ParseWithTokenSourceStrict(source, entry.TokenSourceFactory(source, lang))
	}
	return parser.ParseStrict(source)
}

func outlinerFor(entry *grammars.LangEntry) (*gotreesitter.Outliner, bool) {
	outlinersMu.Lock()
	defer outlinersMu.Unlock()
	if cached, ok := outliners[entry.Name]; ok {
		return cached.outliner, cached.ok
	}
	query := grammars.ResolveTagsQuery(*entry)
	if entry.Name == "go" {
		if own, err := tagQueries.ReadFile("queries/go.tags.scm"); err == nil {
			query = string(own)
		}
	}
	outliner, err := gotreesitter.NewOutliner(entry.Language(), query,
		gotreesitter.WithOutlineOwnerRules(grammars.OutlineOwnerRules(*entry)),
		gotreesitter.WithOutlineMatchLimit(20_000),
		gotreesitter.WithOutlineMatchWorkBudget(1_000_000),
	)
	if err != nil {
		outliners[entry.Name] = outlinerResult{}
		return nil, false
	}
	outliners[entry.Name] = outlinerResult{outliner: outliner, ok: true}
	return outliner, true
}

func flatten(dst *[]Symbol, nodes []gotreesitter.OutlineSymbol, parent, parentKind string, source []byte) {
	for _, node := range nodes {
		container := parent
		if container == "" {
			container = node.Owner
		}
		kind := node.Kind
		if parentKind == "interface" && (kind == "method" || kind == "function") {
			kind = "interface method"
		} else if (parentKind == "class" || parentKind == "struct" || parentKind == "type") && kind == "function" {
			kind = "method"
		}
		at := int(node.NameRange.StartByte)
		line, col := lineCol(source, at)
		*dst = append(*dst, Symbol{Name: node.Name, Kind: kind, Container: container, Line: line, Col: col})
		flatten(dst, node.Children, node.Name, kind, source)
	}
}

func lineCol(source []byte, at int) (line, col int) {
	at = min(max(at, 0), len(source))
	last := -1
	for i, b := range source[:at] {
		if b == '\n' {
			line++
			last = i
		}
	}
	return line, at - last - 1
}

// HasTags reports whether path's language has a tags query. It does not parse
// the file and is used to keep unsupported files out of the project index.
func HasTags(path string) bool {
	entry := grammars.DetectLanguage(path)
	return entry != nil && taggedLanguages[entry.Name]
}

// SourceFiles excludes files that are conventionally generated or vendored.
// The workspace scan already removes VCS metadata and does not descend into
// ignored directories; this handles common dependency/output directories that
// are sometimes checked in or not ignored.
func SourceFiles(path string) bool {
	if !HasTags(path) {
		return false
	}
	for _, part := range strings.Split(strings.ReplaceAll(path, "\\", "/"), "/") {
		switch strings.ToLower(part) {
		case "vendor", "node_modules", "build", "dist", "target":
			return false
		}
	}
	base := strings.ToLower(path)
	return !strings.HasSuffix(base, ".generated.go") && !strings.HasSuffix(base, ".pb.go")
}
