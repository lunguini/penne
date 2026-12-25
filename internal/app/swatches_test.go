package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

const styled = ".a {\n  color: #336699;\n  margin: 0;\n}\n"

// styleServer finds #336699 where the document has it and writes it as an
// rgb() too.
func styleServer() *lsptest.Server {
	fake := lsptest.New()
	fake.Diagnostics = func(string, int32) []protocol.Diagnostic { return nil }
	blue := protocol.Color{Red: 0.2, Green: 0.4, Blue: 0.6, Alpha: 1}
	fake.Colors = func(context.Context, *protocol.DocumentColorParams) ([]protocol.ColorInformation, error) {
		opened, changes := fake.Messages("textDocument/didOpen"), len(fake.Messages("textDocument/didChange"))
		if len(opened) == 0 {
			return nil, nil
		}
		line := uint32(1)
		if changes == 1 { // a line above it (TestSwatches)
			line = 2
		}
		return []protocol.ColorInformation{{Range: appRange(line, 9, line, 16), Color: blue}}, nil
	}
	fake.ColorNotations = func(_ context.Context, params *protocol.ColorPresentationParams) ([]protocol.ColorPresentation, error) {
		if params.Color != blue {
			return nil, nil
		}
		return []protocol.ColorPresentation{{Label: "#336699"}, {Label: "rgb(51, 102, 153)", TextEdit: protocol.TextEdit{Range: params.Range, NewText: "rgb(51, 102, 153)"}}}, nil
	}
	return fake
}

func styleFile(t *testing.T, fake *lsptest.Server, trueColor bool) (*flatest.Driver[State], *paneFileView) {
	t.Helper()
	d := launch(t, restoreRoot(t, map[string]string{"a.css": styled}), withLanguageServer(fake, "css"), func(d *deps) { d.trueColor = func() bool { return trueColor } })
	openAll(t, d, "a.css")
	waitFor(t, d, "the server", func(s *State) bool { return s.offersFor(s.currentFile().openFile).Colors })
	return d, d.State().currentFile()
}

// A color has a swatch before it that is no part of the text and moves with
// it; a click on it lists the other notations, and choosing one writes it, as
// one undo step. Show Quick Fixes on the color has them too.
func TestSwatches(t *testing.T) {
	t.Parallel()
	d, f := styleFile(t, styleServer(), true)
	d.Send(key(flatte.KeyDown))
	d.Advance(extrasDelay + 1)
	waitFor(t, d, "the swatch", func(*State) bool { return strings.Contains(frameText(d.Frame()), "color: ■ #336699;") })
	if got := f.doc.Line(1); got != "  color: #336699;" {
		t.Fatalf("the text is %q", got)
	}
	at := buffer.Pos{Line: 1, Col: 9}
	press := flatte.MouseEvent{Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1}
	d.Send(overCode(t, d, at, press))
	d.Settle()
	waitFor(t, d, "the notations", func(s *State) bool { return s.quickFix.open && len(s.quickFix.actions) == 1 })
	if frame := frameText(d.Frame()); !strings.Contains(frame, "rgb(51, 102, 153)") {
		t.Fatalf("no list:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	if got := f.doc.Line(1); got != "  color: rgb(51, 102, 153);" {
		t.Fatalf("written %q", got)
	}
	d.Send(cmdKey('z'))
	if got := f.doc.Line(1); got != "  color: #336699;" {
		t.Fatalf("undone %q", got)
	}
}

func TestSwatchesFollowTheText(t *testing.T) {
	t.Parallel()
	d, f := styleFile(t, styleServer(), true)
	d.Send(key(flatte.KeyDown))
	d.Advance(extrasDelay + 1)
	waitFor(t, d, "the swatch", func(*State) bool { return strings.Contains(frameText(d.Frame()), "■ #336699") })
	f.doc.SetCursor(buffer.Pos{}, false)
	d.Send(key(flatte.KeyEnter))
	if frame := frameText(d.Frame()); !strings.Contains(frame, "■ #336699") {
		t.Fatalf("the swatch left with a line above it:\n%s", frame)
	}
	d.Advance(extrasDelay + 1)
	waitFor(t, d, "another answer", func(*State) bool { return f.extras.asked == f.lspVersion })
	f.doc.SetCursor(buffer.Pos{Line: 2, Col: 12}, false)
	d.Send(flatte.MenuEvent{ID: mQuickFix})
	waitFor(t, d, "the notation among the fixes", func(s *State) bool {
		return slices.ContainsFunc(s.quickFix.actions, func(a fixAction) bool { return a.title == "rgb(51, 102, 153)" })
	})
	// The first character of the color is text: a click on it places the caret.
	d.Send(key(flatte.KeyEscape))
	m := overCode(t, d, buffer.Pos{Line: 2, Col: 10}, flatte.MouseEvent{Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1})
	m.X--
	d.Send(m)
	d.Settle()
	if s := d.State(); s.quickFix.open || f.doc.Cursor() != (buffer.Pos{Line: 2, Col: 9}) {
		t.Fatalf("a click on the text: list %v, caret %+v", s.quickFix.open, f.doc.Cursor())
	}
}

// Without true color, or with the setting off, there are none, and nobody is
// asked.
func TestNoSwatches(t *testing.T) {
	t.Parallel()
	fake := styleServer()
	d, _ := styleFile(t, fake, false)
	d.Send(key(flatte.KeyDown))
	d.Advance(extrasDelay + 1)
	d.Settle()
	d.State().deps.trueColor, d.State().settings.cfg.Editor.NoSwatches = func() bool { return true }, true
	d.Send(key(flatte.KeyDown))
	d.Advance(extrasDelay + 1)
	d.Settle()
	if n := len(fake.Messages(protocol.MethodTextDocumentDocumentColor)); n != 0 || strings.Contains(frameText(d.Frame()), "■") {
		t.Fatalf("asked %d times:\n%s", n, frameText(d.Frame()))
	}
}
