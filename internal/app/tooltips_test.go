package app

import (
	"sort"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
)

// clickable reports a node the pointer can press: a button, or an
// interactive box with an ID.
func clickable(n layout.Node) (string, bool) {
	switch n := n.(type) {
	case layout.Button:
		return n.ID, n.ID != "" && !n.Disabled
	case layout.Row:
		return n.ID, n.ID != "" && n.Box.Interactive
	case layout.Col:
		return n.ID, n.ID != "" && n.Box.Interactive
	case layout.Label:
		return n.ID, n.ID != "" && n.Box.Interactive
	}
	return "", false
}

// hasWords reports text that says what n does (a label, a button's of
// more than a symbol or two).
func hasWords(n layout.Node) bool {
	switch n := n.(type) {
	case layout.Button:
		return len([]rune(strings.TrimSpace(n.Label))) > 3 // "Aa", ".*" are symbols
	case layout.Label:
		if n.Text != "" || len(n.Runs) > 0 {
			return true
		}
	case layout.Input:
		return true
	case layout.Scroll:
		return n.Child != nil && hasWords(n.Child)
	}
	if c, ok := n.(interface{ GetChildren() []layout.Node }); ok {
		for _, k := range c.GetChildren() {
			if hasWords(k) {
				return true
			}
		}
	}
	return false
}

func tooltipOf(n layout.Node) string {
	if t, ok := n.(interface{ GetTooltip() string }); ok {
		return t.GetTooltip()
	}
	switch n := n.(type) {
	case layout.Button:
		return n.Tooltip
	case layout.Row:
		return n.Tooltip
	case layout.Col:
		return n.Tooltip
	case layout.Label:
		return n.Tooltip
	}
	return ""
}

// untipped is every icon-only control in n with no tooltip, by ID.
func untipped(n layout.Node, out map[string]bool) {
	if id, ok := clickable(n); ok && !hasWords(n) && tooltipOf(n) == "" {
		out[id] = true
	}
	if s, ok := n.(layout.Scroll); ok && s.Child != nil {
		untipped(s.Child, out)
	}
	if c, ok := n.(interface{ GetChildren() []layout.Node }); ok {
		for _, k := range c.GetChildren() {
			untipped(k, out)
		}
	}
}

// Every icon-only control in the window says what it does on hover: the
// main window with a terminal, the replace bar, a diff, the changed files
// and Settings.
func TestIconControlsHaveTooltips(t *testing.T) {
	t.Parallel()
	missing := map[string]bool{}
	look := func(d *flatest.Driver[State]) {
		d.Settle()
		untipped(View(d.State(), flatte.RenderContext{Width: 160, Height: 50, Graphical: true}).Root, missing)
	}
	d, _ := editing(t, "long.txt")
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'f', Mod: flatte.ModAlt | flatte.ModSuper})
	look(d)
	d.Send(key(flatte.KeyEscape))
	withTerminal(t, d)
	look(d)
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: ',', Mod: flatte.ModSuper})
	look(d)

	root := gitWorkspace(t, map[string]string{"a.txt": numbered(10, nil)}, map[string]string{"a.txt": numbered(10, map[int]string{5: "five"})})
	g := openWorkspace(t, root, 160)
	openForDiff(t, g, "a.txt")
	look(g)
	g.Send(changedFilesKey)
	look(g)

	var ids []string
	for id := range missing {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if len(ids) > 0 {
		t.Errorf("icon-only controls without a tooltip: %q", ids)
	}
}
