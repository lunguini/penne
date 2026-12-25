package lsptest

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"go.lsp.dev/jsonrpc2"
)

// The Vue language server asks a TypeScript server through its client, by
// notifications of its own: tsserver/request [[id, command, arguments]],
// answered by tsserver/response [[id, answer]]. A Server that plays it asks
// with AskTypeScript, usually while it answers a request; one that plays
// the TypeScript server answers in ExecuteCommand
// ("typescript.tsserverRequest").

// AskTypeScript puts a question to the client of the last session and waits
// for the answer.
func (s *Server) AskTypeScript(ctx context.Context, command string, args any) (json.RawMessage, error) {
	s.mu.Lock()
	if len(s.sessions) == 0 {
		s.mu.Unlock()
		return nil, errors.New("lsptest: no session")
	}
	sess := s.sessions[len(s.sessions)-1]
	s.asked++
	id := s.asked
	if s.asks == nil {
		s.asks = map[int]chan json.RawMessage{}
	}
	answer := make(chan json.RawMessage, 1)
	s.asks[id] = answer
	s.mu.Unlock()
	params, err := json.Marshal([]any{[]any{id, command, args}})
	if err != nil {
		return nil, err
	}
	if err := sess.conn.Notify(ctx, "tsserver/request", jsonrpc2.RawMessage(params)); err != nil {
		return nil, err
	}
	select {
	case a := <-answer:
		return a, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// answers takes tsserver/response out of a session's stream, which the
// protocol's handler does not know.
type answers struct {
	jsonrpc2.Stream
	s *Server
}

func (a answers) Read(ctx context.Context) (jsonrpc2.Message, int64, error) {
	for {
		m, n, err := a.Stream.Read(ctx)
		note, ok := m.(*jsonrpc2.Notification)
		if !ok || err != nil || note.Method() != "tsserver/response" {
			return m, n, err
		}
		params := slices.Clone([]byte(note.Params()))
		a.s.record(note.Method(), params)
		var said [][]json.RawMessage
		var id int
		if json.Unmarshal(params, &said) != nil || len(said) != 1 || len(said[0]) != 2 || json.Unmarshal(said[0][0], &id) != nil {
			continue
		}
		a.s.mu.Lock()
		if to := a.s.asks[id]; to != nil {
			delete(a.s.asks, id)
			to <- said[0][1]
		}
		a.s.mu.Unlock()
	}
}
