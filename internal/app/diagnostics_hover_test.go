package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

func TestDiagnosticPopoverWaitsAndShowsLineProblems(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Diagnostics = func(string, int32) []protocol.Diagnostic {
		return []protocol.Diagnostic{
			{Range: appRange(2, 6, 2, 14), Severity: protocol.DiagnosticSeverityError, Message: protocol.String("undefined: Greeting; " + strings.Repeat("diagnostic detail ", 12)), Source: protocol.NewOptional("gopls"), Code: protocol.String("E1101")},
			{Range: appRange(2, 6, 2, 6), Severity: protocol.DiagnosticSeverityWarning, Message: protocol.String("possible typo"), Source: protocol.NewOptional("lint"), Code: protocol.Integer(17)},
		}
	}
	d := launch(t, navigationFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "both diagnostics", func(s *State) bool { return len(f.diagnostics.items) == 2 })
	if got := f.diagnostics.items[0]; got.source != "gopls" || got.code != "E1101" {
		t.Fatalf("diagnostic metadata = %+v", got)
	}
	s := d.State()
	body := s.editorBody
	_, y, ok := s.paneView(s.pane).cellOf(buffer.Pos{Line: 2, Col: 6})
	if !ok {
		t.Fatal("diagnostic line is not visible")
	}
	markX := body.X + s.gutterCols(f.doc.Lines()) - 2
	d.Send(flatte.MouseEvent{X: markX, Y: body.Y + y, Target: idEditorBody, TargetRect: body, Button: flatte.MouseNone, Action: flatte.MouseMotion})
	if s.diagnosticHover.popup {
		t.Fatal("popover appeared before the hover delay")
	}
	d.Advance(diagnosticHoverDelay - time.Millisecond)
	d.Settle()
	if s.diagnosticHover.popup {
		t.Fatal("popover appeared before 500 ms")
	}
	d.Advance(time.Millisecond)
	d.Settle()
	if !s.diagnosticHover.popup {
		t.Fatal("popover did not appear after a rested gutter hover")
	}
	frame := frameText(d.Frame())
	for _, want := range []string{"error", "warning", "gopls", "E1101", "lint", "17", "undefined: Greeting", "possible typo"} {
		if !strings.Contains(frame, want) {
			t.Errorf("popover missing %q:\n%s", want, frame)
		}
	}
	if got := strings.Count(frame, "diagnostic detail"); got < 2 {
		t.Fatalf("long diagnostic was not wrapped across rows (%d occurrences):\n%s", got, frame)
	}
}

