// Package symbols extracts navigable definitions from source files.
package symbols

import (
	"embed"
	"strings"
	"sync"
	"time"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/treeparse"
)

// MaxBytes bounds parsing to a source file size suitable for an interactive
// outline. Larger files are left out of the project index.
const MaxBytes = 2 << 20

// Definition kinds, as Symbol.Kind names them: the outline queries'
// kinds, with a function inside a type made a method and a method inside an
// interface an interface method. Other grammars may add their own.
const (
	KindFunction        = "function"
	KindMethod          = "method"
	KindInterfaceMethod = "interface method"
	KindConstructor     = "constructor"
	KindStruct          = "struct"
	KindInterface       = "interface"
	KindType            = "type"
	KindClass           = "class"
	KindEnum            = "enum"
	KindTrait           = "trait"
	KindUnion           = "union"
	KindField           = "field"
	KindConstant        = "constant"
	KindVariable        = "variable"
)

// TypeKind reports the kinds that declare a type: a struct, interface,
// class, enum, trait, union or other named type.
func TypeKind(kind string) bool {
	switch kind {
	case KindStruct, KindInterface, KindType, KindClass, KindEnum, KindTrait, KindUnion:
		return true
	}
	return false
}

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
	// Member is one of the things the function Container is there to give
	// back (members.go).
	Member bool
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

// typeAliases are TypeScript's type X = …, which its own query leaves out.
const typeAliases = "(type_alias_declaration (type_identifier) @name) @definition.type\n(abstract_class_declaration (type_identifier) @name) @definition.class"

// scripts are the grammars whose top-level const and let are definitions
// (queries/script.tags.scm).
var scripts = map[string]bool{"javascript": true, "typescript": true, "tsx": true}

// constFunctions makes functions of the constants among found that hold
// one: const load = async () => …. A query cannot tell them apart: a name
// matched as both is dropped.
func constFunctions(found []Symbol, program *gotreesitter.Node, lang *gotreesitter.Language) {
	holds := map[buffer.Pos]bool{}
	for i := range program.NamedChildCount() {
		decl := program.NamedChild(i)
		if decl.Type(lang) == "export_statement" {
			decl = decl.ChildByFieldName("declaration", lang)
		}
		if decl == nil || decl.Type(lang) != "lexical_declaration" {
			continue
		}
		for j := range decl.NamedChildCount() {
			one := decl.NamedChild(j)
			name, value := one.ChildByFieldName("name", lang), one.ChildByFieldName("value", lang)
			if name == nil || value == nil {
				continue
			}
			switch value.Type(lang) {
			case "arrow_function", "function_expression", "generator_function":
				at := name.StartPoint()
				holds[buffer.Pos{Line: int(at.Row), Col: int(at.Column)}] = true
			}
		}
	}
	for i, s := range found {
		if s.Kind == KindConstant && holds[buffer.Pos{Line: s.Line, Col: s.Col}] {
			found[i].Kind = KindFunction
		}
	}
}

// Extract parses source as lang (a grammar's name, as the editor's
// language for the file) and returns its tagged definitions in source
// order. Unsupported languages and files larger than MaxBytes have none.
func Extract(lang, source string) []Symbol {
	return inspect(lang, source, inspectSymbols, 0).Symbols
}

// indexLimits bound a parse for the project index, which parses many files;
// openLimits one for the file open in the editor, which is parsed off the
// loop as typing pauses. A tighter memory budget makes the parser work far
// harder (a 10,000-line Go file takes about five times as long with 16 MB
// as with 96 MB, and allocates more), so the open file gets room.
var (
	indexLimits = treeparse.Limits{Timeout: 500 * time.Millisecond, Memory: 16 << 20, Nodes: 1_000_000, Strict: true}
	openLimits  = treeparse.Limits{Timeout: 3 * time.Second, Memory: 128 << 20, Nodes: 1_000_000, Strict: true}
)

// inspectMode is what inspect is asked for.
type inspectMode uint8

const (
	inspectSymbols inspectMode = iota
	inspectFolds               // with what a fold can hide
	inspectInner               // the same for an expression in a template: only what its grammar says
)

