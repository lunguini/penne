package lsp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/testwait"
)

func TestUTF16Positions(t *testing.T) {
	t.Parallel()
	line := "a😀éz"
	if got := UTF16Column(line, len("a😀")); got != 3 {
		t.Fatalf("UTF16Column after the emoji = %d, want 3", got)
	}
	if got := ByteColumn(line, 3); got != len("a😀") {
		t.Fatalf("ByteColumn = %d, want %d", got, len("a😀"))
	}
	if got := ByteColumn(line, 2); got != 1 {
		t.Fatalf("a surrogate midpoint mapped to byte %d, want the emoji's first byte", got)
	}
	if got := ByteColumn(line, 99); got != len(line) {
		t.Fatalf("a column past the line = %d, want its end", got)
	}
	// A column inside a multi-byte rune is that rune's start.
	if got := UTF16Column(line, 2); got != 1 {
		t.Fatalf("UTF16Column inside the emoji = %d, want 1", got)
	}
	// Combining marks count as their own units; CJK is one unit per rune.
	cjk := "名前x"
	if got := UTF16Column(cjk, len("名前")); got != 2 {
		t.Fatalf("UTF16Column after two CJK runes = %d, want 2", got)
	}
	if got := ByteColumn(cjk, 2); got != len("名前") {
		t.Fatalf("ByteColumn of the ASCII rune after CJK = %d, want %d", got, len("名前"))
	}
	lines := []string{"a😀", "z"}
	if got := PositionIn(lines, 1, 1); got != (Position{Line: 1, Character: 1}) {
		t.Fatalf("PositionIn = %+v", got)
	}
	if got := ByteColumnIn(lines, Position{Line: 0, Character: 3}); got != len("a😀") {
		t.Fatalf("ByteColumnIn = %d", got)
	}
}

func TestChangeBetween(t *testing.T) {
	t.Parallel()
	text := func(lines ...string) buffer.Text { return buffer.New(lines) }
	tests := []struct {
		name          string
		before, after buffer.Text
		want          Change
	}{
		{"same line", text("a", "hello world"), text("a", "hello there"), Change{Range: Range{Start: Position{Line: 1, Character: 6}, End: Position{Line: 1, Character: 11}}, Text: "there"}},
		{"emoji", text("var 名 = \"😀\""), text("var 名 = \"😃\""), Change{Range: Range{Start: Position{Line: 0, Character: 9}, End: Position{Line: 0, Character: 11}}, Text: "😃"}},
		{"cjk keeps its unit count", text("x := 名"), text("x := 前名"), Change{Range: Range{Start: Position{Line: 0, Character: 5}, End: Position{Line: 0, Character: 5}}, Text: "前"}},
		{"typing at the start", text("abc"), text("xabc"), Change{Range: Range{Start: Position{}, End: Position{}}, Text: "x"}},
		{"typing at the end", text("abc"), text("abcx"), Change{Range: Range{Start: Position{Character: 3}, End: Position{Character: 3}}, Text: "x"}},
		{"lines inserted before the first", text("b"), text("a", "x", "b"), Change{Range: Range{Start: Position{}, End: Position{}}, Text: "a\nx\n"}},
		{"lines inserted in the middle", text("a", "d"), text("a", "b", "c", "d"), Change{Range: Range{Start: Position{Line: 1}, End: Position{Line: 1}}, Text: "b\nc\n"}},
		{"lines appended at the end", text("a", "b"), text("a", "b", "c", "d"), Change{Range: Range{Start: Position{Line: 1, Character: 1}, End: Position{Line: 1, Character: 1}}, Text: "\nc\nd"}},
		{"lines deleted in the middle", text("a", "b", "c", "d"), text("a", "d"), Change{Range: Range{Start: Position{Line: 1}, End: Position{Line: 3}}, Text: ""}},
		{"lines deleted through the end", text("a", "b", "c"), text("a"), Change{Range: Range{Start: Position{Character: 1}, End: Position{Line: 2, Character: 1}}, Text: ""}},
		{"a block replaced", text("a", "b", "c"), text("a", "B", "C", "d", "c"), Change{Range: Range{Start: Position{Line: 1}, End: Position{Line: 1, Character: 1}}, Text: "B\nC\nd"}},
		{"refined inside the changed lines", text("f(1)", "g(2)"), text("f(3)", "g(4)"), Change{Range: Range{Start: Position{Character: 2}, End: Position{Line: 1, Character: 3}}, Text: "3)\ng(4"}},
		{"nothing shared inside", text("ab", "cd"), text("ax", "yd"), Change{Range: Range{Start: Position{Character: 1}, End: Position{Line: 1, Character: 1}}, Text: "x\ny"}},
		{"one line becomes many", text("x := 1"), text("x := []int{", "\t1,"), Change{Range: Range{Start: Position{Character: 5}, End: Position{Character: 6}}, Text: "[]int{\n\t1,"}},
		{"CRLF text syncs as LF", buffer.NewFile([]string{"a", "b"}, true, true, nil), buffer.NewFile([]string{"a", "B"}, true, true, nil), Change{Range: Range{Start: Position{Line: 1}, End: Position{Line: 1, Character: 1}}, Text: "B"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ChangeBetween(tc.before, tc.after)
			if !ok {
				t.Fatalf("ChangeBetween reported no change")
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ChangeBetween = %+v, want %+v", got, tc.want)
			}
			if _, ok := ChangeBetween(tc.before, tc.before); ok {
				t.Fatal("identical texts produced a change")
			}
		})
	}
}

