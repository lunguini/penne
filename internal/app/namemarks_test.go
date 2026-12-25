package app

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

const namedSource = "package main\n\nfunc main() {\n\ttotal := 1\n\ttotal = total + 2\n\tprintln(total)\n\tother := 3\n\t_ = other\n}\n"

// naming is a server that marks total where namedSource has it, counting
// what it is asked.
func naming() (*lsptest.Server, *atomic.Int32) {
	fake := lsptest.New()
	fake.Diagnostics = func(string, int32) []protocol.Diagnostic { return nil }
	var asked atomic.Int32
	fake.Highlights = func(_ context.Context, params *protocol.DocumentHighlightParams) ([]protocol.DocumentHighlight, error) {
		asked.Add(1)
		if params.Position.Line < 3 || params.Position.Line > 5 {
			return nil, nil
		}
		return []protocol.DocumentHighlight{
			{Range: appRange(5, 9, 5, 14), Kind: protocol.DocumentHighlightKindRead},
			{Range: appRange(3, 1, 3, 6), Kind: protocol.DocumentHighlightKindWrite},
			{Range: appRange(4, 1, 4, 6), Kind: protocol.DocumentHighlightKindWrite},
			{Range: appRange(4, 9, 4, 14), Kind: protocol.DocumentHighlightKindText},
			{Range: appRange(3, 0, 5, 0)}, // of several lines: no name
		}, nil
	}
	return fake, &asked
}