// inspect is Extract and Inspect: one parse, its definitions, and with
// folds, the ranges a fold can hide.
func inspect(lang, source string, mode inspectMode, tab int) Structure {
	st, read := inspectTree(lang, source, mode, tab)
	if !read && mode == inspectFolds {
		st.Folds = indentFolds(lang, []byte(source), tab)
	}
	return st
}

// inspectTree is inspect by lang's grammar, and whether it could read
// source: plain text has none, and a parse may be given up.
func inspectTree(lang, source string, mode inspectMode, tab int) (st Structure, read bool) {
	folds := mode != inspectSymbols
	if len(source) > MaxBytes {
		return Structure{}, false
	}
	if syntax.Holds(lang) {
		inspectNested(&st, lang, source, folds, tab)
		return st, true
	}
	entry := grammars.DetectLanguageByName(lang)
	if entry == nil {
		return Structure{}, false
	}
	outliner, outlines := outlinerFor(entry)
	if !outlines && !folds {
		return Structure{}, false
	}
	limits := indexLimits
	if folds {
		limits = openLimits
	}
	tree, err := treeparse.Parse(entry, []byte(source), limits)
	if err != nil || tree == nil {
		return Structure{}, false
	}
	defer tree.Release()
	if outlines {
		outline, _ := outliner.OutlineTree(tree)
		flatten(&st.Symbols, outline, "", "")
		if scripts[entry.Name] {
			constFunctions(st.Symbols, tree.RootNode(), entry.Language())
			at := &steps{root: tree.RootNode(), lang: entry.Language()}
			at.setLines(strings.Split(source, "\n"))
			st.Symbols = members(st.Symbols, at)
		}
	}
	if folds {
		st.Folds = foldables(tree, entry, []byte(source), tab, mode == inspectInner)
	}
	return st, true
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
	if scripts[entry.Name] {
		if own, err := tagQueries.ReadFile("queries/script.tags.scm"); err == nil {
			query += "\n" + string(own)
		}
		if entry.Name != "javascript" {
			query += "\n" + typeAliases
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
		if parentKind == KindInterface && (kind == KindMethod || kind == KindFunction) {
			kind = KindInterfaceMethod
		} else if (parentKind == KindClass || parentKind == KindStruct || parentKind == KindType) && kind == KindFunction {
			kind = KindMethod
		}
		at, end := node.NameRange.StartPoint, node.Range.EndPoint
		*dst = append(*dst, Symbol{Name: node.Name, Kind: kind, Container: container, Line: int(at.Row), Col: int(at.Column), EndLine: max(int(end.Row), int(at.Row))})
		flatten(dst, node.Children, node.Name, kind)
	}
}

// HasTags reports whether lang has a definitions query that compiles. It
// does not parse anything: it keeps files of other languages out of the
// project index. A language whose query failed to compile, once tried, has
// none.
func HasTags(lang string) bool {
	if syntax.Holds(lang) {
		return true // its scripts have
	}
	entry := grammars.DetectLanguageByName(lang)
	if entry == nil || !taggedLanguages[entry.Name] {
		return false
	}
	outlinersMu.Lock()
	defer outlinersMu.Unlock()
	cached, tried := outliners[entry.Name]
	return !tried || cached.ok
}

// Indexable reports whether the file at path, in lang, belongs in the
// project index: a language with definitions, and not a file that is
// conventionally generated or vendored. The workspace scan already removes
// VCS metadata and ignored directories; this handles dependency and output
// directories that are checked in or not ignored. Generated tells a
// generated file by its content.
func Indexable(path, lang string) bool {
	if !HasTags(lang) {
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

// Generated reports source that says it is generated, in its first 4 KB:
// "Code generated … DO NOT EDIT", "@generated" or "auto-generated file".
func Generated(source string) bool {
	if len(source) > 4096 {
		source = source[:4096]
	}
	lower := strings.ToLower(source)
	return strings.Contains(lower, "code generated") && strings.Contains(lower, "do not edit") ||
		strings.Contains(lower, "@generated") || strings.Contains(lower, "auto-generated file")
}
