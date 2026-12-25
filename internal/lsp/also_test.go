package lsp

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lang"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/testwait"
)

const tsURI = "file:///shop/a.ts"

// running starts a service on fake and returns it with its events.
func running(t *testing.T, server Server, fake *lsptest.Server) (*Service, chan Event) {
	t.Helper()
	s := NewService(server, "/shop", func(command string, args []string, root string) (Process, error) {
		return fake.Start(command, args, root)
	})
	events := make(chan Event, 64)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); <-s.Done() })
	go s.Run(ctx, func(e Event) { events <- e })
	return s, events
}

func suggests(labels ...string) func(context.Context, *protocol.CompletionParams) (protocol.CompletionResult, error) {
	return func(context.Context, *protocol.CompletionParams) (protocol.CompletionResult, error) {
		var out protocol.CompletionItemSlice
		for _, l := range labels {
			out = append(out, protocol.CompletionItem{Label: l})
		}
		return out, nil
	}
}

func labelsOf(l CompletionList) (out []string) {
	for _, i := range l.Items {
		out = append(out, i.Label)
	}
	return out
}

// A server put beside another has its documents at once, with those the other
// already had, adds to its answers after them, and is let go of with them.
func TestAServerBesideAnother(t *testing.T) {
	t.Parallel()
	main, lint := lsptest.New(), lsptest.New()
	main.Completion, lint.Completion = suggests("a", "b"), suggests("b", "c")
	main.Hovers, lint.Hovers = true, true
	say := func(text string) func(context.Context, *protocol.HoverParams) (*protocol.Hover, error) {
		return func(context.Context, *protocol.HoverParams) (*protocol.Hover, error) {
			return &protocol.Hover{Contents: &protocol.MarkupContent{Kind: "markdown", Value: text}}, nil
		}
	}
	main.Hover, lint.Hover = say("type"), say("rule")
	s, _ := running(t, Server{Command: "ts"}, main)
	also, _ := running(t, Server{Command: "lint"}, lint)
	s.Sync(tsURI, "typescript", buffer.FromString("one\n"), 1)
	main.WaitFor(t, protocol.MethodTextDocumentDidOpen, 1)
	s.Also(also)
	s.Also(also)
	lint.WaitFor(t, protocol.MethodTextDocumentDidOpen, 1)
	q := PositionQuery{URI: tsURI, Version: 2}
	s.Sync(tsURI, "typescript", buffer.FromString("two\n"), 2)
	if got, err := s.Completion(within(t), CompletionQuery{URI: tsURI, Version: 2}); err != nil || !slices.Equal(labelsOf(got), []string{"a", "b", "c"}) {
		t.Fatalf("suggestions: %v, %v", labelsOf(got), err)
	}
	if got, err := s.Hover(within(t), q); err != nil || got.Value != "type\n\nrule" {
		t.Fatalf("hover: %+v, %v", got, err)
	}
	if n := len(lint.Messages(protocol.MethodTextDocumentDidChange)); n != 1 {
		t.Errorf("the server beside heard of %d changes, want 1", n)
	}
	s.Without(also)
	lint.WaitFor(t, protocol.MethodTextDocumentDidClose, 1)
	if got, err := s.Completion(within(t), CompletionQuery{URI: tsURI, Version: 2}); err != nil || !slices.Equal(labelsOf(got), []string{"a", "b"}) {
		t.Fatalf("suggestions without it: %v, %v", labelsOf(got), err)
	}
}

// One that is slow, stopped, refuses or dies leaves the answer as it was.
func TestAServerBesideThatDoesNotAnswer(t *testing.T) {
	t.Parallel()
	main, lint := lsptest.New(), lsptest.New()
	main.Completion = suggests("a")
	lint.Completion = func(ctx context.Context, _ *protocol.CompletionParams) (protocol.CompletionResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	s, _ := running(t, Server{Command: "ts"}, main)
	also, _ := running(t, Server{Command: "lint"}, lint)
	s.Also(also)
	s.Sync(tsURI, "typescript", buffer.FromString("one\n"), 1)
	ask := func(what string) {
		t.Helper()
		start := time.Now()
		got, err := s.Completion(within(t), CompletionQuery{URI: tsURI, Version: 1})
		if err != nil || !slices.Equal(labelsOf(got), []string{"a"}) {
			t.Fatalf("%s: %v, %v", what, labelsOf(got), err)
		}
		if took := time.Since(start); took > testwait.Deadline/2 {
			t.Errorf("%s: it took %v", what, took)
		}
	}
	ask("slow")
	also.mu.Lock()
	also.stopped = true
	also.signalLocked()
	also.mu.Unlock()
	ask("stopped")
	if got, err := s.References(within(t), ReferenceQuery{PositionQuery: PositionQuery{URI: tsURI, Version: 1}}); err != nil {
		t.Fatalf("usages with one beside stopped: %+v, %v", got, err)
	}
}

// Where a language has no server that runs, those beside it answer alone;
// where they do not either, it is as without any.
func TestServersBesideNone(t *testing.T) {
	t.Parallel()
	lint := lsptest.New()
	lint.Completion = suggests("c")
	s := NewAbsent()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx, func(e Event) { t.Errorf("it said %+v", e) })
	s.Sync(tsURI, "typescript", buffer.FromString("one\n"), 1)
	if _, err := s.Completion(within(t), CompletionQuery{URI: tsURI, Version: 1}); !errors.Is(err, ErrAbsent) {
		t.Fatalf("with none: %v", err)
	}
	also, _ := running(t, Server{Command: "lint"}, lint)
	s.Also(also)
	if got, err := s.Completion(within(t), CompletionQuery{URI: tsURI, Version: 1}); err != nil || !slices.Equal(labelsOf(got), []string{"c"}) {
		t.Fatalf("suggestions: %v, %v", labelsOf(got), err)
	}
	if _, err := s.Formatting(within(t), DocumentQuery{URI: tsURI, Version: 1}); !errors.Is(err, ErrAbsent) {
		t.Fatalf("formatting: %v", err)
	}
	cancel()
	<-s.Done()
}

