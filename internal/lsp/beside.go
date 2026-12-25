package lsp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/lang"
)

// Several servers for one document. A Service hands every document it is
// given to the services beside it, asks them each question together with its
// own server and joins the answers. There are two kinds of them:
//
//   - one it needs (Beside). Since version 3 the Vue language server knows a
//     component's template and styles and asks a TypeScript server, one with
//     @vue/typescript-plugin loaded, for everything about types: what is asked
//     of the editor about a .vue file has its answer in the one, the other or
//     both, so half of it is none. The Vue server's own questions are carried
//     over too (relay).
//   - those that add to it (Also): ESLint, Tailwind. What they say is more, and
//     one that is slow, stopped or refuses leaves the answer as it was.
//
// A service beside goes on serving the documents of its own languages, and
// may be beside several. What a server is asked for at all is its own to say
// (Server.For).

// NewAbsent returns a service without a server of its own, for documents whose
// language has none to run while there are others that add to what it would
// say (Also).
func NewAbsent() *Service {
	s := NewService(Server{}, "", nil)
	s.absent, s.stopped = true, true
	return s
}

// companion is a service beside another.
type companion struct {
	*Service
	needed bool
}

// Beside makes ts, a TypeScript server with Vue's plugin (Server.WithVue), answer
// for s's documents too, and s's server ask it. Call it before Run.
func (s *Service) Beside(ts *Service) { s.join(companion{ts, true}) }

// Also makes other add to what s says of its documents, those it has
// included, from now on. Doing it twice is doing it once.
func (s *Service) Also(other *Service) { s.join(companion{other, false}) }

func (s *Service) join(c companion) {
	s.mu.Lock()
	if slices.ContainsFunc(s.beside, func(b companion) bool { return b.Service == c.Service }) {
		s.mu.Unlock()
		return
	}
	s.beside = append(slices.Clip(s.beside), c)
	var docs []document
	for _, d := range s.docs {
		if !d.guest {
			docs = append(docs, d)
		}
	}
	s.mu.Unlock()
	for _, d := range docs {
		c.sync(d.uri, d.language, d.text, d.version, true)
	}
}

// Without takes other away from beside s, with s's documents.
func (s *Service) Without(other *Service) {
	s.mu.Lock()
	s.beside = slices.DeleteFunc(slices.Clone(s.beside), func(c companion) bool { return c.Service == other })
	if s.formatter == other {
		s.formatter = nil
	}
	var uris []string
	for uri, d := range s.docs {
		if !d.guest {
			uris = append(uris, uri)
		}
	}
	s.mu.Unlock()
	for _, uri := range uris {
		other.close(uri)
	}
}

// FormatWith makes other, a service beside s, the one that formats s's
// documents (nil: s's own server, as at first).
func (s *Service) FormatWith(other *Service) {
	s.mu.Lock()
	s.formatter = other
	s.mu.Unlock()
}

// formats is the service that formats s's documents.
func (s *Service) formats() *Service {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.formatter != nil {
		return s.formatter
	}
	return s
}

// companions are the services beside s, as they are now.
func (s *Service) companions() []companion {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.beside
}

// partner is the one s needs beside it (nil: none).
func (s *Service) partner() *Service {
	for _, c := range s.companions() {
		if c.needed {
			return c.Service
		}
	}
	return nil
}

// each is the services that answer for s's documents when f is asked, in the
// order their answers are joined. One that adds to the others and is not
// asked for f is not waited for either.
func (s *Service) each(f lang.Feature) []companion {
	beside := s.companions()
	out := make([]companion, 0, len(beside)+1)
	for _, c := range beside { // types first: what is said about a name comes before its element
		if c.needed {
			out = append(out, c)
		}
	}
	if !s.absent {
		out = append(out, companion{s, true})
	}
	for _, c := range beside {
		if !c.needed && (len(c.only) == 0 || slices.Contains(c.only, f)) {
			out = append(out, c)
		}
	}
	return out
}

// unsupported are the errors of a request the server does not offer.
var unsupported = []error{
	ErrDefinitionUnsupported, ErrImplementationUnsupported, ErrReferencesUnsupported, ErrRenameUnsupported,
	ErrHoverUnsupported, ErrSignatureHelpUnsupported, ErrCompletionUnsupported, ErrCodeActionsUnsupported,
	ErrCallHierarchyUnsupported, ErrTypeHierarchyUnsupported, ErrInlayHintsUnsupported, ErrSemanticTokensUnsupported,
	ErrPrepareRenameUnsupported,
	ErrNotOffered,
}

// addGrace is how long, once the servers a document needs have answered, one
// that adds to them is waited for.
const addGrace = 400 * time.Millisecond

// ErrAbsent is a request about a document whose language has no server that
// runs, and that none beside it is asked for either.
var ErrAbsent = errors.New("no language server")

