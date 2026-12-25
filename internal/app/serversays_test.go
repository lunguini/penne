package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/lsp/lsptest"
)

func talkingServer(t *testing.T, options ...testOption) (*flatest.Driver[State], *lsptest.Server, string) {
	t.Helper()
	fake := lsptest.New()
	root := languageFixture(t)
	d := launch(t, root, append([]testOption{withLanguageServer(fake)}, options...)...)
	d.Resize(160, 40)
	openMain(t, d)
	fake.WaitFor(t, "initialized", 1)
	waitFor(t, d, "the server", func(s *State) bool { return s.currentFile().diagnostics.answered })
	return d, fake, root
}

func statusLine(d *flatest.Driver[State]) string {
	lines := strings.Split(strings.TrimRight(frameText(d.Frame()), "\n"), "\n")
	return lines[len(lines)-1]
}

// Work that goes on for a while shows in the status bar with how far it is,
// and its details in Settings; short work never does, and what showed stays
// long enough to be read.
func TestTheStatusBarSaysAServerWorks(t *testing.T) {
	t.Parallel()
	d, fake, _ := talkingServer(t)
	s := d.State()
	svc := s.servicesHere()[0]
	say := func(token, kind, title string, percent, works int) {
		t.Helper()
		if err := fake.Progress(t.Context(), token, kind, title, "crate core", percent); err != nil {
			t.Fatal(err)
		}
		waitFor(t, d, "the word of it", func(*State) bool {
			return len(svc.works) == works && (works == 0 || percent < 0 || svc.works[0].Percent == percent)
		})
	}
	for range 3 {
		say("a", "begin", "Loading", -1, 1)
		d.Advance(busyPatience / 2)
		if strings.Contains(statusLine(d), "Loading") {
			t.Fatalf("short work shows: %s", statusLine(d))
		}
		say("a", "end", "", -1, 0)
		d.Advance(busyPatience)
	}
	say("b", "begin", "Indexing", 10, 1)
	d.Advance(busyPatience)
	d.Settle()
	if line := statusLine(d); !strings.Contains(line, "Indexing 10%") {
		t.Fatalf("the status bar: %s", line)
	}
	say("b", "report", "", 40, 1)
	if line := statusLine(d); !strings.Contains(line, "Indexing 40%") {
		t.Errorf("the status bar: %s", line)
	}
	if got := svc.doing(); got != " Indexing 40% crate core" {
		t.Errorf("Settings says %q", got)
	}
	say("b", "end", "", -1, 0)
	if !svc.busy {
		t.Error("gone at once")
	}
	d.Advance(busyStays)
	d.Settle()
	if svc.busy || strings.Contains(statusLine(d), "Indexing") {
		t.Errorf("it stays: %s", statusLine(d))
	}
	say("c", "begin", "Indexing", -1, 1)
	d.Advance(busyPatience)
	fake.Crash()
	waitFor(t, d, "the server gone", func(*State) bool { return len(svc.works) == 0 && !svc.busy })
}

