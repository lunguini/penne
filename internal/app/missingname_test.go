package app

import (
	"context"
	"maps"
	"strings"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// vuePackages are what a project has installed for Vue's server to start.
var vuePackages = map[string]string{
	"node_modules/vue/package.json":                  `{"version":"3.5.0"}`,
	"node_modules/@vue/language-server/package.json": `{"version":"3.4.4"}`,
}

// says is the server's word that name, on line line of f at its first place
// there, is missing.
func says(f *paneFileView, line int, name string) lsp.Diagnostic {
	col := strings.Index(f.doc.Line(line), name)
	at := func(n int) lsp.Position { return lsp.Position{Line: uint32(line), Character: uint32(n)} }
	return lsp.Diagnostic{Range: lsp.Range{Start: at(col), End: at(col + len(name))}, Severity: lsp.SeverityError, Code: "2339",
		Message: "Property '" + name + "' does not exist on type 'ComponentPublicInstance<{}, {}>'."}
}

// ⌥↩ on a name that a component's template uses and nothing declares makes
// it in the script, after the server's own fixes: a function that takes
// what the event gives, or a ref. One undo takes it back, and Go Back
// returns to the template.
func TestMissingNameIsMadeInTheScript(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"src/Row.vue": vueShop["src/ItemCard.vue"],
		"src/App.vue": "<script setup lang=\"ts\">\nimport Row from './Row.vue'\n</script>\n" + strings.Repeat("\n", 40) + "<template>\n  <Row :value=\"total\" @pick=\"onPick\" />\n</template>\n",
	}
	ts := lsptest.New()
	ts.CodeActions = func(context.Context, *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		return []protocol.CommandOrCodeAction{
			&protocol.CodeAction{Title: "Move to a new file", Kind: protoKind(protocol.CodeActionKindRefactor)},
			&protocol.CodeAction{Title: "Add import from \"./pick\"", Kind: protoKind(protocol.CodeActionKindQuickFix)},
		}, nil
	}
	maps.Copy(files, vuePackages)
	d := launch(t, restoreRoot(t, files), withVueServers(lsptest.New(), ts, "node", serverTS))
	s := d.State()
	openAll(t, d, "src/App.vue")
	waitServed(t, d)
	f := s.currentFile()
	const line = 44
	before := f.doc.Text().String()
	mark := func() {
		f.diagnostics.set([]lsp.Diagnostic{says(f, line, "total"), says(f, line, "onPick")}, f.doc.Text(), f.lspVersion)
	}
	mark()

	markCaret(t, d, `"on|Pick"`)
	s.ensureVisible()
	askFixes(t, d)
	frame := frameText(d.Frame())
	server, own, refactor := strings.Index(frame, "Add import"), strings.Index(frame, "Create function onPick"), strings.Index(frame, "Move to a new file")
	if server < 0 || own < server || refactor < own {
		t.Fatalf("the list:\n%s", frame)
	}
	clickText(t, d, "Create function onPick", 0, 1000, flatte.MouseLeft, 1)
	d.Settle()
	if got := f.doc.Text().String(); !strings.HasPrefix(got, "<script setup lang=\"ts\">\nimport Row from './Row.vue'\n\nfunction onPick(id: number) {\n  \n}\n</script>\n") {
		t.Fatalf("the function:\n%s", got)
	}
	if at := f.doc.Cursor(); at != (buffer.Pos{Line: 4, Col: 2}) {
		t.Fatalf("the caret is at %v", at)
	}
	if !strings.Contains(frameText(d.Frame()), "function onPick(id: number)") {
		t.Fatalf("the function is not in sight:\n%s", frameText(d.Frame()))
	}
	d.Send(flatte.MenuEvent{ID: mGoBack})
	d.Settle()
	if at := f.doc.Cursor(); at.Line != line+4 {
		t.Fatalf("Go Back went to %v", at)
	}
	d.Send(cmdKey('z'))
	if got := f.doc.Text().String(); got != before {
		t.Fatalf("one undo left:\n%s", got)
	}

	mark()
	markCaret(t, d, `"to|tal"`)
	askFixes(t, d)
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got := f.doc.Line(2) + "|" + f.doc.Line(4); got != "import { ref } from 'vue'|const total = ref()" || f.doc.Cursor() != (buffer.Pos{Line: 4, Col: 18}) {
		t.Fatalf("the ref: %q, caret %v", got, f.doc.Cursor())
	}
}

// Nothing is offered for a name the server does not say is missing, nor for
// a property of something else.
func TestOnlyAMissingNameIsMade(t *testing.T) {
	t.Parallel()
	ts := lsptest.New()
	ts.CodeActions = func(context.Context, *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		return nil, nil
	}
	files := maps.Clone(vueShop)
	maps.Copy(files, vuePackages)
	d := launch(t, restoreRoot(t, files), withVueServers(lsptest.New(), ts, "node", serverTS))
	s := d.State()
	openAll(t, d, "src/App.vue")
	waitServed(t, d)
	f := s.currentFile()
	for _, name := range []string{"", "add"} {
		if name != "" {
			f.diagnostics.set([]lsp.Diagnostic{says(f, 7, name)}, f.doc.Text(), f.lspVersion)
		}
		markCaret(t, d, `"cart.a|dd"`)
		d.Send(altEnter)
		waitFor(t, d, "the answer", func(s *State) bool { return !s.quickFix.open })
		if s.notice != "No quick fixes here" {
			t.Fatalf("notice %q", s.notice)
		}
	}
}
