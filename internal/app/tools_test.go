package app

import (
	"image/color"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/config"
)

func TestToolBarTogglesPanes(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	if !railClick(s, "files") || s.toolOn(toolFiles) {
		t.Fatal("Files button did not hide the files")
	}
	railClick(s, "files")
	if !s.toolOn(toolFiles) {
		t.Fatal("Files button did not show the files again")
	}
	railClick(s, "agents")
	if s.toolOn(toolAgents) {
		t.Fatal("Agents button did not hide the agents")
	}
	if s.toolClick(flatte.MouseEvent{Target: "tree:x"}) {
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
	railClick(s, "files") // hide
	if b = button(); b.Box.Fill != layout.FillNone {
		t.Fatalf("hidden Files button: %+v", b.Box)
	}
}

// railClick presses and releases side bar button id where it is.
func railClick(s *State, id string) bool {
	took := s.toolClick(flatte.MouseEvent{Target: toolPrefix + id})
	if s.railDrag.id != "" {
		s.dropRailButton(flatte.MouseEvent{}, flatte.Effects[State]{})
	}
	return took
}

// A side shows its open tools stacked: opening another tool there keeps
// the first.
func TestToolsStackOnASide(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.moveToolTo("agents", groupLeftTop, -1)
	if got := s.sidePanes(true, 160); len(got) != 2 || got[0] != "files" || got[1] != "agents" {
		t.Fatalf("left side shows %v, want files over agents", got)
	}
	if s.rightShown(160) {
		t.Fatal("the right side still shows a pane")
	}
	s.toggleTool("agents", flatte.Effects[State]{})
	if !s.toolOn(toolFiles) || s.toolOn(toolAgents) {
		t.Fatalf("hiding agents: files hidden %v, agents hidden %v", !s.toolOn(toolFiles), !s.toolOn(toolAgents))
	}
}

// Views are one surface, rounded all round; the editor's is square where
// its tabs stand on it. Headers have no fill of their own.
func TestViewsShareOneSurface(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	th := theme.Default()
	p := &th.Dark
	for name, pane := range map[string]layout.Node{"files": s.treePane(160, true), "agents": s.sessionsPane(160, true)} {
		c := pane.(layout.Col)
		if c.Box != s.paneBox() || c.Box.Fill != layout.FillShade || c.Box.Flat != layout.SideNone || c.Children[0].(layout.Row).Box.Fill != layout.FillNone {
			t.Errorf("%s: %+v", name, c.Box)
		}
	}
	editor := s.editorPane(true, p).(layout.Col)
	if surface := editor.Children[1].(layout.Col); surface.Box != s.underTabs() || s.underTabs().Fill != s.paneBox().Fill {
		t.Errorf("editor: %+v", surface.Box)
	}
	// The caret's line stands out from a translucent dark editor.
	s.settings.cfg.Appearance.Translucency = config.TranslucencyStrong
	if theme.Contrast(s.currentLine(p).(color.NRGBA), p.Chrome) <= theme.Contrast(p.CurrentLine, p.Chrome) {
		t.Error("the current line is no lighter on a translucent editor")
	}
	if l := &th.Light; s.currentLine(l) != color.Color(l.CurrentLine) {
		t.Error("the light current line changed")
	}
}