// An error is said once and stays in the log; a question waits with its
// answers, by mouse or as an alert, and ends with the server.
func TestAServersMessagesAndQuestions(t *testing.T) {
	t.Parallel()
	d, fake, _ := talkingServer(t)
	s := d.State()
	ctx, client := t.Context(), fake.Client()
	message := func(kind protocol.MessageType, text string) {
		t.Helper()
		if err := client.ShowMessage(ctx, &protocol.ShowMessageParams{Type: kind, Message: text}); err != nil {
			t.Fatal(err)
		}
	}
	message(protocol.MessageTypeInfo, "welcome")
	message(protocol.MessageTypeError, "go.mod is broken\nand more")
	waitFor(t, d, "the error", func(s *State) bool { return strings.Contains(s.notice, "go.mod is broken") })
	if strings.Contains(s.notice, "more") {
		t.Errorf("said %q", s.notice)
	}
	s.notice = ""
	message(protocol.MessageTypeError, "go.mod is broken\nand more")
	message(protocol.MessageTypeWarning, "another")
	waitFor(t, d, "the warning", func(s *State) bool { return strings.Contains(s.notice, "another") })

	ask := func(text string, actions ...string) <-chan string {
		answer := make(chan string, 1)
		var items []protocol.MessageActionItem
		for _, a := range actions {
			items = append(items, protocol.MessageActionItem{Title: a})
		}
		n := len(s.servicesHere()[0].questions)
		go func() {
			a, err := client.ShowMessageRequest(ctx, &protocol.ShowMessageRequestParams{Type: protocol.MessageTypeInfo, Message: text, Actions: items})
			switch {
			case err != nil:
				answer <- "error"
			case a == nil:
				answer <- ""
			default:
				answer <- a.Title
			}
		}()
		waitFor(t, d, "the question", func(*State) bool { return len(s.servicesHere()[0].questions) == n+1 })
		return answer
	}
	first := ask("Reload the workspace?", "Reload", "Later")
	second := ask("Which one?\nThere are several.", "One", "Two")
	if line := statusLine(d); !strings.Contains(line, "Reload the workspace?") || !strings.Contains(line, "Later") {
		t.Errorf("the status bar: %s", line)
	}
	clickTarget(t, d, idServerAnswer+"0")
	if got := <-first; got != "Reload" {
		t.Errorf("answered %q", got)
	}
	d.Send(flatte.MenuEvent{ID: mServerAnswer})
	if q := answerUndo(t, d, 1); !strings.Contains(q.Message, "several") || strings.Join(q.Buttons, " ") != "One Two Not Now" {
		t.Errorf("asked %+v", q)
	}
	if got := <-second; got != "Two" {
		t.Errorf("answered %q", got)
	}
	third := ask("Again?", "Yes")
	clickTarget(t, d, idServerNotNow)
	if got := <-third; got != "" {
		t.Errorf("dismissed with %q", got)
	}

	d.Send(flatte.MenuEvent{ID: mServerLog})
	waitFor(t, d, "the log", func(s *State) bool { return s.serverLog.page != nil && len(s.serverLog.page.lines) > 3 })
	frame := frameText(d.Frame())
	for _, want := range []string{"fake Log", "welcome", "error: go.mod is broken", "and more", "warning: another"} {
		if !strings.Contains(frame, want) {
			t.Errorf("the log lacks %q:\n%s", want, frame)
		}
	}
	if err := client.LogMessage(ctx, &protocol.LogMessageParams{Type: protocol.MessageTypeLog, Message: "one line more"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, d, "the log to go on", func(*State) bool { return strings.Contains(frameText(d.Frame()), "one line more") })
	d.Send(cmdKey('w'))
	d.Settle()
	if s.serverLog.svc != nil {
		t.Error("the log is still followed")
	}
}

// A file a server wants shown opens at its place, a web address in the
// browser, and anything else is refused. Its refreshes ask again.
func TestWhatAServerWantsShown(t *testing.T) {
	t.Parallel()
	opened := make(chan string, 1)
	d, fake, root := talkingServer(t, func(d *deps) {
		d.openURL = func(_ context.Context, u string) error { opened <- u; return nil }
	})
	client := fake.Client()
	show := func(u string, line uint32) bool {
		t.Helper()
		done := make(chan bool, 1)
		go func() {
			r, err := client.ShowDocument(t.Context(), &protocol.ShowDocumentParams{URI: uri.URI(u), Selection: &protocol.Range{Start: protocol.Position{Line: line}, End: protocol.Position{Line: line}}})
			done <- err == nil && r.Success
		}()
		var ok bool
		waitFor(t, d, "the answer", func(*State) bool {
			select {
			case ok = <-done:
				return true
			default:
				return false
			}
		})
		return ok
	}
	if !show("https://go.dev/doc", 0) || <-opened != "https://go.dev/doc" {
		t.Error("the web address was not opened")
	}
	if show("vscode://settings", 0) {
		t.Error("another program's address was")
	}
	if !show(uri.File(filepath.Join(root, "go.mod")).String(), 2) {
		t.Error("the file was not")
	}
	waitFor(t, d, "the file", func(s *State) bool { return s.currentFile().path == "go.mod" && s.currentFile().ready() })
	if at := d.State().currentFile().doc.Cursor(); at.Line != 2 {
		t.Errorf("at %+v", at)
	}

	openAll(t, d, "main.go")
	d.Advance(tokensDelay)
	waitFor(t, d, "the colors", func(s *State) bool { return !s.currentFile().tokens.pending && len(s.currentFile().tokens.covered) > 0 })
	n := len(fake.Messages("textDocument/semanticTokens/range"))
	if err := client.SemanticTokensRefresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, d, "the refresh", func(s *State) bool { return len(s.currentFile().tokens.covered) == 0 })
	d.Advance(tokensDelay)
	d.Settle()
	fake.WaitFor(t, "textDocument/semanticTokens/range", n+1)
}

