package lsp

import (
	"errors"

	"go.lsp.dev/protocol"
)

var (
	ErrTypeDefinitionUnsupported = errors.New("language server does not offer type definition")
	ErrDeclarationUnsupported    = errors.New("language server does not offer declaration")
)

// Offers is what a server says it answers, of the requests the app makes by
// itself or shows a command for only where there is an answer: it comes with
// EventReady, so that nothing is asked to find out.
type Offers struct {
	TypeDefinition bool
	Declaration    bool // told from the definition (C, C++, Rust)
}

// Or is what one of two servers for a document offers.
func (o Offers) Or(other Offers) Offers {
	return Offers{
		TypeDefinition: o.TypeDefinition || other.TypeDefinition,
		Declaration:    o.Declaration || other.Declaration,
	}
}

// offerCapabilities tells a server Penne takes these requests' answers.
func offerCapabilities(cs *protocol.ClientCapabilities) {
	no, yes := boolPointer(false), boolPointer(true)
	cs.TextDocument.TypeDefinition = &protocol.TypeDefinitionClientCapabilities{DynamicRegistration: no, LinkSupport: yes}
	cs.TextDocument.Declaration = &protocol.DeclarationClientCapabilities{DynamicRegistration: no, LinkSupport: yes}
}

// offersOf reads them from a server's capabilities.
func offersOf(cs protocol.ServerCapabilities) Offers {
	return Offers{
		TypeDefinition: served(cs.TypeDefinitionProvider),
		Declaration:    served(cs.DeclarationProvider),
	}
}