// A server is asked for no more than what its language says (Server.For), and
// one server formats.
func TestWhatAServerIsAskedFor(t *testing.T) {
	t.Parallel()
	main, lint := lsptest.New(), lsptest.New()
	main.Completion, lint.Completion = suggests("a"), suggests("b")
	main.Formats, lint.Formats = true, true
	formats := func(text string) func(context.Context, *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
		return func(context.Context, *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
			return []protocol.TextEdit{{NewText: text}}, nil
		}
	}
	main.Formatting, lint.Formatting = formats("main"), formats("lint")
	s, said := running(t, Server{Command: "ts", For: []lang.Feature{lang.Completion, lang.Formatting}}, main)
	also, _ := running(t, Server{Command: "lint", For: []lang.Feature{lang.Diagnostics, lang.Formatting}}, lint)
	s.Also(also)
	s.Sync(tsURI, "typescript", buffer.FromString("one\n"), 1)
	if got, err := s.Completion(within(t), CompletionQuery{URI: tsURI, Version: 1}); err != nil || !slices.Equal(labelsOf(got), []string{"a"}) {
		t.Fatalf("suggestions: %v, %v", labelsOf(got), err)
	}
	if _, err := s.Definition(within(t), PositionQuery{URI: tsURI, Version: 1}); !errors.Is(err, ErrDefinitionUnsupported) {
		t.Fatalf("a definition none is asked for: %v", err)
	}
	q := DocumentQuery{URI: tsURI, Version: 1}
	if got, err := s.Formatting(within(t), q); err != nil || len(got) != 1 || got[0].NewText != "main" {
		t.Fatalf("formatting: %+v, %v", got, err)
	}
	s.FormatWith(also)
	if got, err := s.Formatting(within(t), q); err != nil || len(got) != 1 || got[0].NewText != "lint" {
		t.Fatalf("formatting by the other: %+v, %v", got, err)
	}
	s.Without(also)
	if got, err := s.Formatting(within(t), q); err != nil || len(got) != 1 || got[0].NewText != "main" {
		t.Fatalf("formatting once it is gone: %+v, %v", got, err)
	}
	main.WaitFor(t, protocol.MethodTextDocumentFormatting, 2)
	for {
		select {
		case e := <-said:
			if e.Kind == EventDiagnostics {
				t.Fatal("problems of a server not asked for them")
			}
			continue
		default:
		}
		break
	}
}

// A server that fixes instead of formatting formats by its fixes, and they
// are asked for by their kind.
func TestAServerThatFixesFormats(t *testing.T) {
	t.Parallel()
	main, lint := lsptest.New(), lsptest.New()
	kind := protocol.CodeActionKind("source.fixAll.lint")
	lint.CodeActions = func(_ context.Context, p *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		if len(p.Context.Only) != 1 || p.Context.Only[0] != "source.fixAll.lint" {
			return nil, nil
		}
		return []protocol.CommandOrCodeAction{&protocol.CodeAction{Title: "Fix all", Kind: &kind, Edit: &protocol.WorkspaceEdit{
			Changes: map[uri.URI][]protocol.TextEdit{tsURI: {{NewText: "fixed"}}},
		}}}, nil
	}
	s, _ := running(t, Server{Command: "ts"}, main)
	also, _ := running(t, Server{Command: "lint", FixAll: "source.fixAll.lint"}, lint)
	s.Sync(tsURI, "typescript", buffer.FromString("one\n"), 1)
	q := DocumentQuery{URI: tsURI, Version: 1, Lines: 2}
	if got, err := s.FixAll(within(t), q); err != nil || got != nil {
		t.Fatalf("fixes with nobody to: %+v, %v", got, err)
	}
	s.Also(also)
	if got, err := s.FixAll(within(t), q); err != nil || len(got) != 1 || got[0].NewText != "fixed" {
		t.Fatalf("fixes: %+v, %v", got, err)
	}
	if _, err := s.Formatting(within(t), q); !errors.Is(err, ErrFormattingUnsupported) {
		t.Fatalf("formatting: %v", err)
	}
	s.FormatWith(also)
	if got, err := s.Formatting(within(t), q); err != nil || len(got) != 1 {
		t.Fatalf("formatting by fixes: %+v, %v", got, err)
	}
}

// The folder a server serves is told in its settings, and the files it is
// told of without asking.
func TestAServersFolder(t *testing.T) {
	t.Parallel()
	got := forRoot(map[string]any{"folder": map[string]any{"uri": WorkspaceURI, "name": WorkspaceName}, "on": true}, "/work/shop")
	folder := got["folder"].(map[string]any)
	if folder["uri"] != "file:///work/shop" || folder["name"] != "shop" || got["on"] != true {
		t.Fatalf("settings: %v", got)
	}
	fake := lsptest.New()
	s, events := running(t, Server{Command: "lint", Watch: []string{"**/eslint.config.*"}}, fake)
	for e := range events {
		if e.Kind == EventReady {
			break
		}
	}
	if w := s.Watches(); !w.Match("/shop/web/eslint.config.mjs") || w.Match("/shop/a.ts") {
		t.Fatalf("watched: %+v", w)
	}
}