// TestChangeBetweenAppliesToTheServersText checks the property the server
// depends on: the change, applied to the text the server had in UTF-16
// coordinates, gives exactly the new text, for random edits of text with
// multi-byte and surrogate-pair runes.
func TestChangeBetweenAppliesToTheServersText(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1, 2))
	pieces := []string{"a", "é", "名", "😀", " ", "\n", "x", "\n\n", ""}
	random := func(n int) string {
		var b strings.Builder
		for range n {
			b.WriteString(pieces[rng.IntN(len(pieces))])
		}
		return b.String()
	}
	at := func(text buffer.Text) buffer.Pos {
		line := rng.IntN(text.Lines())
		l := text.Line(line)
		col := 0
		if l != "" {
			col = clampRuneBoundary(l, rng.IntN(len(l)+1))
		}
		return buffer.Pos{Line: line, Col: col}
	}
	for i := range 3000 {
		before := buffer.FromString(random(rng.IntN(12)))
		from, to := at(before), at(before)
		if to.Line < from.Line || to.Line == from.Line && to.Col < from.Col {
			from, to = to, from
		}
		after, _ := before.Replace(from, to, random(rng.IntN(6)))
		change, ok := ChangeBetween(before, after)
		if !ok {
			if before.String() != after.String() {
				t.Fatalf("#%d: no change reported for %q -> %q", i, before.String(), after.String())
			}
			continue
		}
		if got := applyChange(before.String(), change); got != after.String() {
			t.Fatalf("#%d: %q with %+v = %q, want %q", i, before.String(), change, got, after.String())
		}
	}
}

// applyChange is what a server does with an incremental change.
func applyChange(text string, c Change) string {
	lines := strings.Split(text, "\n")
	offset := func(p Position) int {
		n := 0
		for i := 0; i < int(p.Line); i++ {
			n += len(lines[i]) + 1
		}
		return n + ByteColumn(lines[p.Line], p.Character)
	}
	return text[:offset(c.Range.Start)] + c.Text + text[offset(c.Range.End):]
}

// A function or method name where it is declared colours as a function,
// every call as a method: the grammars' meaning, so a server does not flip
// them.
func TestSemanticDeclarationsAreFunctionsAndCallsMethods(t *testing.T) {
	t.Parallel()
	legend := protocol.SemanticTokensLegend{
		TokenTypes:     []string{"method", "function"},
		TokenModifiers: []string{"declaration", "definition", "defaultLibrary"},
	}
	data := []uint32{
		0, 0, 1, 0, 1, // method declaration
		0, 2, 1, 1, 2, // function definition
		0, 2, 1, 0, 0, // method call
		0, 2, 1, 1, 0, // function call
		0, 2, 1, 1, 4, // default-library function call
	}
	got := DecodeSemanticTokens(data, legend)
	want := []syntax.Kind{syntax.KindFunction, syntax.KindFunction, syntax.KindMethod, syntax.KindMethod, syntax.KindBuiltin}
	if len(got) != len(want) {
		t.Fatalf("decoded %d tokens: %+v", len(got), got)
	}
	for i := range want {
		if got[i].Kind != want[i] {
			t.Errorf("token %d kind = %v, want %v", i, got[i].Kind, want[i])
		}
	}
}