func TestDiagnosticPopoverHidesOnLeaveTypingAndScroll(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Diagnostics = func(string, int32) []protocol.Diagnostic {
		return []protocol.Diagnostic{{Range: appRange(2, 6, 2, 14), Severity: protocol.DiagnosticSeverityError, Message: protocol.String("problem")}}
	}
	d := launch(t, navigationFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the diagnostic", func(s *State) bool { return len(f.diagnostics.items) == 1 })
	s := d.State()
	body := s.editorBody
	x, y, ok := s.paneView(s.pane).cellOf(buffer.Pos{Line: 2, Col: 6})
	if !ok {
		t.Fatal("diagnostic line is not visible")
	}
	move := func(px, py int) {
		d.Send(flatte.MouseEvent{X: px, Y: py, Target: idEditorBody, TargetRect: body, Button: flatte.MouseNone, Action: flatte.MouseMotion})
	}
	hover := func() {
		move(body.X+x, body.Y+y)
		d.Advance(diagnosticHoverDelay)
		d.Settle()
		if !s.diagnosticHover.popup {
			t.Fatal("diagnostic popover did not open")
		}
	}
	hover()
	move(body.X+body.W-1, body.Y+body.H-1)
	if s.diagnosticHover.popup {
		t.Fatal("popover stayed open after the pointer left the diagnostic")
	}
	hover()
	typeText(d, "x")
	if s.diagnosticHover.popup {
		t.Fatal("popover stayed open while typing")
	}
	// The edit invalidates this exact range, so refresh the view and hover
	// the remaining server diagnostic before checking the scroll path.
	waitFor(t, d, "the changed diagnostic", func(s *State) bool { return len(f.diagnostics.items) == 1 && f.diagnostics.version == f.lspVersion })
	d.Advance(diagnosticHoverDelay) // what is typed is looked for, and nothing shows over a list of suggestions
	waitFor(t, d, "no suggestions", func(s *State) bool { return !s.completion.open })
	if x, y, ok = s.paneView(s.pane).cellOf(buffer.Pos{Line: 2, Col: 6}); !ok {
		t.Fatal("diagnostic line moved out of view")
	}
	hover()
	d.Send(flatte.MouseEvent{X: body.X + x, Y: body.Y + y, Target: idEditorBody, TargetRect: body, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	if s.diagnosticHover.popup {
		t.Fatal("popover stayed open while scrolling")
	}
}

// Problems that do not fit the space beside their line scroll inside the
// popover, which the wheel over it scrolls (the editor stays put).
func TestDiagnosticPopoverScrollsWhatDoesNotFit(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Diagnostics = func(string, int32) []protocol.Diagnostic {
		var out []protocol.Diagnostic
		for i := range 12 {
			out = append(out, protocol.Diagnostic{Range: appRange(2, 6, 2, 14), Severity: protocol.DiagnosticSeverityError,
				Message: protocol.String(fmt.Sprintf("problem %d: ", i) + strings.Repeat("detail ", 20))})
		}
		return out
	}
	d := launch(t, navigationFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the diagnostics", func(s *State) bool { return len(f.diagnostics.items) == 12 })
	s := d.State()
	body := s.editorBody
	x, y, ok := s.paneView(s.pane).cellOf(buffer.Pos{Line: 2, Col: 6})
	if !ok {
		t.Fatal("diagnostic line is not visible")
	}
	d.Send(flatte.MouseEvent{X: body.X + x, Y: body.Y + y, Target: idEditorBody, TargetRect: body, Button: flatte.MouseNone, Action: flatte.MouseMotion})
	d.Advance(diagnosticHoverDelay)
	d.Settle()
	if !s.diagnosticHover.popup {
		t.Fatal("diagnostic popover did not open")
	}
	d.Frame()
	d.Settle()
	panel := s.rects[idDiagnosticPanel]
	if panel.H == 0 || panel.Y < body.Y || panel.Y+panel.H > body.Y+body.H {
		t.Fatalf("the popover %+v is not within the editor %+v:\n%s", panel, body, frameText(d.Frame()))
	}
	scroll := s.currentFile().scroll
	wheelOver(t, d, idDiagnosticScroll, flatte.MouseWheelDown)
	if !s.diagnosticHover.popup || s.diagnosticHover.scroll.at != wheelLines || s.currentFile().scroll != scroll {
		t.Fatalf("after the wheel: open %v, at %v, editor scroll %d (was %d)", s.diagnosticHover.popup, s.diagnosticHover.scroll.at, s.currentFile().scroll, scroll)
	}
	if !strings.Contains(frameText(d.Frame()), "problem 1:") {
		t.Fatalf("the scrolled popover:\n%s", frameText(d.Frame()))
	}
}

// Problems that fit are shown whole: the popover's scroll is as tall as
// they are, with no blank rows under them.
func TestDiagnosticPopoverFitsItsProblems(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Diagnostics = func(string, int32) []protocol.Diagnostic {
		return []protocol.Diagnostic{
			{Range: appRange(2, 6, 2, 14), Severity: protocol.DiagnosticSeverityError, Message: protocol.String("first problem")},
			{Range: appRange(2, 6, 2, 14), Severity: protocol.DiagnosticSeverityWarning, Message: protocol.String("second problem")},
		}
	}
	d := launch(t, navigationFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the diagnostics", func(s *State) bool { return len(f.diagnostics.items) == 2 })
	s := d.State()
	body := s.editorBody
	x, y, ok := s.paneView(s.pane).cellOf(buffer.Pos{Line: 2, Col: 6})
	if !ok {
		t.Fatal("diagnostic line is not visible")
	}
	d.Send(flatte.MouseEvent{X: body.X + x, Y: body.Y + y, Target: idEditorBody, TargetRect: body, Button: flatte.MouseNone, Action: flatte.MouseMotion})
	d.Advance(diagnosticHoverDelay)
	d.Settle()
	d.Frame()
	d.Settle()
	scroll, content := s.rects[idDiagnosticScroll], s.rects[idDiagnosticContent]
	if scroll.H == 0 || scroll.H != content.H {
		t.Fatalf("scroll %+v, content %+v:\n%s", scroll, content, frameText(d.Frame()))
	}
}

// A server says the same again whenever another file changes, an agent's
// edits say: the popover, or the wait for it, goes only with its problem.
func TestDiagnosticPopoverStaysWhenToldTheSame(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	problem := protocol.Diagnostic{Range: appRange(2, 6, 2, 14), Severity: protocol.DiagnosticSeverityError, Message: protocol.String("problem")}
	fake.Diagnostics = func(string, int32) []protocol.Diagnostic { return []protocol.Diagnostic{problem} }
	d := launch(t, navigationFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the diagnostic", func(*State) bool { return len(f.diagnostics.items) == 1 })
	s := d.State()
	said := []lsp.Diagnostic{f.diagnostics.items[0].src}
	again := func(items []lsp.Diagnostic) {
		f.diagnostics.setFrom("", items, f.doc.Text(), f.lspVersion)
		s.recheckDiagnosticHover(f)
	}
	x, y, ok := s.paneView(s.pane).cellOf(buffer.Pos{Line: 2, Col: 6})
	if !ok {
		t.Fatal("diagnostic line is not visible")
	}
	body := s.editorBody
	d.Send(flatte.MouseEvent{X: body.X + x, Y: body.Y + y, Target: idEditorBody, TargetRect: body, Button: flatte.MouseNone, Action: flatte.MouseMotion})
	again(said) // while it waits
	d.Advance(diagnosticHoverDelay)
	d.Settle()
	if !s.diagnosticHover.popup {
		t.Fatal("the same problem told again kept the popover from opening")
	}
	again(said)
	if !s.diagnosticHover.popup {
		t.Fatal("the same problem told again closed the popover")
	}
	again(nil)
	if s.diagnosticHover.popup {
		t.Fatal("the popover outlived its problem")
	}
}

// Resting on a name shows its type and documentation under its problems,
// beside the word and never over it, until the pointer leaves it; not while
// something else is open there, nor with the setting off.
func TestHoverShowsTheNamesDocumentation(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Hovers = true
	fake.Hover = func(_ context.Context, p *protocol.HoverParams) (*protocol.Hover, error) {
		if p.Position.Line != 2 || p.Position.Character != 6 {
			return nil, nil //nolint:nilnil // nothing there
		}
		return &protocol.Hover{Contents: &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: "```go\nconst Greeting string\n```\nSaid first."}}, nil
	}
	problems := []protocol.Diagnostic(nil)
	fake.Diagnostics = func(string, int32) []protocol.Diagnostic { return problems }
	d := launch(t, navigationFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(*State) bool { return f.diagnostics.answered })
	s := d.State()
	body := s.editorBody
	x, y, ok := s.paneView(s.pane).cellOf(buffer.Pos{Line: 2, Col: 6})
	if !ok {
		t.Fatal("the name is not in view")
	}
	move := func(dx, dy int) {
		d.Send(flatte.MouseEvent{X: body.X + x + dx, Y: body.Y + y + dy, Target: idEditorBody, TargetRect: body, Button: flatte.MouseNone, Action: flatte.MouseMotion})
	}
	shown := func() bool { return frameLayout(d).Rects[idDiagnosticPanel].H > 0 }
	rest := func() {
		d.Advance(diagnosticHoverDelay)
		d.Settle()
		for range 20 { // the answer comes from another goroutine
			time.Sleep(5 * time.Millisecond)
			d.Settle()
		}
	}

	move(2, 0)
	d.Advance(diagnosticHoverDelay - time.Millisecond)
	d.Settle()
	if fake.Messages("textDocument/hover") != nil {
		t.Fatal("asked before the pointer rested")
	}
	d.Advance(time.Millisecond)
	waitFor(t, d, "the documentation", func(*State) bool { return shown() })
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "const Greeting string") || !strings.Contains(frame, "Said first.") {
		t.Fatalf("the hover:\n%s", frame)
	}
	if panel := frameLayout(d).Rects[idDiagnosticPanel]; panel.Y <= body.Y+y && panel.Y+panel.H > body.Y+y {
		t.Fatalf("the hover %+v covers the word's row %d", panel, body.Y+y)
	}
	move(4, 0)
	if !shown() {
		t.Fatal("it went while the pointer was on the name")
	}
	move(-3, 0) // the space before the name
	if shown() {
		t.Fatal("it stayed when the pointer left the name")
	}
	move(-4, 0) // "const": nothing is known of it
	rest()
	if shown() {
		t.Fatal("a hover with nothing in it")
	}

	d.Send(flatte.MouseEvent{X: body.X + x, Y: body.Y + y, Target: idEditorBody, TargetRect: body, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	rest()
	if shown() {
		t.Fatal("it showed while dragging")
	}
	move(1, 0)
	s.docInfo = docInfo{kind: docDocumentation, open: true, pending: true, pane: s.pane, path: f.path, caret: s.currentFile().doc.Cursor()}
	rest()
	if shown() {
		t.Fatal("it showed beside Quick Documentation")
	}
	d.Send(key(flatte.KeyEscape))

	f.diagnostics.set([]lsp.Diagnostic{{Range: lsp.Range{Start: lsp.Position{Line: 2, Character: 6}, End: lsp.Position{Line: 2, Character: 14}}, Severity: lsp.SeverityError, Message: "a problem"}}, f.doc.Text(), f.lspVersion)
	move(2, 0)
	rest()
	frame = frameText(d.Frame())
	if at := strings.Index(frame, "a problem"); at < 0 || strings.Index(frame, "Said first.") < at {
		t.Fatalf("the problem is not above the documentation:\n%s", frame)
	}
	s.settings.cfg.Editor.NoHoverDocs = true
	move(-3, 0)
	move(2, 0)
	rest()
	if frame = frameText(d.Frame()); strings.Contains(frame, "Said first.") || !strings.Contains(frame, "a problem") {
		t.Fatalf("with the setting off:\n%s", frame)
	}
}
