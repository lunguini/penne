// Package treeparse runs a bounded tree-sitter parse: the one parser setup
// the symbols outline and the semantic diff share.
package treeparse

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"
)

// Limits bound a parse. A zero Timeout, Memory or Nodes leaves that bound
// to the parser; Ctx, when set, cancels the parse.
type Limits struct {
	Timeout time.Duration
	Memory  int64
	Nodes   int
	// Strict fails a parse the grammar cannot finish instead of returning
	// a tree with errors in it.
	Strict bool
	Ctx    context.Context
}

// stackDepth bounds the parse stack: deeper is a pathological file, not
// code to outline or compare.
const stackDepth = 10_000

// Parse parses source with entry's grammar (through its token source, for
// a grammar that has one) within limits. The caller releases the tree.
func Parse(entry *grammars.LangEntry, source []byte, limits Limits) (*gotreesitter.Tree, error) {
	lang := entry.Language()
	parser := gotreesitter.NewParser(lang)
	if limits.Timeout > 0 {
		parser.SetTimeoutMicros(uint64(limits.Timeout.Microseconds()))
	}
	if limits.Memory > 0 {
		parser.SetMemoryBudgetBytes(limits.Memory)
	}
	parser.SetParseWorkLimits(gotreesitter.ParseWorkLimits{StackDepthLimit: stackDepth, NodeLimit: limits.Nodes})
	if limits.Ctx != nil {
		var cancelled uint32
		parser.SetCancellationFlag(&cancelled)
		stop := context.AfterFunc(limits.Ctx, func() { atomic.StoreUint32(&cancelled, 1) })
		defer stop()
	}
	switch {
	case entry.TokenSourceFactory != nil && limits.Strict:
		return parser.ParseWithTokenSourceStrict(source, entry.TokenSourceFactory(source, lang))
	case entry.TokenSourceFactory != nil:
		return parser.ParseWithTokenSource(source, entry.TokenSourceFactory(source, lang))
	case limits.Strict:
		return parser.ParseStrict(source)
	}
	return parser.Parse(source)
}