func TestDecodeSemanticTokensUsesServerLegend(t *testing.T) {
	t.Parallel()
	legend := protocol.SemanticTokensLegend{
		TokenTypes:     []string{"variable", "parameter", "method", "function", "typeParameter", "namespace", "keyword", "property"},
		TokenModifiers: []string{"readonly", "defaultLibrary"},
	}
	data := []uint32{
		0, 0, 1, 0, 1, // readonly variable
		0, 2, 1, 1, 0, // parameter
		0, 2, 1, 2, 0, // method
		1, 0, 1, 3, 2, // default-library function
		0, 2, 1, 4, 0, // type parameter
		0, 2, 1, 5, 0, // namespace
		0, 2, 1, 6, 0, // keyword: not decoded, tree-sitter has it
		0, 2, 1, 7, 0, // property
		0, 0, 0, 0, 0, // empty: dropped
		0, 1, 1, 99, 0, // unknown type: dropped
	}
	got := DecodeSemanticTokens(data, legend)
	want := []syntax.Kind{syntax.KindConstant, syntax.KindParameter, syntax.KindMethod, syntax.KindBuiltin, syntax.KindTypeParameter, syntax.KindNamespace, syntax.KindProperty}
	if len(got) != len(want) {
		t.Fatalf("decoded %d tokens: %+v", len(got), got)
	}
	for i := range want {
		if got[i].Kind != want[i] {
			t.Errorf("token %d kind = %v, want %v", i, got[i].Kind, want[i])
		}
	}
	if got[1].Range != (Range{Start: Position{Character: 2}, End: Position{Character: 3}}) {
		t.Errorf("second token = %+v", got[1].Range)
	}
	if got[3].Range != (Range{Start: Position{Line: 1}, End: Position{Line: 1, Character: 1}}) {
		t.Errorf("a delta line resets the character: %+v", got[3].Range)
	}
	if DecodeSemanticTokens([]uint32{0, 0}, legend) != nil {
		t.Fatal("malformed semantic-token data was accepted")
	}
}

func TestSpansConvertTokensToByteColumns(t *testing.T) {
	t.Parallel()
	text := buffer.New([]string{"package p", "名 := \"😀\""})
	tokens := []Token{
		{Range: Range{Start: Position{Line: 1, Character: 0}, End: Position{Line: 1, Character: 1}}, Kind: syntax.KindVariable},
		{Range: Range{Start: Position{Line: 1, Character: 6}, End: Position{Line: 1, Character: 8}}, Kind: syntax.KindString},     // the emoji, two units
		{Range: Range{Start: Position{Line: 7, Character: 0}, End: Position{Line: 7, Character: 1}}, Kind: syntax.KindVariable},   // no such line
		{Range: Range{Start: Position{Line: 1, Character: 99}, End: Position{Line: 1, Character: 99}}, Kind: syntax.KindVariable}, // past the end
		{Range: Range{Start: Position{Line: 0}, End: Position{Line: 1, Character: 2}}, Kind: syntax.KindVariable},                 // spans lines
	}
	got := Spans(tokens, text)
	want := map[int][]syntax.Span{1: {
		{Start: 0, End: len("名"), Kind: syntax.KindVariable},
		{Start: len("名 := \""), End: len("名 := \"😀"), Kind: syntax.KindString},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Spans = %+v, want %+v", got, want)
	}
}

func startService(t *testing.T, fake *lsptest.Server) (*Service, context.CancelFunc, <-chan Event) {
	t.Helper()
	root := t.TempDir()
	service := NewService(Server{Command: "fake", Settings: map[string]any{"semanticTokens": true}}, root, func(command string, args []string, root string) (Process, error) {
		return fake.Start(command, args, root)
	})
	events := make(chan Event, 64)
	ctx, cancel := context.WithCancel(context.Background())
	go service.Run(ctx, func(e Event) { events <- e })
	t.Cleanup(func() {
		cancel()
		if _, ok := testwait.RecvOK(service.Done()); !ok {
			t.Error("the service did not stop")
		}
	})
	return service, cancel, events
}

// readyDocument starts a fake server with a synced main.go document.
func readyDocument(t *testing.T, fake *lsptest.Server, source []string, version int32) (*Service, string) {
	t.Helper()
	service, _, events := startService(t, fake)
	fileURI := string(uri.File(filepath.Join(service.root, "main.go")))
	service.Sync(fileURI, "go", buffer.New(source), version)
	waitEvent(t, events, EventReady)
	return service, fileURI
}

type blockedDidOpenProcess struct {
	Process
	blocked    chan struct{}
	released   chan struct{}
	killed     chan struct{}
	blockOnce  sync.Once
	releaseOne sync.Once
	killOnce   sync.Once
}

func (p *blockedDidOpenProcess) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte(`"method":"textDocument/didOpen"`)) {
		p.blockOnce.Do(func() { close(p.blocked) })
		<-p.released
		return 0, io.ErrClosedPipe
	}
	return p.Process.Write(b)
}

