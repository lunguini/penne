package lsp

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

func speaking(t *testing.T) (*lsptest.Server, *Service, <-chan Event) {
	t.Helper()
	fake := lsptest.New()
	service, _, events := startService(t, fake)
	waitEvent(t, events, EventReady)
	return fake, service, events
}

// Work is told of from its beginning to its end, in the order it was sent,
// however much is said of it, and goes with the server.
func TestAServersProgress(t *testing.T) {
	t.Parallel()
	fake, service, events := speaking(t)
	ctx := t.Context()
	say := func(token, kind, title, message string, percent int) {
		t.Helper()
		if err := fake.Progress(ctx, token, kind, title, message, percent); err != nil {
			t.Fatal(err)
		}
	}
	if err := fake.Client().WorkDoneProgressCreate(ctx, &protocol.WorkDoneProgressCreateParams{Token: protocol.String("a")}); err != nil {
		t.Fatal(err)
	}
	say("a", "begin", "Indexing", "", -1)
	say("b", "begin", "Checking", "", 0)
	for i := range 500 {
		say("a", "report", "", "crate", i/5)
	}
	told := 0
	for {
		waitEvent(t, events, EventProgress)
		told++
		if w := service.Progress(); len(w) == 2 && w[0].Percent == 99 {
			if w[0].Title != "Indexing" || w[0].Message != "crate" || w[1].Title != "Checking" {
				t.Fatalf("%+v", w)
			}
			break
		}
	}
	if told > 50 {
		t.Errorf("told %d times of 500 reports", told)
	}
	for range 200 { // an end is never before its beginning
		say("c", "begin", "Short", "", -1)
		say("c", "end", "", "", -1)
	}
	say("b", "end", "", "", -1)
	for len(service.Progress()) != 1 {
		waitEvent(t, events, EventProgress)
	}
	if w := service.Progress()[0]; w.Title != "Indexing" {
		t.Errorf("left: %+v", w)
	}
	fake.Crash()
	waitEvent(t, events, EventRestarting)
	if w := service.Progress(); len(w) != 0 {
		t.Errorf("a server that stopped still does %+v", w)
	}
}

// Errors and warnings are for the user, the rest for the log; a question
// waits for its answer.
func TestAServersMessages(t *testing.T) {
	t.Parallel()
	fake, service, events := speaking(t)
	ctx, client := t.Context(), fake.Client()
	for kind, text := range map[protocol.MessageType]string{protocol.MessageTypeInfo: "hello", protocol.MessageTypeWarning: "old config"} {
		if err := client.ShowMessage(ctx, &protocol.ShowMessageParams{Type: kind, Message: text}); err != nil {
			t.Fatal(err)
		}
	}
	if m := waitEvent(t, events, EventMessage).Message; m.Severity != SeverityWarning || m.Text != "old config" {
		t.Errorf("said %+v", m)
	}
	if err := client.LogMessage(ctx, &protocol.LogMessageParams{Type: protocol.MessageTypeLog, Message: "loaded\n"}); err != nil {
		t.Fatal(err)
	}
	answer := make(chan *protocol.MessageActionItem, 1)
	go func() {
		a, _ := client.ShowMessageRequest(ctx, &protocol.ShowMessageRequestParams{Type: protocol.MessageTypeInfo, Message: "Reload?", Actions: []protocol.MessageActionItem{{Title: "Yes"}, {Title: "No"}}})
		answer <- a
	}()
	q := waitEvent(t, events, EventQuestion).Message
	if q.Text != "Reload?" || strings.Join(q.Actions, " ") != "Yes No" {
		t.Errorf("asked %+v", q)
	}
	q.Choose("No")
	q.Choose("Yes")
	if a := <-answer; a == nil || a.Title != "No" {
		t.Errorf("answered %+v", a)
	}
	var log []string
	for _, l := range service.Log() {
		log = append(log, l.Text)
	}
	if all := strings.Join(log, "|"); !strings.Contains(all, "Started") || !strings.Contains(all, "hello") || !strings.Contains(all, "old config") || !strings.Contains(all, "loaded") {
		t.Errorf("the log: %s", all)
	}
	for range 3 * maxLog {
		service.note(SeverityHint, strings.Repeat("x", 2*maxLogText), func(Event) {})
	}
	if l := service.Log(); len(l) != maxLog || len(l[0].Text) > maxLogText+3 {
		t.Errorf("%d lines kept", len(l))
	}
}

// A document a server wants shown is answered for, and its refreshes ask
// again: diagnostics of every open document by the service itself.
func TestAServerAsksForDocumentsAndRefreshes(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.DocumentDiagnostics = func(context.Context, *protocol.DocumentDiagnosticParams) ([]protocol.Diagnostic, error) {
		return nil, nil
	}
	service, _, events := startService(t, fake)
	service.Sync(uri.File(filepath.Join(service.root, "a.go")).String(), "go", buffer.FromString("package a\n"), 1)
	waitEvent(t, events, EventReady)
	fake.WaitFor(t, "textDocument/diagnostic", 1)
	ctx, client := t.Context(), fake.Client()
	shown := make(chan bool, 1)
	go func() {
		selection := protoRange(3, 0, 3, 2)
		r, err := client.ShowDocument(ctx, &protocol.ShowDocumentParams{URI: "file:///x.go", Selection: &selection})
		shown <- err == nil && r.Success
	}()
	show := waitEvent(t, events, EventShow).Show
	if show.URI != "file:///x.go" || show.External || show.Range == nil || show.Range.Start.Line != 3 {
		t.Errorf("to show: %+v", show)
	}
	show.Done(true)
	if !<-shown {
		t.Error("said not to be shown")
	}
	if err := client.SemanticTokensRefresh(ctx); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, events, EventTokensRefresh)
	if err := client.DiagnosticRefresh(ctx); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, events, EventDiagnosticsRefresh)
	fake.WaitFor(t, "textDocument/diagnostic", 2)
}

// What can be renamed is said beforehand, in each of the shapes a server
// answers in.
func TestPrepareRename(t *testing.T) {
	t.Parallel()
	r := protoRange(1, 4, 1, 8)
	var answer protocol.PrepareRenameResult
	var refusal error
	fake := lsptest.New()
	fake.Renames = true
	fake.PrepareRename = func(context.Context, *protocol.PrepareRenameParams) (protocol.PrepareRenameResult, error) {
		return answer, refusal
	}
	service, fileURI := readyDocument(t, fake, []string{"package p", "var name = 1"}, 1)
	ask := func() (RenameSpot, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		return service.PrepareRename(ctx, PositionQuery{URI: fileURI, Version: 1, At: Position{Line: 1, Character: 5}})
	}
	want := rangeFrom(r)
	for _, c := range []struct {
		answer protocol.PrepareRenameResult
		want   RenameSpot
	}{
		{&r, RenameSpot{Range: want}},
		{&protocol.PrepareRenamePlaceholder{Range: r, Placeholder: "pkg"}, RenameSpot{Range: want, Text: "pkg"}},
		{&protocol.PrepareRenameDefaultBehavior{DefaultBehavior: true}, RenameSpot{Word: true}},
	} {
		answer = c.answer
		if got, err := ask(); err != nil || got != c.want {
			t.Errorf("%+v, %v; want %+v", got, err, c.want)
		}
	}
	answer = nil
	if _, err := ask(); err != ErrNotRenamed { //nolint:errorlint // the very one
		t.Errorf("nothing to rename: %v", err)
	}
}