// The rename field starts with what the server says, keeps what was typed,
// and says why a name cannot be renamed before anything is.
func TestRenamePreparedByTheServer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		answer      protocol.PrepareRenameResult
		err         error
		typed       string
		field, hint string
	}{
		"placeholder": {answer: &protocol.PrepareRenamePlaceholder{Range: protocol.Range{Start: protocol.Position{Line: 1, Character: 6}, End: protocol.Position{Line: 1, Character: 14}}, Placeholder: "salute"}, field: "salute", hint: "Renames salute everywhere it is used"},
		"typed":       {answer: &protocol.PrepareRenamePlaceholder{Range: protocol.Range{Start: protocol.Position{Line: 1, Character: 6}, End: protocol.Position{Line: 1, Character: 14}}, Placeholder: "salute"}, typed: "x", field: "x", hint: "Renames salute everywhere it is used"},
		"range":       {answer: &protocol.Range{Start: protocol.Position{Line: 3, Character: 5}, End: protocol.Position{Line: 3, Character: 10}}, field: "greet", hint: "Renames greet everywhere it is used"},
		"refused":     {err: errors.New("can't rename a built-in"), field: "Greeting", hint: "Can't rename a built-in"},
		"nothing":     {field: "Greeting", hint: "There is nothing to rename here"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := lsptest.New()
			fake.Renames = true
			hold := make(chan struct{})
			fake.PrepareRename = func(context.Context, *protocol.PrepareRenameParams) (protocol.PrepareRenameResult, error) {
				<-hold
				return c.answer, c.err
			}
			d := launch(t, languageFixture(t), withLanguageServer(fake))
			d.Resize(120, 30)
			f := openMain(t, d)
			waitFor(t, d, "the server", func(*State) bool { return f.diagnostics.answered })
			s := d.State()
			s.focus.Select(int(PaneEditor))
			s.currentFile().doc.SetCursor(at(1, 8), false)
			go func() { time.Sleep(20 * time.Millisecond); close(hold) }()
			s.openRename(firstFx(s))
			if !s.prompt.open || s.prompt.query.Value != "Greeting" {
				t.Fatalf("the field waits: %+v", s.prompt)
			}
			if c.typed != "" {
				typeText(d, c.typed)
			}
			waitFor(t, d, "the server's word", func(s *State) bool { return s.promptHint() == c.hint })
			if s.prompt.query.Value != c.field {
				t.Errorf("the field has %q, want %q", s.prompt.query.Value, c.field)
			}
			if s.prompt.refused != "" {
				d.Send(key(flatte.KeyEnter))
				d.Settle()
				if s.notice != "Nothing renamed: "+c.hint || len(fake.Messages("textDocument/rename")) != 0 {
					t.Errorf("said %q", s.notice)
				}
			}
		})
	}
}
