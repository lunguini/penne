package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

const linkedSource = "package main\n\n// see https://go.dev/doc, please\nimport \"fmt\"\n\n//go:embed notes.txt\nvar notes string\n\nfunc main() { fmt.Println(notes) }\n"

// linkedMain is linkedSource under a server that links its import path to
// the web and the embedded file to the third line of notes.txt.
func linkedMain(t *testing.T) (*flatest.Driver[State], *atomic.Value) {
	t.Helper()
	root := restoreRoot(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.26.0\n", "main.go": linkedSource, "notes.txt": "a\nb\né c\n", "fmt.go": "package main\n"})
	fake := lsptest.New()
	fake.Diagnostics = func(string, int32) []protocol.Diagnostic { return nil }
	link := func(r protocol.Range, target uri.URI) protocol.DocumentLink {
		return protocol.DocumentLink{Range: r, Target: &target}
	}
	fake.Links = func(context.Context, *protocol.DocumentLinkParams) ([]protocol.DocumentLink, error) {
		return []protocol.DocumentLink{
			link(appRange(3, 8, 3, 11), "https://pkg.go.dev/fmt"),
			link(appRange(5, 11, 5, 20), uri.File(filepath.Join(root, "notes.txt"))+"#L3%2C3-L3%2C4"),
			link(appRange(6, 4, 6, 9), uri.File(filepath.Join(root, "gone.txt"))),
			{Range: appRange(7, 0, 7, 0)},
		}, nil
	}
	fake.Definition = func(context.Context, *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		return protocol.LocationSlice{{URI: uri.File(filepath.Join(root, "fmt.go")), Range: appRange(0, 8, 0, 12)}}, nil
	}
	var opened atomic.Value
	opened.Store("")
	d := launch(t, root, withLanguageServer(fake), func(d *deps) {
		d.openURL = func(_ context.Context, u string) error { opened.Store(u); return nil }
	})
	openMain(t, d)
	waitFor(t, d, "the server", func(s *State) bool { return s.offersFor(s.currentFile().openFile).Links })
	d.Send(key(flatte.KeyDown))
	d.Advance(extrasDelay + 1)
	waitFor(t, d, "the links", func(s *State) bool { return len(s.currentFile().extras.links) == 3 })
	return d, &opened
}

// overCode is a mouse event over p.
func overCode(t *testing.T, d *flatest.Driver[State], p buffer.Pos, m flatte.MouseEvent) flatte.MouseEvent {
	t.Helper()
	s := d.State()
	x, y, ok := s.paneView(s.pane).cellOf(p)
	if !ok {
		t.Fatalf("%+v is not in view", p)
	}
	m.X, m.Y, m.Target, m.TargetRect = s.editorBody.X+x, s.editorBody.Y+y, idEditorBody, s.editorBody
	return m
}

func commandClick(t *testing.T, d *flatest.Driver[State], p buffer.Pos) {
	t.Helper()
	d.Send(overCode(t, d, p, flatte.MouseEvent{Button: flatte.MouseLeft, Action: flatte.MousePress, Mod: flatte.ModSuper, Clicks: 1}))
	d.Settle()
}

// A ⌘-click follows a written address and a link to a file, to the place it
// names; an import path goes to its code, its page on the web being in the
// menu; Go Back returns.
func TestLinksInCode(t *testing.T) {
	t.Parallel()
	d, opened := linkedMain(t)
	s := d.State()
	commandClick(t, d, buffer.Pos{Line: 2, Col: 14}) // the address's dot
	waitFor(t, d, "the browser", func(*State) bool { return opened.Load() == "https://go.dev/doc" })
	opened.Store("")
	embed := buffer.Pos{Line: 5, Col: 16} // the name's dot
	commandClick(t, d, embed)
	waitFor(t, d, "the file", func(s *State) bool { return s.currentFile().path == "notes.txt" && s.currentFile().ready() })
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 2, Col: len("é ")}) {
		t.Fatalf("the caret is at %+v", got)
	}
	d.Send(cmdKey('['))
	waitFor(t, d, "main.go again", func(s *State) bool { return s.currentFile().path == "main.go" })
	s.currentFile().doc.SetCursor(embed, false)
	d.Send(cmdKey('b')) // by the keyboard
	waitFor(t, d, "the file by ⌘B", func(s *State) bool { return s.currentFile().path == "notes.txt" })
	d.Send(cmdKey('['))
	waitFor(t, d, "main.go once more", func(s *State) bool { return s.currentFile().path == "main.go" })

	path := buffer.Pos{Line: 3, Col: 9}
	press := overCode(t, d, path, flatte.MouseEvent{Button: flatte.MouseRight, Action: flatte.MousePress})
	items := s.codeMenuAt(s.paneView(s.pane), press)
	i := slices.IndexFunc(items, func(it flatte.MenuItem) bool { return it.Label == "Open https://pkg.go.dev/fmt" })
	if i < 0 {
		t.Fatalf("no link in the menu: %+v", items)
	}
	d.Send(flatte.MenuEvent{ID: items[i].ID, Target: idEditorBody, Press: press})
	waitFor(t, d, "the package's page", func(*State) bool { return opened.Load() == "https://pkg.go.dev/fmt" })
	opened.Store("")
	commandClick(t, d, path)
	waitFor(t, d, "the package's code", func(s *State) bool { return s.currentFile().path == "fmt.go" })
	if opened.Load() != "" {
		t.Fatal("the browser opened too")
	}
	d.Send(cmdKey('['))
	waitFor(t, d, "main.go", func(s *State) bool { return s.currentFile().path == "main.go" })
	commandClick(t, d, buffer.Pos{Line: 6, Col: 5})
	if s.notice != "No file gone.txt" {
		t.Fatalf("a link to nothing: %q", s.notice)
	}
}

