package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
)

// Two servers for one document. Since version 3 the Vue language server
// knows a component's template and styles and asks a TypeScript server, one
// with @vue/typescript-plugin loaded, for everything about types; what is
// asked of the editor about a .vue file has its answer in the one, the
// other or both. A Service put Beside another hands it every document it is
// given, asks both each question (together) and joins the answers, and
// carries the Vue server's own questions over (relay). The service beside
// goes on serving the documents of its own languages alone.

// Beside makes ts, a TypeScript server with Vue's plugin (Server.WithVue), answer
// for s's documents too, and s's server ask it. Call it before Run.
func (s *Service) Beside(ts *Service) { s.beside = ts }

// each is the services that answer for s's documents.
func (s *Service) each() []*Service {
	if s.beside == nil {
		return []*Service{s}
	}
	return []*Service{s.beside, s} // types first: what is said about a name comes before its element
}

// unsupported are the errors of a request the server does not offer.
var unsupported = []error{
	ErrDefinitionUnsupported, ErrImplementationUnsupported, ErrReferencesUnsupported, ErrRenameUnsupported,
	ErrHoverUnsupported, ErrSignatureHelpUnsupported, ErrCompletionUnsupported, ErrCodeActionsUnsupported,
	ErrCallHierarchyUnsupported, ErrTypeHierarchyUnsupported, ErrInlayHintsUnsupported, ErrSemanticTokensUnsupported,
	ErrPrepareRenameUnsupported,
	ErrNotOffered,
}

// together asks every service that answers for s's documents, at once. A
// server that does not offer the request, stopped, or refuses it (Vue's has
// no word on a script's name, nor TypeScript's on an element) leaves the
// answer to the other; one that did not get to answer (a timeout) fails the
// request, as half an answer would pass for the whole. refused is what was
// left out for a refusal, for a caller whose joined answer is empty.
func together[T any](ctx context.Context, s *Service, ask func(context.Context, *Service) (T, error)) (answers []T, refused, err error) {
	if s.beside == nil {
		answer, err := ask(ctx, s)
		if err != nil {
			return nil, nil, err
		}
		return []T{answer}, nil, nil
	}
	services := s.each()
	got, errs := make([]T, len(services)), make([]error, len(services))
	var wg sync.WaitGroup
	for i, one := range services {
		wg.Go(func() { got[i], errs[i] = ask(ctx, one) })
	}
	wg.Wait()
	var none error
	for i, e := range errs {
		var said *jsonrpc2.Error
		switch {
		case e == nil:
			answers = append(answers, got[i])
		case slices.ContainsFunc(unsupported, func(u error) bool { return errors.Is(e, u) }):
			none = e
		case errors.Is(e, ErrStopped), errors.Is(e, ErrNotRenamed), errors.As(e, &said):
			refused = e
		default:
			return nil, nil, e
		}
	}
	if len(answers) == 0 {
		if refused != nil {
			return nil, nil, refused
		}
		return nil, nil, none
	}
	return answers, refused, nil
}

// errHalf fails a request that one of a document's two servers stopped for.
var errHalf = errors.New("one of this file's two language servers stopped: only half the places would be found")

// whole is ask for a request whose answer is acted on as complete (a rename,
// a name's usages): a server that stopped fails it, and does not leave the
// answer to the other.
func whole[T any](s *Service, ask func(context.Context, *Service) (T, error)) func(context.Context, *Service) (T, error) {
	if s.beside == nil {
		return ask
	}
	return func(ctx context.Context, one *Service) (T, error) {
		answer, err := ask(ctx, one)
		if errors.Is(err, ErrStopped) {
			err = errHalf
		}
		return answer, err
	}
}

// joined is together for lists: every answer's items, each once by key. An
// empty list with a refusal is the refusal.
func joined[T any, K comparable](ctx context.Context, s *Service, key func(T) K, ask func(context.Context, *Service) ([]T, error)) ([]T, error) {
	answers, refused, err := together(ctx, s, ask)
	if err != nil {
		return nil, err
	}
	if s.beside == nil {
		return answers[0], nil
	}
	var out []T
	seen := map[K]bool{}
	for _, items := range answers {
		for _, item := range items {
			if k := key(item); !seen[k] {
				seen[k] = true
				out = append(out, item)
			}
		}
	}
	if len(out) == 0 && refused != nil {
		return nil, refused
	}
	return out, nil
}

// from is the service an answer came from, which alone can say more of it
// (s when it does not say).
func (s *Service) from(origin *Service) *Service {
	if origin != nil {
		return origin
	}
	return s
}

// mergeCompletions is every answer's items, an item two servers have once
// (types' first); each keeps whose it is.
func mergeCompletions(answers []CompletionList) CompletionList {
	type name struct{ label, text string }
	var out CompletionList
	seen := map[name]bool{}
	for _, list := range answers {
		out.Incomplete = out.Incomplete || list.Incomplete
		for _, item := range list.Items {
			if k := (name{item.Label, item.Edit.NewText}); !seen[k] {
				seen[k] = true
				out.Items = append(out.Items, item)
			}
		}
	}
	return out
}

