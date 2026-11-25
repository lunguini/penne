package app

import (
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

func TestToolBarTogglesPanes(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	if !s.toolClick(toolPrefix+"files", flatte.Effects[State]{}) || !s.hideTree {
		t.Fatal("Files button did not hide the files")
	}
	s.toolClick(toolPrefix+"files", flatte.Effects[State]{})
	if s.hideTree {
		t.Fatal("Files button did not show the files again")
	}
	s.toolClick(toolPrefix+"agents", flatte.Effects[State]{})
	if !s.hideSessions {
		t.Fatal("Agents button did not hide the agents")
	}
	if s.toolClick("tree:x", flatte.Effects[State]{}) {
		t.Fatal("a non-tool press was taken")
	}
	// The bars list their side's tools, each selected while it shows.
	// One is a bare icon; while its pane shows, on the panes' shade.
	button := func() layout.Row { return s.toolBar(true).(layout.Col).Children[0].(layout.Row) }
	b := button()
	if b.ID != toolPrefix+"files" {
		t.Fatalf("left bar starts with %q", b.ID)
	}
	if icon := b.Children[0].(layout.Icon); b.Box.Fill != layout.FillShade || b.Box.Selected || icon.Style != subtle {
		t.Fatalf("shown Files button: %+v, icon %v", b.Box, icon.Style)
	}
	s.toolClick(toolPrefix+"files", flatte.Effects[State]{}) // hide
	if b = button(); b.Box.Fill != layout.FillNone {
		t.Fatalf("hidden Files button: %+v", b.Box)
	}
}

// A side shows one tool: opening another tool there hides the first.
func TestToolsShareASide(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	shown := false
	old := tools
	t.Cleanup(func() { tools = old })
	tools = append(append([]tool(nil), old...), tool{id: "outline", side: sideLeft,
		open:   func(*State) bool { return shown },
		toggle: func(*State, flatte.Effects[State]) { shown = !shown }})
	s.toggleTool("outline", flatte.Effects[State]{})
	if !shown || !s.hideTree {
		t.Fatalf("opening outline: shown %v, files hidden %v", shown, s.hideTree)
	}
	s.toggleTool("files", flatte.Effects[State]{})
	if shown || s.hideTree {
		t.Fatalf("opening files: outline shown %v, files hidden %v", shown, s.hideTree)
	}
	s.toggleTool("agents", flatte.Effects[State]{}) // another side: files stays
	if s.hideTree {
		t.Fatal("a right-side tool closed the left one")
	}
}

// Views are one surface, rounded all round; the editor's is square where
// its tabs stand on it. Headers have no fill of their own.
func TestViewsShareOneSurface(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	th := theme.Default()
	p := &th.Dark
	for name, pane := range map[string]layout.Node{"files": s.treePane(160, true, p), "agents": s.sessionsPane(160, true)} {
		c := pane.(layout.Col)
		if c.Box != paneBox || c.Box.Flat != layout.SideNone || c.Children[0].(layout.Row).Box.Fill != layout.FillNone {
			t.Errorf("%s: %+v", name, c.Box)
		}
	}
	editor := s.editorPane(true, p).(layout.Col)
	if surface := editor.Children[1].(layout.Col); surface.Box != underTabs || underTabs.Fill != paneBox.Fill {
		t.Errorf("editor: %+v", surface.Box)
	}
	// The caret's line stands out from a translucent dark editor.
	s.settings.cfg.Appearance.Translucent = true
	if theme.Contrast(s.currentLine(p), p.Chrome) <= theme.Contrast(p.CurrentLine, p.Chrome) {
		t.Error("the current line is no lighter on a translucent editor")
	}
	if l := &th.Light; s.currentLine(l) != l.CurrentLine {
		t.Error("the light current line changed")
	}
}
