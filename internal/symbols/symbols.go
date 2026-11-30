// Package symbols extracts navigable definitions from source files.
package symbols

import (
	"embed"
	"strings"
	"sync"
	"time"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// MaxBytes bounds parsing to a source file size suitable for an interactive
// outline. Larger files are left out of the project index.
const MaxBytes = 2 << 20

// Symbol is a definition in a source file. Line and Col are its name's
// place, zero-based; Col counts bytes, as editor positions do. EndLine is
// the definition's last line.
type Symbol struct {
	Name      string
	Kind      string
	Container string
	Line      int
	Col       int
	EndLine   int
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
	return inspect(path, "", source, false).Symbols
}

// indexLimits bound a parse for the project index, which parses many files;
// openLimits one for the file open in the editor, which is parsed off the
// loop as typing pauses. A tighter memory budget makes the parser work far
// harder (a 10,000-line Go file takes about five times as long with 16 MB
// as with 96 MB, and allocates more), so the open file gets room.
var (
	indexLimits = parseLimits{timeout: 500 * time.Millisecond, memory: 16 << 20}
	openLimits  = parseLimits{timeout: 3 * time.Second, memory: 128 << 20}
)

type parseLimits struct {
	timeout time.Duration
	memory  int64
}

// inspect is Extract and Inspect: one parse, its definitions, and with
// folds, the ranges a fold can hide. lang is the grammar to parse with;
// empty detects it from path, and plain text has none.
func inspect(path, lang, source string, folds bool) Structure {
	if len(source) > MaxBytes {
		return Structure{}
	}
	entry := entryFor(path, lang)
	if entry == nil {
		return Structure{}
	}
	outliner, outlines := outlinerFor(entry)
	if !outlines && !folds {
		return Structure{}
	}
	limits := indexLimits
	if folds {
		limits = openLimits
	}
	tree, err := parse(entry, []byte(source), limits)
	if err != nil || tree == nil {
		return Structure{}
	}
	defer tree.Release()
	var st Structure
	if outlines {
		outline, _ := outliner.OutlineTree(tree)
		flatten(&st.Symbols, outline, "", "")
	}
	if folds {
		st.Folds = foldables(tree.RootNode(), entry.Language(), []byte(source))
	}
	return st
}

// entryFor is the grammar a file is parsed with: lang when it names one,
// else the one detected from path. Plain text has none.
func entryFor(path, lang string) *grammars.LangEntry {
	if lang == "" {
		return grammars.DetectLanguage(path)
	}
	return grammars.DetectLanguageByName(lang)
}

func parse(entry *grammars.LangEntry, source []byte, limits parseLimits) (*gotreesitter.Tree, error) {
	lang := entry.Language()
	parser := gotreesitter.NewParser(lang)
	parser.SetTimeoutMicros(uint64(limits.timeout.Microseconds()))
	parser.SetMemoryBudgetBytes(limits.memory)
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

func flatten(dst *[]Symbol, nodes []gotreesitter.OutlineSymbol, parent, parentKind string) {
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
		at, end := node.NameRange.StartPoint, node.Range.EndPoint
		*dst = append(*dst, Symbol{Name: node.Name, Kind: kind, Container: container, Line: int(at.Row), Col: int(at.Column), EndLine: max(int(end.Row), int(at.Row))})
		flatten(dst, node.Children, node.Name, kind)
	}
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