func (p *blockedDidOpenProcess) release() {
	p.releaseOne.Do(func() { close(p.released) })
}

func (p *blockedDidOpenProcess) Kill() error {
	p.release()
	p.killOnce.Do(func() { close(p.killed) })
	return p.Process.Kill()
}

func (p *blockedDidOpenProcess) Close() error {
	p.release()
	return p.Process.Close()
}

func waitEvent(t *testing.T, events <-chan Event, kind EventKind) Event {
	t.Helper()
	for {
		if e := testwait.Recv(t, events, fmt.Sprintf("an event of kind %d", kind)); e.Kind == kind {
			return e
		}
	}
}

func decode(t *testing.T, m lsptest.Message, v any) {
	t.Helper()
	if err := protocol.Unmarshal(m.Params, v); err != nil {
		t.Fatal(err)
	}
}

func TestServiceSyncsDocumentsOverPipes(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	service, _, events := startService(t, fake)
	fileURI := string(uri.File(filepath.Join(service.root, "main.go")))
	service.Sync(fileURI, "go", buffer.NewFile([]string{"package p", "var name = \"😀\""}, true, true, nil), 1)
	waitEvent(t, events, EventReady)

	opened := fake.WaitFor(t, "textDocument/didOpen", 1)
	var open protocol.DidOpenTextDocumentParams
	decode(t, opened, &open)
	if open.TextDocument.LanguageID != "go" || open.TextDocument.Version != 1 || open.TextDocument.Text != "package p\nvar name = \"😀\"\n" && open.TextDocument.Text != "package p\nvar name = \"😀\"" {
		t.Fatalf("didOpen = %+v", open.TextDocument)
	}
	if string(open.TextDocument.URI) != fileURI {
		t.Fatalf("didOpen URI = %s, want %s", open.TextDocument.URI, fileURI)
	}
	d := waitEvent(t, events, EventDiagnostics).Diagnostics
	if d.URI != fileURI || d.Version == nil || *d.Version != 1 || len(d.Items) != 1 || d.Items[0].Severity != SeverityError || d.Items[0].Message != "undefined: name" {
		t.Fatalf("diagnostics = %+v", d)
	}
	// The server asked for its configuration and got the table's settings.
	fake.WaitFor(t, "initialized", 1)
	testwait.Until(t, "the server's configuration request to be answered", func() bool { return len(fake.Settings()) > 0 })
	if settings := fake.Settings(); len(settings) != 1 || string(settings[0]) != `{"semanticTokens":true}` {
		t.Fatalf("configuration answered %q", settings)
	}

	// A range request waits for the server to have version 1.
	tokens, err := service.SemanticTokens(context.Background(), fileURI, Range{Start: Position{}, End: Position{Line: 1, Character: 17}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 2 || tokens[0].Kind != syntax.KindConstant || tokens[1].Kind != syntax.KindParameter {
		t.Fatalf("semantic tokens = %+v", tokens)
	}
	fake.WaitFor(t, "textDocument/semanticTokens/range", 1)

	service.Sync(fileURI, "go", buffer.New([]string{"package p", "var name = \"😃\""}), 2)
	changed := fake.WaitFor(t, "textDocument/didChange", 1)
	var change protocol.DidChangeTextDocumentParams
	decode(t, changed, &change)
	if change.TextDocument.Version != 2 || len(change.ContentChanges) != 1 {
		t.Fatalf("didChange = %+v", change)
	}
	partial, ok := change.ContentChanges[0].(*protocol.TextDocumentContentChangePartial)
	if !ok {
		t.Fatalf("content change type = %T", change.ContentChanges[0])
	}
	if partial.Range.Start.Line != 1 || partial.Range.Start.Character != 12 || partial.Range.End.Character != 14 || partial.Text != "😃" {
		t.Fatalf("didChange range = %+v, text %q", partial.Range, partial.Text)
	}
	waitEvent(t, events, EventDiagnostics) // version 2's, after the change

	// Versions handed over faster than they are sent coalesce: whatever
	// the server hears, its changes take version 2's text to version 4's.
	service.Sync(fileURI, "go", buffer.New([]string{"package p", "var name = \"😃x\""}), 3)
	service.Sync(fileURI, "go", buffer.New([]string{"package p", "var name = \"😃xy\""}), 4)
	text := "package p\nvar name = \"😃\""
	for n := 2; ; n++ {
		decode(t, fake.WaitFor(t, "textDocument/didChange", n), &change)
		partial, ok = change.ContentChanges[0].(*protocol.TextDocumentContentChangePartial)
		if !ok || change.TextDocument.Version < 3 {
			t.Fatalf("didChange #%d = %+v (%T)", n, change.TextDocument, change.ContentChanges[0])
		}
		text = applyChange(text, Change{Range: rangeFrom(partial.Range), Text: partial.Text})
		if change.TextDocument.Version == 4 {
			break
		}
	}
	if text != "package p\nvar name = \"😃xy\"" {
		t.Fatalf("the server's text after the changes = %q", text)
	}

	service.Saved(fileURI)
	fake.WaitFor(t, "textDocument/didSave", 1)
	service.Close(fileURI)
	fake.WaitFor(t, "textDocument/didClose", 1)
}

func TestServiceReopensWhenDocumentVersionDecreases(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	root := t.TempDir()
	proc, err := fake.Start("fake", nil, root)
	if err != nil {
		t.Fatal(err)
	}
	c := newClient(jsonrpc2.NewStream(proc), root, nil, nil)
	t.Cleanup(func() {
		c.close()
		_ = proc.Kill()
	})
	if err := c.initialize(t.Context()); err != nil {
		t.Fatal(err)
	}

	fileURI := string(uri.File(filepath.Join(root, "main.go")))
	oldText := buffer.New([]string{"old"})
	if err := c.didOpen(t.Context(), fileURI, "go", oldText.String(), 4); err != nil {
		t.Fatal(err)
	}
	fake.WaitFor(t, "textDocument/didOpen", 1)

	service := NewService(Server{Command: "fake"}, root, nil)
	service.Close(fileURI)
	service.Sync(fileURI, "go", buffer.New([]string{"new"}), 1)
	openedDocs := map[string]*syncedDocument{
		fileURI: {language: "go", text: oldText, version: 4},
	}
	if err := service.flush(t.Context(), proc, c, openedDocs); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the reopened document notification", func() bool {
		return len(fake.Messages("textDocument/didClose"))+len(fake.Messages("textDocument/didChange")) > 0
	})
	if got := fake.Messages("textDocument/didClose"); len(got) != 1 {
		t.Fatalf("didClose notifications = %d, want one before reopening; didChange=%d", len(got), len(fake.Messages("textDocument/didChange")))
	}
	opened := fake.WaitFor(t, "textDocument/didOpen", 2)
	var params protocol.DidOpenTextDocumentParams
	decode(t, opened, &params)
	if params.TextDocument.Version != 1 || params.TextDocument.Text != "new" {
		t.Fatalf("reopened document = version %d text %q, want version 1 with new text", params.TextDocument.Version, params.TextDocument.Text)
	}
	if got := fake.Messages("textDocument/didChange"); len(got) != 0 {
		t.Fatalf("a reopened document was sent a lower-version didChange: %s", got[0].Params)
	}

	// An equal version can follow a close too: the app restarts its version
	// counter when it opens the document again.
	service.Close(fileURI)
	service.Sync(fileURI, "go", buffer.New([]string{"same version, new text"}), 1)
	if err := service.flush(t.Context(), proc, c, openedDocs); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the equal-version reopen", func() bool {
		return len(fake.Messages("textDocument/didClose"))+len(fake.Messages("textDocument/didChange")) > 1
	})
	if got := fake.Messages("textDocument/didClose"); len(got) != 2 {
		t.Fatalf("didClose notifications = %d, want two after both reopen cases", len(got))
	}
	opened = fake.WaitFor(t, "textDocument/didOpen", 3)
	decode(t, opened, &params)
	if params.TextDocument.Version != 1 || params.TextDocument.Text != "same version, new text" {
		t.Fatalf("equal-version reopen = version %d text %q", params.TextDocument.Version, params.TextDocument.Text)
	}
	if got := fake.Messages("textDocument/didChange"); len(got) != 0 {
		t.Fatalf("a reopened document was sent didChange: %s", got[0].Params)
	}
}

