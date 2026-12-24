package app

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// refactorServer answers code actions with a fix, two refactors and a
// source action, whatever was asked (as a careless server would), and
// records the kinds asked for.
func refactorServer() (*lsptest.Server, func() [][]protocol.CodeActionKind) {
	fake := lsptest.New()
	var mu sync.Mutex
	var asked [][]protocol.CodeActionKind
	fake.CodeActions = func(_ context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		mu.Lock()
		asked = append(asked, params.Context.Only)
		mu.Unlock()
		u := params.TextDocument.URI
		return []protocol.CommandOrCodeAction{
			&protocol.CodeAction{Title: "Fix the name", Kind: protoKind(protocol.CodeActionKindQuickFix)},
			&protocol.CodeAction{Title: "Extract variable", Kind: protoKind(protocol.CodeActionKindRefactorExtract + ".variable"),
				Edit: &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{u: {protoEdit(4, 8, 4, 16, "x")}}}},
			&protocol.CodeAction{Title: "Inline call to greet", Kind: protoKind(protocol.CodeActionKindRefactorInline + ".call")},
			&protocol.CodeAction{Title: "Organize imports", Kind: protoKind(protocol.CodeActionKindSourceOrganizeImports)},
		}, nil
	}
	return fake, func() [][]protocol.CodeActionKind {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(asked)
	}
}

// Refactor This (⌃T in IntelliJ's keymap) asks for refactor.* only and
// lists the refactorings under its caption, not the fixes, the source
// actions or Penne's own; Enter applies the chosen one.
func TestRefactorThisListsRefactorings(t *testing.T) {
	t.Parallel()
	fake, asked := refactorServer()
	d, f := quickFixes(t, fake)
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	selectRange(s, buffer.Pos{Line: 4, Col: 8}, buffer.Pos{Line: 4, Col: 16})
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 't', Mod: flatte.ModCtrl})
	waitFor(t, d, "the refactorings", func(s *State) bool { return s.quickFix.open && !s.quickFix.pending })
	if got := asked(); len(got) != 1 || len(got[0]) != 1 || got[0][0] != protocol.CodeActionKindRefactor {
		t.Fatalf("asked for %v", got)
	}
	var titles []string
	for _, a := range s.quickFix.actions {
		titles = append(titles, a.title)
	}
	if strings.Join(titles, "|") != "Extract variable|Inline call to greet" {
		t.Fatalf("Refactor This lists %v", titles)
	}
	frame := frameText(d.Frame())
	if caption, row := strings.Index(strings.ToUpper(frame), "REFACTOR THIS"), strings.Index(frame, "Extract variable"); caption < 0 || row < caption {
		t.Fatalf("the list has no caption over its rows:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the extraction", func(*State) bool { return strings.HasPrefix(f.doc.Line(4), "\treturn x +") })
}

// A Refactor menu item asks for its kinds and applies the one action the
// server offers at once; with none of its kind it says so. The editor's
// context menu offers the same items under Refactor, and choosing one
// there keeps the selection the press was in.
func TestRefactorMenuItemsApplyOrSayWhy(t *testing.T) {
	t.Parallel()
	fake, asked := refactorServer()
	d, f := quickFixes(t, fake)
	s := d.State()
	sel := func() { selectRange(s, buffer.Pos{Line: 4, Col: 8}, buffer.Pos{Line: 4, Col: 16}) }
	sel()
	var refactor flatte.MenuItem
	for _, it := range ContextMenu(s, idEditorBody) {
		if it.Label == "Refactor" {
			refactor = it
		}
	}
	if refactor.Disabled || !hasMenuItem(refactor.Items, mExtractVariable) || !hasMenuItem(refactor.Items, mRefactorThis) || !hasMenuItem(refactor.Items, mRename) {
		t.Fatalf("the code's Refactor submenu = %+v", refactor)
	}
	x, y, ok := s.paneView(s.pane).cellOf(buffer.Pos{Line: 4, Col: 10})
	if !ok {
		t.Fatal("the selection is not shown")
	}
	body := s.editorBody
	d.Send(flatte.MenuEvent{ID: mExtractVariable, Target: idEditorBody, Press: flatte.MouseEvent{X: body.X + x, Y: body.Y + y, Target: idEditorBody, TargetRect: body, Button: flatte.MouseRight, Action: flatte.MousePress}})
	waitFor(t, d, "the extraction", func(*State) bool { return strings.HasPrefix(f.doc.Line(4), "\treturn x +") })
	if s.quickFix.open {
		t.Fatal("a lone action left its list open")
	}
	if got := asked(); len(got) != 1 || !slices.Equal(got[0], []protocol.CodeActionKind{"refactor.extract.variable", "refactor.extract.variable-all", "refactor.extract.constant", "refactor.extract.constant-all"}) {
		t.Fatalf("Extract Variable asked for %v", got)
	}
	d.Send(cmdKey('z'))
	d.Settle()
	sel()
	d.Send(flatte.MenuEvent{ID: mMoveRefactor})
	waitFor(t, d, "the answer", func(s *State) bool { return !s.quickFix.open && s.notice != "" })
	if s.notice != "Nothing to move here" {
		t.Fatalf("notice = %q", s.notice)
	}
	menu := Menus(s)
	if i := slices.IndexFunc(menu, func(m flatte.Menu) bool { return m.Title == "Refactor" }); i < 0 || !hasMenuItem(menu[i].Items, mInline) {
		t.Fatalf("no Refactor menu with Inline: %+v", menu)
	}
}

// selectRange selects from from to to in the current file.
func selectRange(s *State, from, to buffer.Pos) {
	s.currentFile().doc.SetCursor(from, false)
	s.currentFile().doc.SetCursor(to, true)
}
