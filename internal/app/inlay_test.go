package app

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// hintedSource is the fixture's hinted line: x's type after it, greet's
// parameter name before its argument.
const hintedSource = "\tx := greet(\"hi\")"

func inlayFixture(t *testing.T) string {
	t.Helper()
	return restoreRoot(t, map[string]string{
		"go.mod":  "module example.com/fixture\n\ngo 1.26.0\n",
		"main.go": "package main\n\nfunc greet(name string) string { return name }\n\nfunc main() {\n" + hintedSource + "\n\t_ = x\n}\n",
	})
}

// inlayServer answers its first request with the two hints on line 5 and
// later ones with none; it counts the requests.
func inlayServer() (*lsptest.Server, *atomic.Int32) {
	fake := lsptest.New()
	var asked atomic.Int32
	yes := true
	fake.InlayHints = func(context.Context, *protocol.InlayHintParams) ([]protocol.InlayHint, error) {
		if asked.Add(1) > 1 {
			return []protocol.InlayHint{}, nil
		}
		return []protocol.InlayHint{
			{Position: protocol.Position{Line: 5, Character: 2}, Label: protocol.String("string"), Kind: protocol.InlayHintKindType, PaddingLeft: &yes},
			{Position: protocol.Position{Line: 5, Character: 12}, Label: protocol.String("name:"), Kind: protocol.InlayHintKindParameter, PaddingRight: &yes},
		}, nil
	}
	return fake, &asked
}

// inlaysShown opens main.go under fake and waits for the hints the first
// request brings.
func inlaysShown(t *testing.T, fake *lsptest.Server) (*flatest.Driver[State], *openFile) {
	t.Helper()
	d := launch(t, inlayFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	d.Advance(inlayDelay + 1)
	waitFor(t, d, "the hints", func(s *State) bool { return len(f.inlays.lines[5].hints) == 2 })
	return d, f
}

// The visible lines' hints are asked for once the view rests and drawn in
// the line; the source does not hold them: a click on one puts the caret
// at its place, the caret steps over it, copying leaves it out.
func TestInlayHintsShowWithoutBeingText(t *testing.T) {
	t.Parallel()
	fake, asked := inlayServer()
	d, f := inlaysShown(t, fake)
	s := d.State()
	if !strings.Contains(frameText(d.Frame()), `x string := greet(name: "hi")`) {
		t.Fatalf("the hints are not drawn in the line:\n%s", frameText(d.Frame()))
	}
	if f.doc.Line(5) != hintedSource {
		t.Fatalf("the source holds a hint: %q", f.doc.Line(5))
	}
	// A click on "string" lands at x's end, where the hint is.
	x, y := textPos(t, d, "string :=", 0, 0, 1000)
	clickXY(d, x+2, y)
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 5, Col: 2}) {
		t.Fatalf("a click on the hint put the caret at %+v", got)
	}
	// The caret shows before the hint and → steps over it to the space.
	v := s.paneView(s.pane)
	cx, _, _ := v.cellOf(buffer.Pos{Line: 5, Col: 2})
	nx, _, _ := v.cellOf(buffer.Pos{Line: 5, Col: 3})
	if nx-cx != len(" string")+1 {
		t.Fatalf("the hint takes %d cells, want %d", nx-cx-1, len(" string"))
	}
	d.Send(key(flatte.KeyRight))
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 5, Col: 3}) {
		t.Fatalf("→ went to %+v", got)
	}
	// Selecting the line and copying gives the source.
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 5}, false)
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 5, Col: len(hintedSource)}, true)
	if got := s.currentFile().doc.SelectedText(); got != hintedSource {
		t.Fatalf("selected %q", got)
	}
	if n := asked.Load(); n != 1 {
		t.Fatalf("asked %d times for one view", n)
	}
}

// Typing moves the hints with the text until the next answer: a hint after
// the edit shifts by it, one at the caret goes on after what is typed. Up
// and down keep the column as shown.
func TestInlayHintsFollowEdits(t *testing.T) {
	t.Parallel()
	fake, asked := inlayServer()
	d, f := inlaysShown(t, fake)
	s := d.State()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 5, Col: 2}, false)
	typeText(d, "yz")
	if got := frameText(d.Frame()); !strings.Contains(got, `xyz string := greet(name: "hi")`) {
		t.Fatalf("the hints did not follow the typing:\n%s", got)
	}
	if hints := f.inlays.lines[5].hints; hints[0].col != 4 || hints[1].col != 14 {
		t.Fatalf("hints at %+v", hints)
	}
	// ↑ from after "xyz " keeps the column as shown: past the hint, at the
	// end of "func main() {" (its 13th column), not its 6th.
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 5, Col: 5}, false)
	d.Send(key(flatte.KeyUp))
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 4, Col: 13}) {
		t.Fatalf("↑ went to %+v", got)
	}
	// After the pause the server is asked again (and says there are none).
	d.Advance(inlayDelay + 1)
	waitFor(t, d, "the second answer", func(*State) bool { return asked.Load() == 2 && len(f.inlays.lines) == 0 })
	if strings.Contains(frameText(d.Frame()), "name:") {
		t.Fatal("a hint the server no longer gives is still drawn")
	}
}

// Editor ▸ Inlay hints chooses the kinds: Types shows only the type, Off
// none, and with Off nothing is asked.
func TestInlayHintsSetting(t *testing.T) {
	t.Parallel()
	fake, asked := inlayServer()
	d, _ := inlaysShown(t, fake)
	s := d.State()
	s.settings.cfg.Editor.InlayHints = config.InlayTypes
	if got := frameText(d.Frame()); !strings.Contains(got, `x string := greet("hi")`) {
		t.Fatalf("Types shows:\n%s", got)
	}
	s.settings.cfg.Editor.InlayHints = config.InlayParameters
	if got := frameText(d.Frame()); !strings.Contains(got, `x := greet(name: "hi")`) {
		t.Fatalf("Parameter names shows:\n%s", got)
	}
	s.settings.cfg.Editor.InlayHints = config.InlayOff
	if got := frameText(d.Frame()); !strings.Contains(got, hintedSource[1:]) {
		t.Fatalf("Off shows:\n%s", got)
	}
	typeText(d, "y")
	d.Advance(inlayDelay + 1)
	d.Settle()
	if n := asked.Load(); n != 1 {
		t.Fatalf("asked %d times with hints off", n)
	}
}

// A server's refresh asks again for the lines in view.
func TestInlayHintsRefresh(t *testing.T) {
	t.Parallel()
	fake, asked := inlayServer()
	d, f := inlaysShown(t, fake)
	if err := fake.RefreshInlayHints(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, d, "the refresh", func(*State) bool { return f.inlays.asked == "" })
	d.Advance(inlayDelay + 1)
	waitFor(t, d, "the second answer", func(*State) bool { return asked.Load() == 2 && len(f.inlays.lines) == 0 })
}