func TestServiceKillsAndRestartsWhenSyncFlushStalls(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	root := t.TempDir()
	var first *blockedDidOpenProcess
	starts := 0
	service := NewService(Server{Command: "fake"}, root, func(command string, args []string, root string) (Process, error) {
		proc, err := fake.Start(command, args, root)
		if err != nil {
			return nil, err
		}
		starts++
		if starts == 1 {
			first = &blockedDidOpenProcess{
				Process: proc, blocked: make(chan struct{}), released: make(chan struct{}), killed: make(chan struct{}),
			}
			return first, nil
		}
		return proc, nil
	})
	service.flushLimit = 100 * time.Millisecond
	events := make(chan Event, 16)
	ctx, cancel := context.WithCancel(context.Background())
	go service.Run(ctx, func(e Event) { events <- e })
	t.Cleanup(func() {
		cancel()
		if _, ok := testwait.RecvOK(service.Done()); !ok {
			t.Error("the service did not stop")
		}
	})
	waitEvent(t, events, EventReady)

	fileURI := string(uri.File(filepath.Join(root, "large.go")))
	service.Sync(fileURI, "go", buffer.FromString(strings.Repeat("x", 128<<10)), 1)
	testwait.Recv(t, first.blocked, "the large didOpen write to block")
	if restart := waitEvent(t, events, EventRestarting); !errors.Is(restart.Err, context.DeadlineExceeded) {
		t.Fatalf("restart error = %v, want the flush deadline", restart.Err)
	}
	testwait.Recv(t, first.killed, "the blocked server process to be killed")
	waitEvent(t, events, EventReady)
	fake.WaitFor(t, "textDocument/didOpen", 1)
	if got := fake.Starts(); got != 2 {
		t.Fatalf("server sessions = %d, want the timed-out session and its restart", got)
	}
}

