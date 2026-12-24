package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// shopUsages opens the shop with Total's usages in the popover, or, kept,
// in the pane.
func shopUsages(t *testing.T, kept bool) *flatest.Driver[State] {
	t.Helper()
	root := restoreRoot(t, shopFiles)
	at := func(name string, line, col uint32) protocol.Location {
		return protocol.Location{URI: uri.File(filepath.Join(root, name)), Range: protocol.Range{Start: protocol.Position{Line: line, Character: col}, End: protocol.Position{Line: line, Character: col + 5}}}
	}
	fake := lsptest.New()
	fake.References = func(context.Context, *protocol.ReferenceParams) ([]protocol.Location, error) {
		return []protocol.Location{at("cart/twice.go", 2, 38), at("cart/cart.go", 4, 14), at("api/handler.go", 4, 40), at("cmd/shop/main.go", 4, 36)}, nil
	}
	fake.Definition = func(context.Context, *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		return protocol.LocationSlice{at("cart/cart.go", 4, 14)}, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	openAll(t, d, "cart/cart.go")
	waitFor(t, d, "the language server", func(s *State) bool { return s.servingService(s.currentFile().openFile) != nil })
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 16}, false)
	d.Send(flatte.KeyEvent{Key: flatte.KeyF7, Mod: flatte.ModAlt})
	waitFor(t, d, "the usages", func(s *State) bool { return s.navigation != nil })
	if kept {
		d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
		d.Settle()
	}
	return d
}

// The popover lists the declaration apart and counts the usages alone.
func TestUsagesPopoverSetsTheDeclarationApart(t *testing.T) {
	t.Parallel()
	d := shopUsages(t, false)
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "Usages of Total · 3") || strings.Index(frame, "Declaration") > strings.Index(frame, "api/handler.go") {
		t.Fatalf("the popover:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter)) // the first usage is picked
	d.Settle()
	if s := d.State(); s.currentFile().path != "api/handler.go" || s.navigation != nil {
		t.Fatalf("Enter opened %s", s.currentFile().path)
	}
}

// Go to Definition on the declaration itself lists who uses it: there is
// nowhere else to go.
func TestGoToDefinitionOnTheDeclarationFindsUsages(t *testing.T) {
	t.Parallel()
	d := shopUsages(t, false)
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	s := d.State()
	if s.navigation != nil || s.currentFile().path != "cart/cart.go" {
		t.Fatal("not back in the code")
	}
	d.Send(cmdKey('b'))
	waitFor(t, d, "the usages", func(s *State) bool { return s.navigation != nil })
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Usages of Total · 3") {
		t.Fatalf("⌘B on the declaration:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(cmdKey('b')) // and on a use it goes to the declaration
	waitFor(t, d, "the declaration", func(s *State) bool { return s.currentFile().path == "cart/cart.go" })
	if s.navigation != nil {
		t.Fatal("a use listed the usages")
	}
}

// Open in Pane keeps the usages: the next and previous result keys step
// through them from the editor, they follow the edits made on the way, and
// closing them gives the pane back to searching.
func TestUsagesKeptInThePane(t *testing.T) {
	t.Parallel()
	d := shopUsages(t, false)
	s := d.State()
	clickText(t, d, "Open in Pane", 0, 1000, flatte.MouseLeft, 1)
	d.Settle()
	frame := frameText(d.Frame())
	for _, want := range []string{"3 usages of Total", "Declaration", "handler.go", "twice.go"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("the pane omits %q:\n%s", want, frame)
		}
	}
	if s.navigation != nil || s.focused() != PaneSearch || strings.Contains(frame, "Files to include") {
		t.Fatalf("popover %v, focus %v:\n%s", s.navigation != nil, s.focused(), frame)
	}
	down := flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModAlt | flatte.ModSuper}
	up := flatte.KeyEvent{Key: flatte.KeyUp, Mod: flatte.ModAlt | flatte.ModSuper}
	d.Send(key(flatte.KeyEnter)) // the usage picked in the popover
	d.Settle()
	at := func(want string, line int) {
		t.Helper()
		d.Settle()
		if s.currentFile().path != want || s.currentFile().doc.Cursor().Line != line || s.focused() != PaneEditor {
			t.Fatalf("at %s %v, focus %v; want %s line %d", s.currentFile().path, s.currentFile().doc.Cursor(), s.focused(), want, line)
		}
	}
	at("api/handler.go", 4)
	d.Send(down)
	at("cart/twice.go", 2)
	s.currentFile().doc.SetCursor(buffer.Pos{}, false)
	d.Send(key(flatte.KeyEnter)) // a line above it
	d.Send(down)
	at("cmd/shop/main.go", 4)
	d.Send(down)
	if s.notice != "That was the last result" {
		t.Fatalf("notice %q", s.notice)
	}
	d.Send(up)
	at("cart/twice.go", 3)
	clickID(t, d, idUsagesClose)
	d.Settle()
	if frame := frameText(d.Frame()); s.search.usages != nil || !strings.Contains(frame, "Files to include") {
		t.Fatalf("closing left:\n%s", frame)
	}
	s.focus.Select(int(PaneEditor))
	s.currentFile().doc.SetCursor(buffer.Pos{}, false)
	d.Send(down) // no results: a cursor below, as before
	if !s.currentFile().doc.Multi() {
		t.Fatal("⌥⌘↓ without results adds no cursor")
	}
}

// Hiding and showing the pane keeps the usages; its keys move through them.
func TestUsagesPaneKeys(t *testing.T) {
	t.Parallel()
	d := shopUsages(t, true)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	d.Settle()
	if s.search.usages == nil || s.focused() != PaneSearch {
		t.Fatalf("usages %v, focus %v", s.search.usages, s.focused())
	}
	for range 5 {
		d.Send(key(flatte.KeyUp))
	}
	typeText(d, "x")
	d.Settle()
	if s.search.field != "" || s.search.rows[s.search.sel].section != usageDeclared || s.search.query.Value != "" {
		t.Fatalf("field %q, row %+v", s.search.field, s.search.rows[s.search.sel])
	}
}

// Find Usages where no file's text shows: a page alone, in an app that has
// opened no file.
func TestFindUsagesWithoutAFile(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	d.Send(flatte.MenuEvent{ID: mSettings})
	d.Send(flatte.MenuEvent{ID: mFindUsages})
	d.Settle()
	if d.State().navigation != nil {
		t.Fatal("usages of nothing")
	}
}
