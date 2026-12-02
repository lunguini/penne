package lsp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/testwait"
)

// gopls's fix for an unused import (gopls v0.21 offers Organize Imports,
// no quick fix of its own for "imported and not used") arrives intact:
// its title once came back as other messages' bytes.
func TestGoplsQuickFixForAnUnusedImport(t *testing.T) {
	config, _, ok := FindServer("go")
	if !ok {
		t.Skip("gopls is not installed")
	}
	root := t.TempDir()
	files := map[string]string{
		"go.mod":  "module example.com/penne-fix-test\n\ngo 1.26.0\n",
		"main.go": "package main\n\nimport \"os\"\n\nfunc main() {\n}\n",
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
	fileURI := string(uri.File(filepath.Join(root, "main.go")))
	service.Sync(fileURI, "go", buffer.FromString(strings.TrimSuffix(files["main.go"], "\n")), 1)
	var problems []Diagnostic
	for len(problems) == 0 {
		e := waitEvent(t, events, EventDiagnostics)
		if e.Diagnostics.URI == fileURI {
			problems = e.Diagnostics.Items
		}
	}
	actions, err := service.CodeActions(ctx, CodeActionQuery{URI: fileURI, Version: 1, Range: problems[0].Range, Diagnostics: problems})
	if err != nil {
		t.Fatal(err)
	}
	var organize *CodeAction
	for i, a := range actions {
		if a.Title == "" || strings.ContainsAny(a.Title, "{}\x00") {
			t.Errorf("a garbled title: %q", a.Title)
		}
		if a.Kind == "source.organizeImports" {
			organize = &actions[i]
		}
	}
	if organize == nil || organize.Title != "Organize Imports" || organize.Edit == nil || len(organize.Edit.Files) != 1 {
		t.Fatalf("no Organize Imports among %+v", actions)
	}
	if e := organize.Edit.Files[0].Edits; len(e) != 1 || e[0].Range.Start.Line != 1 || e[0].Range.End.Line != 3 || e[0].NewText != "" {
		t.Fatalf("Organize Imports does not remove the import: %+v", e)
	}
	cancel()
	testwait.Recv(t, service.Done(), "gopls to shut down")
}