func TestServiceFullTextSyncForServerWithoutIncrementalSync(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Incremental = false
	service, _, events := startService(t, fake)
	fileURI := string(uri.File(filepath.Join(service.root, "main.go")))
	service.Sync(fileURI, "go", buffer.New([]string{"a"}), 1)
	waitEvent(t, events, EventReady)
	fake.WaitFor(t, "textDocument/didOpen", 1)
	service.Sync(fileURI, "go", buffer.New([]string{"a", "b"}), 2)
	var change protocol.DidChangeTextDocumentParams
	decode(t, fake.WaitFor(t, "textDocument/didChange", 1), &change)
	whole, ok := change.ContentChanges[0].(*protocol.TextDocumentContentChangeWholeDocument)
	if !ok || whole.Text != "a\nb" {
		t.Fatalf("didChange = %+v", change.ContentChanges)
	}
}

func TestServiceWithoutRangeTokens(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.RangeTokens = false
	service, _, events := startService(t, fake)
	fileURI := string(uri.File(filepath.Join(service.root, "main.go")))
	service.Sync(fileURI, "go", buffer.New([]string{"a"}), 1)
	waitEvent(t, events, EventReady)
	_, err := service.SemanticTokens(context.Background(), fileURI, Range{}, 1)
	if !errors.Is(err, ErrSemanticTokensUnsupported) {
		t.Fatalf("SemanticTokens error = %v, want ErrSemanticTokensUnsupported", err)
	}
}

