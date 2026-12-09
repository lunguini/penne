package app

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/symbols"
)

// The launcher's '#' also asks the running language servers
// (workspace/symbol) once the query has a word: what they find, in files
// no tab has and in any language, joins the project index's symbols when
// it lands, less what the index already has. The servers answer off the
// loop; the index's ranking shows meanwhile.

// serverSymbolsTimeout bounds each server's answer: one that takes longer
// is left out.
const serverSymbolsTimeout = 2 * time.Second

// serverSymbols is what the servers answered for the launcher: asked is
// the needle last asked for, query the one sources answer.
type serverSymbols struct {
	asked, query string
	sources      []quickSymbolSource
}

// serverSymbolSources are the servers' symbols for needle when they have
// answered for it, asking them when not yet; nil meanwhile.
func (s *State) serverSymbolSources(needle string, fx flatte.Effects[State]) []quickSymbolSource {
	q := &s.quick
	if needle == "" {
		q.server = serverSymbols{}
		return nil
	}
	if q.server.query == needle {
		return q.server.sources
	}
	if q.server.asked != needle {
		s.askServerSymbols(needle, fx)
	}
	return nil
}

// askServerSymbols asks every running server for needle's symbols at
// once and folds what they found while the launcher still asks for it.
func (s *State) askServerSymbols(needle string, fx flatte.Effects[State]) {
	var services []*lsp.Service
	for _, key := range slices.SortedFunc(maps.Keys(s.servers.services), func(a, b serviceKey) int {
		return cmp.Or(cmp.Compare(a.root, b.root), cmp.Compare(a.lang, b.lang))
	}) {
		services = append(services, s.servers.services[key].service)
	}
	s.quick.server.asked = needle
	if len(services) == 0 {
		s.quick.server = serverSymbols{asked: needle, query: needle}
		return
	}
	rootAbs, sources := s.rootAbs(), s.navigationSources()
	flatte.Latest(fx, "quickopen.workspace-symbols", func(ctx context.Context) ([]quickSymbolSource, error) {
		found := make([][]lsp.WorkspaceSymbol, len(services))
		var wg sync.WaitGroup
		for i, service := range services {
			wg.Go(func() {
				ctx, cancel := context.WithTimeout(ctx, serverSymbolsTimeout)
				defer cancel()
				found[i], _ = service.WorkspaceSymbols(ctx, needle) // a server that cannot answer adds nothing
			})
		}
		wg.Wait()
		return serverSymbolFiles(ctx, rootAbs, slices.Concat(found...), sources), ctx.Err()
	}, func(s *State, found []quickSymbolSource, err error) {
		q := &s.quick
		if err != nil || !q.open || q.symbolMode() != quickProjectSymbols || q.server.asked != needle {
			return
		}
		q.server = serverSymbols{asked: needle, query: needle, sources: found}
		if _, current := parseQuickQuery(q.query.Value); current == needle {
			s.rerank(fx)
		}
	})
}

// serverSymbolFiles groups symbols by file, their positions in bytes of
// the files' lines (sources' text for open files, else the disk).
func serverSymbolFiles(ctx context.Context, rootAbs string, found []lsp.WorkspaceSymbol, sources map[string]buffer.Text) []quickSymbolSource {
	locations := make([]lsp.Location, len(found))
	for i, sym := range found {
		locations[i] = lsp.Location{URI: sym.URI, Range: sym.Range}
	}
	targets := locateTargets(ctx, rootAbs, locations, sources)
	byPath := map[string]*quickSymbolSource{}
	var order []string
	for i, sym := range found {
		t := targets[i]
		if t.path == "" {
			continue
		}
		src := byPath[t.path]
		if src == nil {
			src = &quickSymbolSource{path: t.path, openPath: t.path}
			byPath[t.path] = src
			order = append(order, t.path)
		}
		src.symbols = append(src.symbols, symbols.Symbol{Name: sym.Name, Kind: serverSymbolKind(sym.Kind), Line: t.line, Col: t.col, EndLine: int(sym.Range.End.Line)})
	}
	slices.Sort(order)
	out := make([]quickSymbolSource, 0, len(order))
	for _, path := range order {
		out = append(out, *byPath[path])
	}
	return out
}

// mergeServerSymbols adds the servers' symbols to the index's sources,
// leaving out each the index has already: the same name in the same file
// on a line the server's symbol spans.
func mergeServerSymbols(index, server []quickSymbolSource) []quickSymbolSource {
	if len(server) == 0 {
		return index
	}
	byPath := make(map[string]int, len(index))
	for i, src := range index {
		byPath[src.openPath] = i
	}
	out := slices.Clone(index)
	for _, src := range server {
		i, known := byPath[src.openPath]
		var extra []symbols.Symbol
		for _, sym := range src.symbols {
			if !known || !slices.ContainsFunc(index[i].symbols, func(have symbols.Symbol) bool {
				return sameSymbol(have, sym)
			}) {
				extra = append(extra, sym)
			}
		}
		switch {
		case len(extra) == 0:
		case known:
			out[i].symbols = slices.Concat(out[i].symbols, extra)
		default:
			src.symbols = extra
			out = append(out, src)
		}
	}
	return out
}

// sameSymbol reports the index's symbol have being the server's sym: the
// same name (a server may qualify it, "T.Method") from sym's line to its
// end.
func sameSymbol(have, sym symbols.Symbol) bool {
	name := sym.Name
	if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
		name = name[dot+1:]
	}
	return have.Name == name && have.Line >= sym.Line && have.Line <= max(sym.EndLine, sym.Line)
}

// serverSymbolKind is an LSP symbol kind as the index names kinds (its
// glyph and word in the launcher); others by their own name.
func serverSymbolKind(kind lsp.SymbolKind) string {
	switch kind {
	case protocol.SymbolKindFunction:
		return symbols.KindFunction
	case protocol.SymbolKindMethod:
		return symbols.KindMethod
	case protocol.SymbolKindConstructor:
		return symbols.KindConstructor
	case protocol.SymbolKindClass:
		return symbols.KindClass
	case protocol.SymbolKindStruct:
		return symbols.KindStruct
	case protocol.SymbolKindInterface:
		return symbols.KindInterface
	case protocol.SymbolKindEnum:
		return symbols.KindEnum
	case protocol.SymbolKindTypeParameter:
		return symbols.KindType
	case protocol.SymbolKindField, protocol.SymbolKindProperty, protocol.SymbolKindEnumMember:
		return symbols.KindField
	case protocol.SymbolKindConstant:
		return symbols.KindConstant
	case protocol.SymbolKindVariable:
		return symbols.KindVariable
	case protocol.SymbolKindModule, protocol.SymbolKindPackage:
		return "module"
	case protocol.SymbolKindNamespace:
		return "namespace"
	}
	return "symbol"
}