// mergeHovers is what the servers say of a position, one under another,
// each thing said once; nil when none says anything.
func mergeHovers(answers []*Hover) *Hover {
	var out *Hover
	for _, h := range answers {
		switch {
		case h == nil || strings.TrimSpace(h.Value) == "":
		case out == nil:
			first := *h
			out = &first
		case !strings.Contains(out.Value, strings.TrimSpace(h.Value)):
			out = &Hover{Kind: "markdown", Value: out.Value + "\n\n" + h.Value}
		}
	}
	return out
}

// mergeEdits is one edit of what each server would change: a document's
// edits together, one two servers make once. Where two would write
// different things in one place, the first's is it.
func mergeEdits(answers []WorkspaceEdit) WorkspaceEdit {
	var out WorkspaceEdit
	at := map[string]int{}
	for _, answer := range answers {
		for _, file := range answer.Files {
			i, ok := at[file.URI]
			if !ok {
				i, at[file.URI] = len(out.Files), len(out.Files)
				out.Files = append(out.Files, FileEdit{URI: file.URI, Version: file.Version})
			}
			before := out.Files[i].Edits[:len(out.Files[i].Edits):len(out.Files[i].Edits)] // the answers' before this one
			for _, e := range file.Edits {
				if !slices.Contains(out.Files[i].Edits, e) && !slices.ContainsFunc(before, func(b TextEdit) bool { return b.Range.overlaps(e.Range) }) {
					out.Files[i].Edits = append(out.Files[i].Edits, e)
				}
			}
			if out.Files[i].Version == nil {
				out.Files[i].Version = file.Version
			}
		}
	}
	return out
}

const (
	methodTSServerRequest  = "tsserver/request"
	methodTSServerResponse = "tsserver/response"
	commandTSServerRequest = "typescript.tsserverRequest"
)

// relayStream takes the Vue server's questions for TypeScript out of a
// connection: they are notifications of its own, which the protocol's
// handler does not know.
type relayStream struct {
	jsonrpc2.Stream
	ask func(params []byte) // its own copy
}

func (r relayStream) Read(ctx context.Context) (jsonrpc2.Message, int64, error) {
	for {
		m, n, err := r.Stream.Read(ctx)
		if note, ok := m.(*jsonrpc2.Notification); ok && err == nil && note.Method() == methodTSServerRequest {
			r.ask(slices.Clone([]byte(note.Params())))
			continue
		}
		return m, n, err
	}
}

// relay asks the service beside s what s's server (c) asked, [id, command,
// arguments], and sends the answer back, [id, answer]; null when there is
// none, as the server waits for one however long it takes.
func (s *Service) relay(ctx context.Context, c *client, params []byte) {
	var asked []json.RawMessage
	if json.Unmarshal(params, &asked) == nil && len(asked) == 1 {
		_ = json.Unmarshal(asked[0], &asked) // positional parameters: the one of them is the question
	}
	if len(asked) < 2 {
		return
	}
	answer := json.RawMessage("null")
	if s.beside != nil {
		if body, err := s.beside.tsserver(ctx, asked[1:]); err == nil && len(body) > 0 {
			answer = body
		}
	}
	reply, err := json.Marshal([][]json.RawMessage{{asked[0], answer}})
	if err != nil {
		return
	}
	_ = c.conn.Notify(ctx, methodTSServerResponse, jsonrpc2.RawMessage(reply))
}

// tsserver puts a request (its command and arguments) to the TypeScript
// server behind s, once it has every document as s was last given it: the
// Vue server asks about the text it has just been told of.
func (s *Service) tsserver(ctx context.Context, request []json.RawMessage) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	c, err := s.whenCurrent(ctx)
	if err != nil {
		return nil, err
	}
	return c.tsserver(ctx, request)
}

// tsserver puts a request to the tsserver behind c.
func (c *client) tsserver(ctx context.Context, request []json.RawMessage) (json.RawMessage, error) {
	arguments := make([]protocol.LSPAny, len(request))
	for i, r := range request { // copied: before Go 1.27 the two are types of their own
		arguments[i] = append(arguments[i], r...)
	}
	answer, err := callCopied[struct {
		Body json.RawMessage `json:"body"`
	}](ctx, c, protocol.MethodWorkspaceExecuteCommand, &protocol.ExecuteCommandParams{Command: commandTSServerRequest, Arguments: arguments})
	return answer.Body, err
}

// whenCurrent is the running server's client once it has the latest text of
// every document s was given.
func (s *Service) whenCurrent(ctx context.Context) (*client, error) {
	s.mu.Lock()
	want := make(map[string]int32, len(s.docs))
	for uri, d := range s.docs {
		want[uri] = d.version
	}
	s.mu.Unlock()
	c, err := s.whenRunning(ctx)
	for uri, version := range want {
		if err != nil {
			break
		}
		c, err = s.whenSynced(ctx, uri, version)
	}
	return c, err
}

// section is settings' value at a dotted section ("vue.server.x"), or null:
// what a server that names its sections (Server.Sections) is answered.
func section(settings []byte, name string) protocol.LSPAny {
	at := json.RawMessage(settings)
	for _, key := range strings.Split(name, ".") {
		var table map[string]json.RawMessage
		if json.Unmarshal(at, &table) != nil || table[key] == nil {
			return protocol.LSPAny("null")
		}
		at = table[key]
	}
	return append(protocol.LSPAny(nil), at...)
}
