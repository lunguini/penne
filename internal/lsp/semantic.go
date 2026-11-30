package lsp

import (
	"sort"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/syntax"
)

// Token is one decoded semantic token: a single-line range in LSP
// coordinates and the syntax kind it maps to. Tokens the server knows but
// tree-sitter already colors the same or better (keywords, strings,
// comments, numbers, operators) are not decoded at all.
type Token struct {
	Range Range
	Kind  syntax.Kind
}

// DecodeSemanticTokens expands LSP's delta-encoded five-integer records
// (deltaLine, deltaStart, length, type, modifiers) with the server's legend
// into tokens, in document order.
func DecodeSemanticTokens(data []uint32, legend protocol.SemanticTokensLegend) []Token {
	if len(data)%5 != 0 {
		return nil
	}
	modifierBits := make(map[string]uint, len(legend.TokenModifiers))
	for i, modifier := range legend.TokenModifiers {
		if i < 32 {
			modifierBits[modifier] = uint(i)
		}
	}
	var line, character uint32
	out := make([]Token, 0, len(data)/5)
	for i := 0; i < len(data); i += 5 {
		deltaLine, deltaStart, length, kindIndex, modifiers := data[i], data[i+1], data[i+2], data[i+3], data[i+4]
		if deltaLine == 0 {
			character += deltaStart
		} else {
			line += deltaLine
			character = deltaStart
		}
		if length == 0 || uint64(kindIndex) >= uint64(len(legend.TokenTypes)) {
			continue
		}
		kind := semanticKind(legend.TokenTypes[kindIndex], modifiers, modifierBits)
		if kind == syntax.KindNone {
			continue
		}
		out = append(out, Token{Range: Range{
			Start: Position{Line: line, Character: character},
			End:   Position{Line: line, Character: character + length},
		}, Kind: kind})
	}
	return out
}

// semanticKind maps a legend entry onto Penne's kinds: the token types a
// server knows better than a grammar, with the modifiers that make them
// constants or built-ins.
func semanticKind(tokenType string, modifiers uint32, legend map[string]uint) syntax.Kind {
	has := func(name string) bool {
		bit, ok := legend[name]
		return ok && modifiers&(uint32(1)<<bit) != 0
	}
	switch tokenType {
	case "parameter":
		return syntax.KindParameter
	case "typeParameter":
		return syntax.KindTypeParameter
	case "variable":
		switch {
		case has("defaultLibrary"):
			return syntax.KindBuiltin
		case has("readonly"):
			return syntax.KindConstant
		}
		return syntax.KindVariable
	case "namespace":
		return syntax.KindNamespace
	case "method", "function":
		// As in the grammars: a name where it is declared is a function,
		// every call (to a function or a method) a method.
		switch {
		case has("declaration") || has("definition"):
			return syntax.KindFunction
		case tokenType == "function" && has("defaultLibrary"):
			return syntax.KindBuiltin
		}
		return syntax.KindMethod
	case "property":
		return syntax.KindProperty
	case "enumMember":
		return syntax.KindConstant
	case "type", "class", "enum", "interface", "struct":
		return syntax.KindType
	default:
		return syntax.KindNone
	}
}

// Spans converts tokens to byte-column spans of text's lines, by line, each
// sorted. A token on a line text lacks, or one whose columns fall outside
// its line, is dropped: the text moved on since the server saw it.
func Spans(tokens []Token, text buffer.Text) map[int][]syntax.Span {
	out := map[int][]syntax.Span{}
	for _, t := range tokens {
		if t.Range.Start.Line != t.Range.End.Line || int(t.Range.Start.Line) >= text.Lines() {
			continue
		}
		line := text.Line(int(t.Range.Start.Line))
		from, to := ByteColumn(line, t.Range.Start.Character), ByteColumn(line, t.Range.End.Character)
		if from >= to {
			continue
		}
		out[int(t.Range.Start.Line)] = append(out[int(t.Range.Start.Line)], syntax.Span{Start: from, End: to, Kind: t.Kind})
	}
	for _, spans := range out {
		sort.Slice(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	}
	return out
}