func namedMain(t *testing.T, fake *lsptest.Server, preset string) (*flatest.Driver[State], *paneFileView) {
	t.Helper()
	d := launch(t, restoreRoot(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.26.0\n", "main.go": namedSource}), withLanguageServer(fake))
	s := d.State()
	s.settings.cfg.Keymap.Preset = preset
	s.resolveKeys()
	openMain(t, d)
	waitFor(t, d, "the server", func(s *State) bool { return s.servingService(s.currentFile().openFile).offers().Highlights })
	return d, s.currentFile()
}

// restOn puts the caret at p by the keyboard's way in and lets it rest.
func restOn(d *flatest.Driver[State], p buffer.Pos) {
	d.State().currentFile().doc.SetCursor(p, false)
	d.Send(key(flatte.KeyLeft)) // an event, as any move is
	d.Send(key(flatte.KeyRight))
	d.Advance(nameMarksDelay + 1)
	d.Settle()
}

func markedNames(d *flatest.Driver[State]) []namePlace {
	v := d.State().paneView(d.State().pane)
	out := map[int]lineSel{}
	v.markNames(0, v.file.doc.Lines(), out)
	var all []namePlace
	for i := range v.file.doc.Lines() {
		all = append(all, out[i].names...)
	}
	return all
}

// The name the caret rests on is marked where it is used, its writes told
// apart; stepping goes round its uses without asking again; off the name,
// after an edit or with the setting off there is no mark.
func TestNameAtCaretIsMarked(t *testing.T) {
	t.Parallel()
	fake, asked := naming()
	d, f := namedMain(t, fake, "intellij")
	want := []namePlace{{3, 1, 6, true}, {4, 1, 6, true}, {4, 9, 14, false}, {5, 9, 14, false}}
	restOn(d, buffer.Pos{Line: 4, Col: 11})
	waitFor(t, d, "the marks", func(*State) bool { return slices.Equal(markedNames(d), want) })
	before := asked.Load()
	down, up := flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModCtrl | flatte.ModAlt}, flatte.KeyEvent{Key: flatte.KeyUp, Mod: flatte.ModCtrl | flatte.ModAlt}
	for i, step := range []struct {
		k  flatte.KeyEvent
		at buffer.Pos
	}{{down, buffer.Pos{Line: 5, Col: 9}}, {down, buffer.Pos{Line: 3, Col: 1}}, {up, buffer.Pos{Line: 5, Col: 9}}, {up, buffer.Pos{Line: 4, Col: 9}}} {
		d.Send(step.k)
		d.Advance(nameMarksDelay + 1)
		if got := f.doc.Cursor(); got != step.at || !slices.Equal(markedNames(d), want) {
			t.Fatalf("step %d: the caret is at %+v, marks %v", i, got, markedNames(d))
		}
	}
	if asked.Load() != before {
		t.Fatalf("asked %d times more on its own places", asked.Load()-before)
	}
	typeText(d, "s")
	if got := markedNames(d); got != nil {
		t.Fatalf("marked after an edit: %v", got)
	}
	d.Send(cmdKey('z'))
	restOn(d, buffer.Pos{Line: 3, Col: 2})
	waitFor(t, d, "the marks again", func(*State) bool { return slices.Equal(markedNames(d), want) })
	d.Send(key(flatte.KeyHome))
	d.Send(key(flatte.KeyHome)) // the line's start, off the name
	if f.doc.Cursor().Col == 0 {
		if got := markedNames(d); got != nil {
			t.Fatalf("marked off the name: %v", got)
		}
	}
	restOn(d, buffer.Pos{Line: 3, Col: 2})
	waitFor(t, d, "the marks once more", func(*State) bool { return slices.Equal(markedNames(d), want) })
	d.State().settings.cfg.Editor.NoNameMarks = true
	d.Send(key(flatte.KeyRight))
	if got := markedNames(d); got != nil {
		t.Fatalf("marked with the setting off: %v", got)
	}
}

// Stepping before the marks are there asks and then steps, by VS Code's F7;
// a name used once says so.
func TestNextUsageAsksFirst(t *testing.T) {
	t.Parallel()
	fake, _ := naming()
	d, f := namedMain(t, fake, "vscode")
	f.doc.SetCursor(buffer.Pos{Line: 3, Col: 3}, false)
	d.Send(key(flatte.KeyF7))
	waitFor(t, d, "the next usage", func(*State) bool { return f.doc.Cursor() == (buffer.Pos{Line: 4, Col: 1}) })
	d.Send(flatte.KeyEvent{Key: flatte.KeyF7, Mod: flatte.ModShift})
	if got := f.doc.Cursor(); got != (buffer.Pos{Line: 3, Col: 1}) {
		t.Fatalf("⇧F7 went to %+v", got)
	}
	restOn(d, buffer.Pos{Line: 6, Col: 3})
	d.Settle()
	d.Send(key(flatte.KeyF7))
	waitFor(t, d, "word of no other", func(s *State) bool { return s.notice == "No other usage in this file" })
}

// An answer that comes after the caret has gone on, or the text has changed,
// marks nothing, and a server that fails or stops leaves the editor as it is.
func TestLateNameMarks(t *testing.T) {
	t.Parallel()
	fake, _ := naming()
	answer := fake.Highlights
	hold, asked := make(chan struct{}), make(chan struct{}, 8)
	fake.Highlights = func(ctx context.Context, params *protocol.DocumentHighlightParams) ([]protocol.DocumentHighlight, error) {
		asked <- struct{}{}
		select {
		case <-hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return answer(ctx, params)
	}
	d, f := namedMain(t, fake, "")
	f.doc.SetCursor(buffer.Pos{Line: 3, Col: 3}, false)
	d.Send(key(flatte.KeyRight))
	s := d.State()
	if !s.names.wait.waiting() {
		t.Fatal("nothing waits to be asked")
	}
	f.doc.SetCursor(buffer.Pos{Line: 1, Col: 0}, false)
	d.Send(key(flatte.KeyDown))
	if s.names.wait.waiting() && strings.Contains(s.names.wait.key, ":3:") {
		t.Fatal("the name left behind is still to be asked for")
	}
	close(hold)
	d.Advance(nameMarksDelay + 1)
	if got := markedNames(d); got != nil {
		t.Fatalf("marked %v", got)
	}
	fake.Crash()
	typeText(d, "x")
	if f.doc.Line(2) == "func main() {" {
		t.Fatal("typing stopped with the server")
	}
}

// With no server, or one that marks no names, the commands say why and
// ⌃⌥↓ stays the caret's.
func TestNoNameMarks(t *testing.T) {
	t.Parallel()
	d, f := func() (*flatest.Driver[State], *paneFileView) {
		d := launch(t, restoreRoot(t, map[string]string{"main.go": namedSource}))
		d.State().settings.cfg.Keymap.Preset = "intellij"
		d.State().resolveKeys()
		openMain(t, d)
		return d, d.State().currentFile()
	}()
	restOn(d, buffer.Pos{Line: 4, Col: 11})
	if got := markedNames(d); got != nil {
		t.Fatalf("marked without a server: %v", got)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModCtrl | flatte.ModAlt})
	if d.State().notice != "" || !f.doc.Multi() {
		t.Fatalf("⌃⌥↓ added no caret: %q", d.State().notice)
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.MenuEvent{ID: mNextUse})
	if got := d.State().notice; !strings.Contains(got, "needs a language server") {
		t.Fatalf("notice %q", got)
	}
}

// The real gopls: a parameter, its writes and reads, and not its namesake
// in the next function.
func TestNameMarksGopls(t *testing.T) {
	t.Parallel()
	d, _ := goplsMain(t, "package main\n\nfunc a(n| int) int {\n\tn = n + 1\n\treturn n\n}\n\nfunc b(n int) int { return n }\n\nfunc main() { println(a(1), b(2)) }\n")
	want := []namePlace{{2, 7, 8, false}, {3, 1, 2, true}, {3, 5, 6, false}, {4, 8, 9, false}}
	d.Send(key(flatte.KeyRight))
	d.Send(key(flatte.KeyLeft))
	d.Advance(nameMarksDelay + 1)
	waitFor(t, d, "gopls's marks", func(*State) bool { return markedNames(d) != nil })
	if got := markedNames(d); !slices.Equal(got, want) {
		t.Fatalf("marked %v, want %v", got, want)
	}
}