func TestServiceRestartsACrashedServer(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	service, _, events := startService(t, fake)
	fileURI := string(uri.File(filepath.Join(service.root, "main.go")))
	service.Sync(fileURI, "go", buffer.New([]string{"a"}), 1)
	waitEvent(t, events, EventReady)
	fake.WaitFor(t, "textDocument/didOpen", 1)

	fake.Crash()
	restart := waitEvent(t, events, EventRestarting)
	if restart.Attempt != 1 || restart.Err == nil {
		t.Fatalf("restart event = %+v", restart)
	}
	waitEvent(t, events, EventReady)
	if fake.Starts() != 2 {
		t.Fatalf("sessions started = %d, want 2", fake.Starts())
	}
	// The new server is told about the document again.
	fake.WaitFor(t, "textDocument/didOpen", 2)
	if _, err := service.SemanticTokens(context.Background(), fileURI, Range{}, 1); err != nil {
		t.Fatalf("tokens after the restart: %v", err)
	}
}

func TestServiceBoundsRestartAttempts(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	starts := 0
	service := NewService(Server{Command: "broken"}, t.TempDir(), func(string, []string, string) (Process, error) {
		mu.Lock()
		starts++
		mu.Unlock()
		return nil, errors.New("failed to start")
	})
	events := make(chan Event, 8)
	service.Run(context.Background(), func(event Event) { events <- event })
	var failure Event
	for failure.Kind != EventFailed {
		failure = testwait.Recv(t, events, "the restart loop to give up")
	}
	mu.Lock()
	defer mu.Unlock()
	if starts != maxRestarts+1 || failure.Attempt != maxRestarts {
		t.Fatalf("starts %d, failed after attempt %d", starts, failure.Attempt)
	}
	if _, err := service.SemanticTokens(context.Background(), "file:///x", Range{}, 1); !errors.Is(err, ErrStopped) {
		t.Fatalf("SemanticTokens after failing = %v, want ErrStopped", err)
	}
}

func TestServiceMissingExecutableStopsWithoutRestart(t *testing.T) {
	t.Parallel()
	starts := 0
	service := NewService(Server{Command: "missing"}, t.TempDir(), func(string, []string, string) (Process, error) {
		starts++
		return nil, exec.ErrNotFound
	})
	var got []Event
	service.Run(context.Background(), func(event Event) { got = append(got, event) })
	if starts != 1 || len(got) != 1 || got[0].Kind != EventUnavailable {
		t.Fatalf("starts %d, events %+v", starts, got)
	}
}

func TestServiceShutsDownByTheProtocol(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	service, cancel, events := startService(t, fake)
	fileURI := string(uri.File(filepath.Join(service.root, "main.go")))
	service.Sync(fileURI, "go", buffer.New([]string{"a"}), 1)
	waitEvent(t, events, EventReady)
	cancel()
	testwait.Recv(t, service.Done(), "the service to stop")
	fake.WaitFor(t, "shutdown", 1)
	fake.WaitFor(t, "exit", 1)
	if len(fake.Messages("textDocument/didClose")) != 0 {
		t.Fatal("shutdown closed documents: the protocol's exit ends them")
	}
}