// together asks every service that answers for s's documents for f, at once. A
// server that does not offer the request, stopped, or refuses it (Vue's has
// no word on a script's name, nor TypeScript's on an element) leaves the
// answer to the others. One of those the document needs that did not get to
// answer (a timeout) fails the request, as half an answer would pass for the
// whole; one that adds to them is not waited for past addGrace once they
// have (past requestTimeout, where they have nothing to say), and nothing it
// does fails the request. refused is what was left out
// for a refusal, for a caller whose joined answer is empty.
func together[T any](ctx context.Context, s *Service, f lang.Feature, ask func(context.Context, *Service) (T, error)) (answers []T, refused, err error) {
	services := s.each(f)
	if len(services) == 0 {
		return nil, nil, ErrAbsent
	}
	if len(services) == 1 {
		answer, err := ask(ctx, services[0].Service)
		if err != nil {
			return nil, nil, err
		}
		return []T{answer}, nil, nil
	}
	type reply struct {
		i      int
		answer T
		err    error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // what is not waited for is not wanted
	replies := make(chan reply, len(services))
	needed := 0
	for i, one := range services {
		if one.needed {
			needed++
		}
		go func() {
			answer, err := ask(ctx, one.Service)
			replies <- reply{i, answer, err}
		}()
	}
	got, answered := make([]T, len(services)), make([]bool, len(services))
	var none, late error
	var enough <-chan time.Time
	grace := time.Duration(0)
	for left := len(services); left > 0; {
		if wait := requestTimeout; needed == 0 {
			if slices.Contains(answered, true) {
				wait = addGrace
			}
			if wait != grace {
				grace, enough = wait, time.After(wait)
			}
		}
		var r reply
		select {
		case r = <-replies:
		case <-enough:
			left = 0
			continue
		}
		left--
		must := services[r.i].needed
		var said *jsonrpc2.Error
		switch {
		case r.err == nil:
			got[r.i], answered[r.i] = r.answer, true
		case slices.ContainsFunc(unsupported, func(u error) bool { return errors.Is(r.err, u) }):
			if none == nil || must {
				none = r.err
			}
		case !must:
			late = r.err
		case errors.Is(r.err, ErrStopped), errors.Is(r.err, ErrNotRenamed), errors.As(r.err, &said):
			refused = r.err
		default:
			return nil, nil, r.err
		}
		if must {
			needed--
		}
	}
	for i, ok := range answered {
		if ok {
			answers = append(answers, got[i])
		}
	}
	if len(answers) == 0 {
		return nil, nil, cmp.Or(refused, none, late)
	}
	return answers, refused, nil
}

// errHalf fails a request that one of the servers a document needs stopped
// for.
var errHalf = errors.New("one of this file's two language servers stopped: only half the places would be found")

// whole is ask for a request whose answer is acted on as complete (a rename,
// a name's usages): a server of the two a document needs that stopped fails
// it, and does not leave the answer to the other.
func whole[T any](s *Service, ask func(context.Context, *Service) (T, error)) func(context.Context, *Service) (T, error) {
	partner := s.partner()
	if partner == nil {
		return ask
	}
	return func(ctx context.Context, one *Service) (T, error) {
		answer, err := ask(ctx, one)
		if errors.Is(err, ErrStopped) && (one == s || one == partner) {
			err = errHalf
		}
		return answer, err
	}
}

// joined is together for lists: every answer's items, each once by key. An
// empty list with a refusal is the refusal.
func joined[T any, K comparable](ctx context.Context, s *Service, f lang.Feature, key func(T) K, ask func(context.Context, *Service) ([]T, error)) ([]T, error) {
	answers, refused, err := together(ctx, s, f, ask)
	if err != nil {
		return nil, err
	}
	if len(answers) == 1 && refused == nil {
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
	some := slices.DeleteFunc(slices.Clone(answers), func(l CompletionList) bool {
		out.Incomplete = out.Incomplete || l.Incomplete
		return len(l.Items) == 0
	})
	if len(some) == 1 { // the most there are (Tailwind's 23,000) come alone
		return CompletionList{Items: some[0].Items, Incomplete: out.Incomplete}
	}
	seen := map[name]bool{}
	for _, list := range some {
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

// ownStream takes out of a connection what the protocol's handler does not
// know: a server's own requests ("eslint/noConfig"), answered with nothing,
// as several servers end when they are refused, and the Vue server's
// questions for TypeScript, which are notifications.
type ownStream struct {
	jsonrpc2.Stream
	ask func(params []byte) // a question for TypeScript, its own copy (nil: nobody to ask)
}

// standard are the beginnings of the methods the protocol has.
var standard = []string{"$/", "client/", "textDocument/", "window/", "workspace/"}

func (r ownStream) Read(ctx context.Context) (jsonrpc2.Message, int64, error) {
	for {
		m, n, err := r.Stream.Read(ctx)
		if err != nil {
			return m, n, err
		}
		switch m := m.(type) {
		case *jsonrpc2.Notification:
			if r.ask != nil && m.Method() == methodTSServerRequest {
				r.ask(slices.Clone([]byte(m.Params())))
				continue
			}
		case *jsonrpc2.Call:
			if !slices.ContainsFunc(standard, func(s string) bool { return strings.HasPrefix(m.Method(), s) }) {
				if _, err := r.Write(ctx, jsonrpc2.NewResponse(m.ID(), jsonrpc2.RawMessage("null"), nil)); err != nil {
					return m, n, err
				}
				continue
			}
		}
		return m, n, err
	}
}

// relay asks the service s needs beside it what s's server (c) asked, [id, command,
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
	if ts := s.partner(); ts != nil {
		if body, err := ts.tsserver(ctx, asked[1:]); err == nil && len(body) > 0 {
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