// Resting on a link to a file says where it leads; a web address is there to
// read. An edit takes the server's links away until it answers again.
func TestLinksOnHoverAndAfterAnEdit(t *testing.T) {
	t.Parallel()
	d, _ := linkedMain(t)
	s := d.State()
	d.Send(overCode(t, d, buffer.Pos{Line: 5, Col: 12}, flatte.MouseEvent{Action: flatte.MouseMotion}))
	d.Advance(diagnosticHoverDelay)
	d.Settle()
	if !s.diagnosticHover.popup || !strings.Contains(frameText(d.Frame()), "notes.txt:3") {
		t.Fatalf("resting on the link shows\n%s", frameText(d.Frame()))
	}
	d.Send(overCode(t, d, buffer.Pos{Line: 2, Col: 11}, flatte.MouseEvent{Action: flatte.MouseMotion}))
	if s.diagnosticHover.link != "" {
		t.Fatalf("an address says %q", s.diagnosticHover.link)
	}
	f := s.currentFile()
	f.doc.SetCursor(buffer.Pos{}, false)
	d.Send(key(flatte.KeyEnter))
	if _, ok := codeLinkAt(f.openFile, buffer.Pos{Line: 5, Col: 12}); ok {
		t.Fatal("a link stayed where its text is not")
	}
	d.Advance(extrasDelay + 1)
	waitFor(t, d, "another answer", func(*State) bool { return f.extras.version == f.doc.Version() })
}

// With no server a written address still opens.
func TestAddressWithoutAServer(t *testing.T) {
	t.Parallel()
	var opened atomic.Value
	opened.Store("")
	d := launch(t, restoreRoot(t, map[string]string{"main.go": linkedSource}), func(d *deps) {
		d.openURL = func(_ context.Context, u string) error { opened.Store(u); return nil }
	})
	openMain(t, d)
	commandClick(t, d, buffer.Pos{Line: 2, Col: 10})
	waitFor(t, d, "the browser", func(*State) bool { return opened.Load() == "https://go.dev/doc" })
}

// A server that does not answer at first, as one that still reads the
// project, is asked again for the same text, and not for ever.
func TestLinksAreAskedForAgain(t *testing.T) {
	t.Parallel()
	for _, silent := range []int32{2, 100} {
		root := restoreRoot(t, map[string]string{"a.css": "@import \"b.css\";\n"})
		fake := lsptest.New()
		var asked atomic.Int32
		target := uri.URI("https://example.com")
		fake.Links = func(context.Context, *protocol.DocumentLinkParams) ([]protocol.DocumentLink, error) {
			if asked.Add(1) <= silent {
				return nil, errors.New("still reading")
			}
			return []protocol.DocumentLink{{Range: appRange(0, 8, 0, 15), Target: &target}}, nil
		}
		d := launch(t, root, withLanguageServer(fake, "css"))
		openAll(t, d, "a.css")
		waitFor(t, d, "the server", func(s *State) bool { return s.offersFor(s.currentFile().openFile).Links })
		for range 12 {
			d.Advance(extrasDelay + 1)
			d.Settle()
		}
		links := len(d.State().currentFile().extras.links)
		if silent == 2 && (links != 1 || asked.Load() != 3) || silent == 100 && (links != 0 || asked.Load() != extrasTries) {
			t.Errorf("%d times silent: asked %d times, %d links", silent, asked.Load(), links)
		}
	}
}
