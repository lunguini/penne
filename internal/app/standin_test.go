package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// A server that hangs does not hold Go to Definition: after two seconds the
// project's symbols answer, at once where the name is certain and as a list
// where it is not, and what the server says later moves nothing.
func TestDefinitionWhenTheServerHangs(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.26.0\n",
		"main.go":      "package main\n\nimport \"example.com/m/shop\"\n\nfunc main() {\n\tnear := far()\n\tshop.New().Close()\n\t_ = near\n\tprintln()\n}\n",
		"other.go":     "package main\n\nfunc far() int { return 0 }\n",
		"shop/shop.go": "package shop\n\ntype Cart struct{}\n\nfunc New() Cart { return Cart{} }\n\nfunc (Cart) Close() {}\n",
		"till/till.go": "package till\n\nfunc New() int { return 0 }\n\nfunc far() {}\n",
	}
	for _, c := range []struct {
		after, to string
		line      int
		list      bool
		standsIn  bool
	}{
		{"near := ", "other.go", 2, false, true},
		{"shop.", "shop/shop.go", 4, false, true},
		{"_ = ", "main.go", 5, false, true},
		{"New().", "main.go", 6, true, true},
		{"\tprint", "till/till.go", 2, false, false}, // Go's own: the server is waited for
	} {
		t.Run(c.after, func(t *testing.T) {
			t.Parallel()
			root := restoreRoot(t, files)
			fake := lsptest.New()
			fake.Definition = func(ctx context.Context, _ *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
				select { // past the stand-in's time, or for good
				case <-time.After(standInAfter + time.Second):
				case <-ctx.Done():
				}
				return &protocol.Location{URI: uri.File(filepath.Join(root, "till/till.go")), Range: appRange(2, 5, 2, 8)}, nil
			}
			d := launch(t, root, withLanguageServer(fake))
			openAll(t, d, "main.go")
			s := d.State()
			waitFor(t, d, "the server and the symbols", func(s *State) bool {
				return s.projectSymbols.ready && s.currentFile().ready() && s.currentFile().lspVersion > 0
			})
			caretAfter(t, d, c.after)
			d.Send(flatte.MenuEvent{ID: mGoToDefinition})
			d.Settle()
			at := s.currentFile().doc.Cursor()
			if s.currentPath() != c.to || at.Line != c.line || c.list != (s.navigation != nil) || strings.Contains(s.notice, "has not answered") != c.standsIn {
				t.Errorf("leads to %s:%d, a list %v, %q", s.currentPath(), at.Line+1, s.navigation != nil, s.notice)
			}
			if c.list {
				if frame := frameText(d.Frame()); !strings.Contains(frame, "func (Cart) Close() {}") {
					t.Errorf("the list does not show the line:\n%s", frame)
				}
				d.Send(key(flatte.KeyEnter))
				d.Settle()
				if s.currentPath() != "shop/shop.go" || s.currentFile().doc.Cursor().Line != 6 {
					t.Errorf("Enter leads to %s", s.currentPath())
				}
			}
		})
	}
}
