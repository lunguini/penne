package app

import (
	"testing"

	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// Every side pane's body takes the design's pane inset, so its first row
// sits as far below the pane header as from the pane's sides.
func TestPaneBodiesTakeThePaneInset(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	th := theme.Default()
	p := &th.Dark
	for name, pane := range map[string]layout.Node{
		"files":  s.treePane(120, true, p),
		"agents": s.sessionsPane(120, false),
	} {
		col := pane.(layout.Col)
		if len(col.Children) != 2 {
			t.Fatalf("%s: %d children, want header and body", name, len(col.Children))
		}
		if body := col.Children[1].(layout.Col); !body.PanePadding {
			t.Errorf("%s body %+v, want PanePadding", name, body.NodeBase)
		}
	}
}
