package app

import (
	"context"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// With an unused import on the caret's line, Penne's removal is the
// first entry, then the server's fixes (Organize Imports counts as one
// there), its refactors, and under More Actions what has an unknown kind
// or browses documentation.
func TestQuickFixesRankFixesFirst(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{
		"go.mod":  "module example.com/fixture\n\ngo 1.26.0\n",
		"main.go": "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc main() { fmt.Println() }\n",
	})
	fake := lsptest.New()
	fake.Diagnostics = func(string, int32) []protocol.Diagnostic {
		return []protocol.Diagnostic{{Range: protocol.Range{Start: protocol.Position{Line: 4, Character: 1}, End: protocol.Position{Line: 4, Character: 5}},
			Severity: protocol.DiagnosticSeverityError, Message: protocol.String(`"os" imported and not used`)}}
	}
	fake.CodeActions = func(_ context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		u := params.TextDocument.URI
		organize := &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{u: {protoEdit(2, 0, 6, 0, "import \"fmt\"\n")}}}
		return []protocol.CommandOrCodeAction{
			&protocol.CodeAction{Title: "Convert to raw string literal", Kind: protoKind("refactor.rewrite.changeQuote"), Edit: organize},
			&protocol.CodeAction{Title: "Browse gopls feature documentation", Kind: protoKind("gopls.doc.features"), Command: protocol.Command{Title: "x", Command: "gopls.client_open_url"}},
			&protocol.Command{Title: "Something unnamed", Command: "lsptest.fix"},
			&protocol.CodeAction{Title: "Browse documentation for package os", Kind: protoKind("source.doc"), Command: protocol.Command{Title: "x", Command: "gopls.doc"}},
			&protocol.CodeAction{Title: "Organize Imports", Kind: protoKind(protocol.CodeActionKindSourceOrganizeImports), Edit: organize},
		}, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the unused import", func(s *State) bool { return len(s.currentFile().diagnostics.items) == 1 })
	s := d.State()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 2}, false)
	askFixes(t, d)
	var got []string
	for _, a := range s.quickFix.actions {
		title := a.title
		if a.more {
			title = "more: " + title
		}
		got = append(got, title)
	}
	want := []string{`Remove unused import "os"`, "Organize Imports", "Convert to raw string literal",
		"more: Browse gopls feature documentation", "more: Something unnamed", "more: Browse documentation for package os"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("the list is\n%q\nwant\n%q", got, want)
	}

	// Away from a problem, Organize Imports is no fix.
	if fixTier(*s.quickFix.actions[1].server, false) != tierMore {
		t.Fatal("organize imports without a problem is not under More Actions")
	}

	// Enter takes the removal: the spec's line goes, the block stays with
	// its one spec; one undo brings it back.
	d.Send(key(flatte.KeyEnter))
	if got := f.doc.Text().String(); got != "package main\n\nimport (\n\t\"fmt\"\n)\n\nfunc main() { fmt.Println() }" {
		t.Fatalf("after the removal:\n%s", got)
	}
	d.Send(cmdKey('z'))
	if !strings.Contains(f.doc.Text().String(), "\t\"os\"\n") {
		t.Fatalf("undo did not bring the import back:\n%s", f.doc.Text().String())
	}
}

func TestUnusedImportRemoval(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, src, path string
		line            int
		want            string // "" : nothing offered
	}{
		{"a single import", "package p\n\nimport \"os\"\n\nfunc f() {}\n", "os", 2, "package p\n\nfunc f() {}\n"},
		{"a named single import", "package p\n\nimport o \"os\" // files\n\nfunc f() {}\n", "os", 2, "package p\n\nfunc f() {}\n"},
		{"one of a block", "package p\n\nimport (\n\t\"fmt\"\n\n\t// the files\n\t_ \"os\"\n)\n", "os", 6, "package p\n\nimport (\n\t\"fmt\"\n\n\t// the files\n)\n"},
		{"a block's only spec", "package p\n\nimport (\n\t\"os\"\n)\n\nfunc f() {}\n", "os", 3, "package p\n\nfunc f() {}\n"},
		{"the last lines", "package p\n\nimport \"os\"", "os", 2, "package p\n"},
		{"two specs on a line", "package p\n\nimport (\"fmt\"; \"os\")\n", "os", 2, ""},
		{"another path", "package p\n\nimport \"os/exec\"\n", "os", 2, ""},
		{"not in a block", "package p\n\nvar x = 1\n\t\"os\"\n)\n", "os", 3, ""},
	} {
		text := buffer.FromString(tc.src)
		from, to, ok := unusedImportRemoval(text, tc.line, tc.path)
		if ok != (tc.want != "") {
			t.Errorf("%s: offered %v", tc.name, ok)
			continue
		}
		if ok {
			after, _ := text.Replace(from, to, "")
			if after.String() != tc.want {
				t.Errorf("%s:\n%q\nwant\n%q", tc.name, after.String(), tc.want)
			}
		}
	}
}
