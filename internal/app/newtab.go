package app

import (
	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// The new window tab: ⌘T outside a terminal, File ▸ New Tab and the
// header's "+" open a tab with no workspace (State.newTab), whose editor area
// is a picker: Open Folder…, Open Workspace…, and the recent workspaces
// (the welcome's rows). Picking a workspace turns the tab into it, or goes
// to the tab it is open in and closes this one (Shell.openWorkspace); a
// file opened without picking makes it the light editor (openLight). Esc
// and ⌘W close it. Clone Repository… comes later.

// newTabRecentRows is how many recent workspaces the picker lists.
const newTabRecentRows = 10

// onNewTab reports whether this window is a new tab still: no workspace
// and no light editor yet.
func (s *State) onNewTab() bool { return s.newTab && s.noFolder && !s.light }

// idle reports whether this window has nothing in it: no workspace, files
// or terminals, so it is only a place to open one.
func (s *State) idle() bool {
	return s.noFolder && !s.light && len(s.files) == 0 && len(s.terms.list) == 0
}

// newTabPage is the picker, width cells wide.
func (s *State) newTabPage(g bool, width int) layout.Node {
	workspace := layout.Button{NodeBase: layout.NodeBase{ID: idOnboardWorkspace}, Label: s.tip("Open Workspace…", mOpenWorkspace)}
	page := layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 2, Pad: 2}, Children: []layout.Node{
		layout.Label{Text: "New Tab", Style: layout.TextStyle{Role: layout.TextPageTitle}},
		layout.Label{Text: "Open a workspace or a folder in this tab. A file opened without one goes to the light editor. Esc closes the tab.", Style: layout.TextStyle{Role: layout.TextMeta}, Wrap: true},
		s.startSection(workspace),
		s.recentSection(newTabRecentRows),
	}}
	return s.startPage(g, width, page)
}

// newTabKey handles a key on the picker: ↑ and ↓ move over the recent
// workspaces, Enter opens the one marked, Esc closes the tab. It reports
// whether the key was the picker's.
func (s *State) newTabKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	if !s.onNewTab() || s.onboard.shown || s.focused() != PaneEditor || s.currentFile().path != "" || k.Mod != 0 {
		return false
	}
	o := &s.onboard
	n := min(len(o.recent), newTabRecentRows)
	switch k.Key {
	case flatte.KeyEscape:
		s.requestLeave("closing", fx)
	case flatte.KeyUp:
		o.pick = max(o.pick-1, 0)
	case flatte.KeyDown:
		o.pick = max(min(o.pick+1, n-1), 0)
	case flatte.KeyEnter:
		if o.pick < n {
			s.openWorkspace(o.recent[o.pick], fx)
		}
	default:
		return false
	}
	return true
}

// newTabView is a new tab's frame below the overlays: the title bar, the
// picker in the editor area and the status bar; no side bars or tools, as
// there is no workspace for them.
func (s *State) newTabView(ctx flatte.RenderContext, g bool, pal *theme.Palette) []layout.Node {
	return s.panesOnlyView(s.header(g, ctx.FullScreen), ctx, g, pal)
}
