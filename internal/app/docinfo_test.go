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
		return &protocol.Hover{Contents: &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: "**Greeting** says hello.\n\n\nUse it `anywhere`.\n"}}, nil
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
	if len(s.docInfoView(false)) == 0 || s.docInfo.path != "main.go" {
		t.Fatalf("no panel: %+v", s.docInfo)
	}
	rects := frameLayout(d).Rects
	panel, body := rects[idInfo], rects[s.paneLayoutID(s.pane, idEditorBody)]
	if panel.W == 0 || panel.H == 0 {
		t.Fatalf("the panel has no area:\n%s", frameText(d.Frame()))
	}
	// As wide as the signature, inside the code view.
	if panel.X < body.X || panel.X+panel.W > body.X+body.W || panel.W > len("func greet(name string) string")+6 {
		t.Fatalf("the panel %+v is not fitted to its signature inside the code view %+v", panel, body)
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
	// F1: the documentation, its Markdown drawn (no markers shown), until a key.
	d.Send(key(flatte.KeyF1))
	waitFor(t, d, "the documentation", func(s *State) bool { return s.docInfo.open && !s.docInfo.pending && s.docInfo.kind == docDocumentation })
	if blocks := s.docInfo.docs[0].doc.Blocks; len(blocks) != 2 {
		t.Fatalf("documentation blocks: %+v", blocks)
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Greeting says hello.") || !strings.Contains(frame, "Use it anywhere.") || strings.Contains(frame, "**") || !strings.Contains(frame, "QUICK DOCUMENTATION") {
		t.Fatalf("the documentation is not drawn as Markdown under its caption:\n%s", frame)
	}
	// The wheel over it is its own; a press elsewhere closes it.
	pressID(t, d, idInfo)
	if !s.docInfo.open {
		t.Fatal("a press on the documentation closed it")
	}
	if !s.is(key(flatte.KeyF1), mQuickDoc) || !s.canEditMenu(mQuickDoc) {
		t.Fatal("F1 is not Quick Documentation, or the item is off with a server")
	}
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	if s.docInfo.open {
		t.Fatal("Escape left the documentation shown")
	}
	if s.focused() != PaneEditor {
		t.Fatal("Escape on the documentation left the editor too")
	}
}

// Documentation taller than the room beside the caret scrolls under the
// wheel over it, and stays open; a wheel or press elsewhere closes it.
func TestQuickDocumentationScrolls(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	f := s.currentFile()
	long := strings.Repeat("A paragraph of documentation.\n\n", 60)
	s.docInfo = docInfo{kind: docDocumentation, open: true, pane: s.pane, path: f.path, caret: f.doc.Cursor(),
		docAnswer: docAnswer{docs: []docText{docTextOf(long, true)}}}
	d.Settle()
	rects := frameLayout(d).Rects
	if rects[idInfoScroll].H == 0 || rects[idInfoScroll].H >= rects[idInfoContent].H {
		t.Fatalf("the documentation does not scroll: view %+v, content %+v", rects[idInfoScroll], rects[idInfoContent])
	}
	over := trackpad(s, idInfoScroll, 3)
	r := rects[idInfoScroll]
	over.X, over.Y, over.PreciseX, over.PreciseY, over.TargetRect = r.X+2, r.Y+2, float64(r.X+2), float64(r.Y+2), r
	d.Send(over)
	d.Settle()
	if !s.docInfo.open || s.docInfo.scroll.at <= 0 {
		t.Fatalf("the wheel over it: open %v, scrolled %v", s.docInfo.open, s.docInfo.scroll.at)
	}
	d.Send(trackpad(s, idEditorBody, 3))
	d.Settle()
	if s.docInfo.open {
		t.Fatal("a wheel over the code left the documentation open")
	}
}

// Where the server has nothing to say (a line of only a brace, an empty
// line), F1 and ⌘P say so and show no panel, whichever way it says it.
func TestNothingToDocumentIsSaid(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.SignatureHelps, fake.Hovers = true, true
	var hover *protocol.Hover
	var help *protocol.SignatureHelp
	fake.Hover = func(context.Context, *protocol.HoverParams) (*protocol.Hover, error) { return hover, nil }
	fake.SignatureHelp = func(context.Context, *protocol.SignatureHelpParams) (*protocol.SignatureHelp, error) {
		return help, nil
	}
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(*State) bool { return f.lspVersion > 0 })
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij" // ⌘P there
	s.resolveKeys()
	for name, answer := range map[string]*protocol.Hover{
		"null":          nil,
		"no contents":   {},
		"an empty list": {Contents: protocol.MarkedStringSlice{}},
		"empty text":    {Contents: &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown}},
	} {
		hover, s.notice = answer, ""
		d.Send(key(flatte.KeyF1))
		waitFor(t, d, name, func(s *State) bool { return s.notice != "" })
		if s.docInfo.open || s.notice != "No quick documentation here" {
			t.Errorf("%s: open %v, %q", name, s.docInfo.open, s.notice)
		}
		d.Frame()
	}
	for name, answer := range map[string]*protocol.SignatureHelp{"null": nil, "no signatures": {}} {
		help, s.notice = answer, ""
		d.Send(cmdKey('p'))
		waitFor(t, d, name, func(s *State) bool { return s.notice != "" })
		if s.docInfo.open || s.notice != "No parameter info here" {
			t.Errorf("%s: open %v, %q", name, s.docInfo.open, s.notice)
		}
		d.Frame()
	}
}