func TestGoplsIntegration(t *testing.T) {
	config, _, ok := FindServer("go")
	if !ok {
		t.Skip("gopls is not installed")
	}
	root := t.TempDir()
	files := map[string]string{
		"go.mod":  "module example.com/penne-lsp-test\n\ngo 1.26.0\n",
		"main.go": "package main\n\nimport \"fmt\"\n\nconst Greeting = \"hello\"\n\n// Greeter greets.\ntype Greeter struct{ Name string }\n\nfunc (g Greeter) Greet(times int) string {\n\tname := g.Name\n\tif len(name) == 0 {\n\t\tname = \"stranger\"\n\t}\n\treturn fmt.Sprintf(\"%s %s %d\", name, Greeting, times)\n}\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	service := NewService(config, root, StartProcess)
	events := make(chan Event, 64)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	go service.Run(ctx, func(e Event) { events <- e })
	text := buffer.FromString(strings.TrimSuffix(files["main.go"], "\n"))
	fileURI := string(uri.File(filepath.Join(root, "main.go")))
	service.Sync(fileURI, "go", text, 1)
	waitEvent(t, events, EventReady)

	// gopls answers range requests before its first load finishes, with
	// nothing: ask until the workspace is loaded and tokens come.
	whole := Range{Start: Position{}, End: PositionIn(strings.Split(files["main.go"], "\n"), 15, 0)}
	var tokens []Token
	for deadline := time.Now().Add(25 * time.Second); len(tokens) == 0; {
		if time.Now().After(deadline) {
			t.Fatal("gopls returned no semantic tokens")
		}
		got, err := service.SemanticTokens(ctx, fileURI, whole, 1)
		if err != nil {
			t.Fatal(err)
		}
		tokens = got
		if len(tokens) == 0 {
			time.Sleep(200 * time.Millisecond)
		}
	}
	spans := Spans(tokens, text)
	kinds := map[syntax.Kind]bool{}
	for _, line := range spans {
		for _, sp := range line {
			kinds[sp.Kind] = true
		}
	}
	for _, want := range []syntax.Kind{syntax.KindNamespace, syntax.KindType, syntax.KindMethod, syntax.KindParameter, syntax.KindVariable, syntax.KindFunction, syntax.KindBuiltin} {
		if !kinds[want] {
			t.Errorf("no %v token among %+v", want, spans)
		}
	}
	if !kinds[syntax.KindConstant] {
		t.Errorf("the const Greeting did not come back as a constant: %+v", spans)
	}
	cancel()
	testwait.Recv(t, service.Done(), "gopls to shut down")
}

func TestFindServerUsesGoBinDirectories(t *testing.T) {
	bin := t.TempDir()
	name := "gopls"
	if os.PathSeparator == '\\' {
		name += ".exe"
	}
	path := filepath.Join(bin, name)
	if err := os.WriteFile(path, []byte("fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GOBIN", bin)
	t.Setenv("GOPATH", t.TempDir())
	if got, ok := FindExecutable("gopls"); !ok || got != path {
		t.Fatalf("FindExecutable = %q, %v; want %q", got, ok, path)
	}
	if _, ok := FindExecutable("penne-no-such-server"); ok {
		t.Fatal("FindExecutable found a program that is not there")
	}
}

func TestConfigForReturnsIndependentArguments(t *testing.T) {
	t.Parallel()
	a, ok := ConfigFor("go")
	if !ok || !reflect.DeepEqual(a.Args, []string{"serve"}) {
		t.Fatalf("ConfigFor(go) = %+v, %v", a, ok)
	}
	a.Args[0] = "mutated"
	b, _ := ConfigFor("go")
	if b.Args[0] != "serve" {
		t.Fatalf("mutating returned args changed config: %v", b.Args)
	}
	if _, ok := ConfigFor("plain"); ok {
		t.Fatal("plain text has a server")
	}
}

// A capability is offered as true or as its options; false, nil or a nil
// options pointer is none.
func TestServed(t *testing.T) {
	t.Parallel()
	var none *protocol.HoverOptions
	for _, tc := range []struct {
		value any
		want  bool
	}{
		{protocol.Boolean(true), true}, {protocol.Boolean(false), false}, {nil, false},
		{&protocol.HoverOptions{}, true}, {none, false}, {&protocol.SemanticTokensOptionsRange{}, true},
	} {
		if got := served(tc.value); got != tc.want {
			t.Errorf("served(%#v) = %v, want %v", tc.value, got, tc.want)
		}
	}
}
