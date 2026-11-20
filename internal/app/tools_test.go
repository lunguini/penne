package app

import (
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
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
	// Each sits on the glass surface, readable over the translucency; the
	// shown one is opaque with an accent icon, never a blue fill.
	left := s.toolBar(true).(layout.Col)
	button := left.Children[0].(layout.Row)
	if button.ID != toolPrefix+"files" {
		t.Fatalf("left bar starts with %q", button.ID)
	}
	icon := button.Children[0].(layout.Icon)
	if button.Box.Fill != layout.FillContent || button.Box.Selected || icon.Style.Color != layout.ColorAccent {
		t.Fatalf("shown Files button: fill %v selected %v icon %v", button.Box.Fill, button.Box.Selected, icon.Style.Color)
	}
	s.toolClick(toolPrefix+"files", flatte.Effects[State]{}) // hide
	button = s.toolBar(true).(layout.Col).Children[0].(layout.Row)
	if button.Box.Fill != layout.FillGlass {
		t.Fatalf("hidden Files button fill %v, want glass", button.Box.Fill)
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
