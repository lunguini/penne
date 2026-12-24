package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/lsp"
)

// insertEdit is a server's edit that puts text above line of the file name.
func insertEdit(s *State, name string, line uint32, text string) lsp.WorkspaceEdit {
	at := lsp.Position{Line: line}
	return lsp.WorkspaceEdit{Files: []lsp.FileEdit{{URI: string(uri.File(s.diskPath(name))), Edits: []lsp.TextEdit{{Range: lsp.Range{Start: at, End: at}, NewText: text}}}}}
}

func firstFx(s *State) flatte.Effects[State] { return s.shared().each()[0].fx }

// closedCart opens handler.go, which uses cart.go's Total, under gopls;
// cart.go is in no tab.
func closedCart(t *testing.T) (d *flatest.Driver[State], root string, rename func(line, col uint32, to string) error) {
	t.Helper()
	gopls := withGopls(t)
	root = restoreRoot(t, map[string]string{
		"go.mod":     "module shop\n\ngo 1.24\n",
		"cart.go":    "package shop\n\nfunc Total(a int) int { return a }\n",
		"handler.go": "package shop\n\nvar sum = Total(1)\n",
	})
	d = launch(t, root, gopls)
	d.Resize(160, 40)
	openAll(t, d, "handler.go")
	s := d.State()
	waitFor(t, d, "gopls", func(s *State) bool { return s.files["handler.go"].diagnostics.answered })
	for range 3 {
		tick(d)
	}
	f := s.files["handler.go"]
	return d, root, func(line, col uint32, to string) error {
		t.Helper()
		svc := s.servingService(f)
		s.syncLanguageText(svc, f)
		base := s.askedOf(f, "Rename")
		e, err := svc.service.Rename(t.Context(), lsp.RenameQuery{PositionQuery: lsp.PositionQuery{URI: s.fileURI("handler.go"), Version: f.lspVersion, At: lsp.Position{Line: line, Character: col}}, NewName: to})
		if err != nil {
			return err
		}
		applied := false
		s.applyWorkspaceEdit(e, base, firstFx(s), func(_ *State, ok bool, reason string) {
			if applied = true; !ok {
				t.Errorf("rename to %s: %s", to, reason)
			}
		})
		waitFor(t, d, "the rename", func(*State) bool { return applied })
		return nil
	}
}

// A refactoring asked for right after another wrote a file no tab has is
// computed on what that one left there.
func TestRefactoringRightAfterAnotherWroteAClosedFile(t *testing.T) {
	t.Parallel()
	d, root, rename := closedCart(t)
	s := d.State()
	s.applyWorkspaceEdit(insertEdit(s, "cart.go", 0, "// one\n// two\n"), s.askedOf(s.files["handler.go"], "Fix"), firstFx(s), func(_ *State, ok bool, reason string) {
		if !ok {
			t.Error(reason)
		}
	})
	d.Settle()
	for _, to := range []string{"Sum", "Amount"} { // the second, of a name the server knows from the first alone
		if err := rename(2, 10, to); err != nil {
			t.Fatalf("rename to %s: %v", to, err)
		}
		if got := readFile(t, root, "cart.go"); !strings.Contains(got, "// one\n// two\npackage shop\n\nfunc "+to+"(a int)") {
			t.Fatalf("cart.go: %q", got)
		}
	}
}
