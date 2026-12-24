package app

import (
	"context"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// goplsMain opens main.go, whose text is text with "|" at the caret (or
// round the selection), under the real gopls.
func goplsMain(t *testing.T, text string) (*flatest.Driver[State], *paneFileView) {
	t.Helper()
	server := withGopls(t)
	parts := strings.Split(text, "|")
	at := func(before string) buffer.Pos {
		return buffer.Pos{Line: strings.Count(before, "\n"), Col: len(before) - strings.LastIndexByte(before, '\n') - 1}
	}
	d := launch(t, restoreRoot(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.26.0\n", "main.go": strings.Join(parts, "")}), server)
	d.State().settings.cfg.Keymap.Preset = "intellij"
	d.State().resolveKeys()
	openAll(t, d, "main.go")
	waitFor(t, d, "gopls", func(s *State) bool {
		return s.currentFile().ready() && s.completingService(s.currentFile().openFile) != nil
	})
	f := d.State().currentFile()
	f.doc.SetCursor(at(parts[0]), false)
	if len(parts) > 2 {
		f.doc.SetCursor(at(parts[0]+parts[1]), true)
	}
	d.Settle()
	return d, f
}

// named waits until the new name is selected for typing.
func named(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	waitFor(t, d, "the new name to be selected", func(s *State) bool { return s.snippet != nil && s.snippet.naming })
}

const extractSource = "package main\n\ntype item struct{ Price, Count int }\n\nfunc total(it item) int {\n\tsum := 0\n\tsum += %s\n\treturn sum\n}\n\nfunc main() { println(total(item{})) }\n"

// ⌥⌘V on a selection, the name, Enter: the variable is there under its
// name, the caret after it, and the names are one with the extraction's.
func TestExtractVariableThenName(t *testing.T) {
	t.Parallel()
	d, f := goplsMain(t, strings.Replace(extractSource, "%s", "|it.Price * it.Count|", 1))
	d.Send(flatte.MenuEvent{ID: mExtractVariable})
	named(t, d)
	if got := strings.Join(f.doc.SelectedTexts(), "|"); got != "newVar|newVar" {
		t.Fatalf("selected %q", got)
	}
	typeText(d, "cost")
	d.Settle()
	if d.State().completion.open {
		t.Fatal("suggestions opened over a new name")
	}
	d.Send(key(flatte.KeyEnter))
	if got := f.doc.Text().String(); !strings.Contains(got, "\tcost := it.Price * it.Count\n\tsum += cost\n") {
		t.Fatalf("after naming:\n%s", got)
	}
	if d.State().snippet != nil || f.doc.Multi() || f.doc.Cursor() != (buffer.Pos{Line: 7, Col: len("\tsum += cost")}) && f.doc.Cursor() != (buffer.Pos{Line: 6, Col: len("\tcost")}) {
		t.Fatalf("Enter left carets %v", f.doc.Cursor())
	}
	d.Send(cmdKey('z'))
	d.Send(cmdKey('z'))
	if got := f.doc.Line(6); got != "\tsum += it.Price * it.Count" {
		t.Fatalf("two undos leave %q", got)
	}
}

// With nothing selected the expressions around the caret are offered, the
// smallest first; a field's name is suggested for it.
func TestExtractOffersTheExpressionsAround(t *testing.T) {
	t.Parallel()
	d, f := goplsMain(t, strings.Replace(extractSource, "%s", "it.Pr|ice * it.Count", 1))
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mExtractVariable})
	waitFor(t, d, "the expressions", func(s *State) bool { return s.quickFix.open && !s.quickFix.pending })
	if a := s.quickFix.actions; len(a) != 2 || a[0].title != "it.Price" || a[1].title != "it.Price * it.Count" {
		t.Fatalf("offered %+v", a)
	}
	if frame := frameText(d.Frame()); !strings.Contains(strings.ToUpper(frame), "EXTRACT VARIABLE") {
		t.Fatalf("no caption:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	named(t, d)
	d.Send(key(flatte.KeyEnter)) // the suggested name will do
	if got := f.doc.Text().String(); !strings.Contains(got, "\tprice := it.Price\n\tsum += price * it.Count\n") {
		t.Fatalf("extracted:\n%s", got)
	}
}

// Extract Function names the function and its call together.
func TestExtractFunctionThenName(t *testing.T) {
	t.Parallel()
	d, f := goplsMain(t, strings.Replace(extractSource, "%s", "it.Pr|ice * it.Count", 1))
	d.Send(flatte.MenuEvent{ID: mExtractFunction})
	named(t, d)
	typeText(d, "add")
	d.Send(key(flatte.KeyEnter))
	if got := f.doc.Text().String(); !strings.Contains(got, "func add(") || !strings.Contains(got, "sum = add(") || strings.Contains(got, "newFunction") {
		t.Fatalf("extracted:\n%s", got)
	}
}

// A server that extracts by a command, and names its stand-in its own way.
func TestExtractByACommandThenName(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	var u uri.URI
	fake.CodeActions = func(_ context.Context, p *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		u = p.TextDocument.URI
		return []protocol.CommandOrCodeAction{&protocol.CodeAction{Title: "Extract to constant", Kind: protoKind("refactor.extract.constant"),
			Command: protocol.Command{Title: "x", Command: "extract"}}}, nil
	}
	fake.ExecuteCommand = func(ctx context.Context, _ *protocol.ExecuteCommandParams, client protocol.Client) (protocol.LSPAny, error) {
		_, err := client.ApplyEdit(ctx, &protocol.ApplyWorkspaceEditParams{Edit: protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{
			u: {protoEdit(4, 0, 4, 0, "\tnewLocal := Greeting\n"), protoEdit(4, 8, 4, 16, "newLocal")},
		}}})
		return nil, err
	}
	d, f := quickFixes(t, fake)
	selectRange(d.State(), buffer.Pos{Line: 4, Col: 8}, buffer.Pos{Line: 4, Col: 16})
	d.Send(flatte.MenuEvent{ID: mExtractVariable})
	named(t, d)
	typeText(d, "hi")
	d.Send(key(flatte.KeyEscape))
	if f.doc.Line(4) != "\thi := Greeting" || !strings.HasPrefix(f.doc.Line(5), "\treturn hi +") {
		t.Fatalf("extracted %q / %q", f.doc.Line(4), f.doc.Line(5))
	}
}

func TestSuggestedName(t *testing.T) {
	t.Parallel()
	for expr, want := range map[string]string{
		"it.Price": "price", "c.GetTotal(1, f(2))": "total", "NewReader(x)": "reader", "a.items[0]": "item", "u.URLPath": "urlPath", "u.ID": "id",
		"get_name()": "name", "a.b(1).Last()": "last", "std::mem::swap_all(a)": "swap_all",
		"a + b": "", "a.b + c.d": "", `"text"`: "", "12": "", "name": "", "len(x)": "", "it.Type": "", "f(1) + g(2)": "", "": "", ")": "",
	} {
		if got := suggestedName(expr); got != want {
			t.Errorf("%q: %q, want %q", expr, got, want)
		}
	}
}
