package app

import (
	"context"
	"strings"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// ⌘P shows the signature of the call the caret is in, its active
// parameter set off, until the next key; F1 the documentation under the
// caret; the chord again, or a caret that moves, closes them.
func TestParameterInfoAndQuickDocumentation(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.SignatureHelps, fake.Hovers = true, true
	fake.SignatureHelp = func(context.Context, *protocol.SignatureHelpParams) (*protocol.SignatureHelp, error) {
		active, parameter := uint32(0), uint32(0)
		help := &protocol.SignatureHelp{
			Signatures: []protocol.SignatureInformation{
				{Label: "func greet(name string) string", Documentation: &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: "greets"},
					Parameters: []protocol.ParameterInformation{{Label: protocol.ParameterInformationLabelTuple{11, 15}}}},
			},
			ActiveParameter: protocol.NewNullable(parameter),
		}
		help.ActiveSignature = &active
		return help, nil
	}
	fake.Hover = func(context.Context, *protocol.HoverParams) (*protocol.Hover, error) {
		return &protocol.Hover{Contents: &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: "Greeting says hello.\n\n\nUse it anywhere.\n"}}, nil
	}
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij" // ⌘P there
	s.resolveKeys()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: len("\treturn Greeting")}, false)
	d.Send(cmdKey('p'))
	waitFor(t, d, "the signature", func(s *State) bool { return s.docInfo.open && !s.docInfo.pending })
	if len(s.docInfoView(120, false)) == 0 || s.docInfo.path != "main.go" {
		t.Fatalf("no panel: %+v", s.docInfo)
	}
	panel := frameLayout(d).Rects[idInfo]
	if panel.W == 0 || panel.H == 0 {
		t.Fatalf("the panel has no area:\n%s", frameText(d.Frame()))
	}
	// The signature is drawn; its parameter is a run of its own, in the accent.
	label, ok := signatureLine(s.docInfo.help.Signatures[0], 0).(layout.Label)
	if !ok || len(label.Runs) != 3 || label.Runs[0].Text != "func greet(" || label.Runs[1].Text != "name" || label.Runs[2].Text != " string) string" {
		t.Fatalf("signature runs: %+v", label.Runs)
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "func greet(name string) string") || !strings.Contains(frame, "greets") {
		t.Fatalf("the panel does not show the signature and its documentation:\n%s", frame)
	}
	if fake.Messages("textDocument/signatureHelp") == nil {
		t.Fatal("no signature asked")
	}
	// Any key closes it; the chord again would too.
	d.Send(key(flatte.KeyLeft))
	d.Settle()
	if s.docInfo.open {
		t.Fatal("a key left the signature shown")
	}
	d.Send(cmdKey('p'))
	waitFor(t, d, "the signature again", func(s *State) bool { return s.docInfo.open && !s.docInfo.pending })
	d.Send(cmdKey('p'))
	d.Settle()
	if s.docInfo.open {
		t.Fatal("⌘P again did not close it")
	}
	// The caret moving while the answer is on its way drops it.
	d.Send(cmdKey('p'))
	d.Send(key(flatte.KeyRight))
	d.Settle()
	if s.docInfo.open {
		t.Fatal("the signature landed after the caret moved")
	}
	// F1: the documentation, its blank runs one, until a key.
	d.Send(key(flatte.KeyF1))
	waitFor(t, d, "the documentation", func(s *State) bool { return s.docInfo.open && !s.docInfo.pending && s.docInfo.kind == docDocumentation })
	if strings.Join(s.docInfo.text, "\n") != "Greeting says hello.\n\nUse it anywhere." {
		t.Fatalf("documentation lines: %q", s.docInfo.text)
	}
	if !s.is(key(flatte.KeyF1), mQuickDoc) || !s.canEditMenu(mQuickDoc) {
		t.Fatal("F1 is not Quick Documentation, or the item is off with a server")
	}
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	if s.docInfo.open {
		t.Fatal("Escape left the documentation shown")
	}
}
