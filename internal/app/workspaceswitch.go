package app

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/restore"
)

// The workspace switcher: the title bar's first control (the workspace's
// name, or its folder's), a popover listing the workspaces kept with
// their folders, the open one checked; Enter or a press opens one (the
// one left keeps its tabs, unsaved edits and terminals). Its chips make a
// new workspace, open or save a workspace file; a row's context menu
// renames it or takes it off the list.
const (
	idSpaceButton  = "space.button"
	idSpacePanel   = "space.panel"
	idSpaceQuery   = "space.query"
	idSpaceNew     = "space.new"
	idSpaceOpen    = "space.open"
	idSpaceSaveAs  = "space.saveAs"
	spaceRowPrefix = "space.row:"
	spaceRows      = 10
	spaceWidth     = 64
	spacePoints    = 440

	actSpaceOpen   = "space.openRow"
	actSpaceRename = "space.rename"
	actSpaceRemove = "space.remove"
)

type switcher struct {
	open    bool
	loading bool
	list    []restore.Info // the workspaces kept, most recent first
	query   flatui.TextField
	listScroll
}

// openSwitcher shows the switcher, reading the workspaces kept.
func (s *State) openSwitcher(fx flatte.Effects[State]) {
	if s.switcher.open {
		s.closeSwitcher()
		return
	}
	s.closeOverlay()
	s.switcher = switcher{open: true, list: s.switcher.list}
	s.refreshSwitcher(fx)
}

func (s *State) closeSwitcher() {
	s.cancelFieldPaste(&s.switcher.query)
	s.switcher.open = false
}

// refreshSwitcher reads the workspaces kept again, off the loop.
func (s *State) refreshSwitcher(fx flatte.Effects[State]) {
	dir := s.restore.dir
	if dir == "" {
		return
	}
	s.switcher.loading = true
	flatte.Latest(fx, "space.list", func(context.Context) ([]restore.Info, error) {
		return keptWorkspaces(dir), nil
	}, func(s *State, list []restore.Info, _ error) {
		s.switcher.loading = false
		s.switcher.list = list
		s.switcherClamp()
	})
}

// switcherChoices are the workspaces the filter keeps, the open one
// first (as it is now, though not yet saved), then as kept.
func (s *State) switcherChoices() []restore.Info {
	current := s.currentWorkspaceInfo()
	all := []restore.Info{current}
	for _, info := range s.switcher.list {
		if info.ID != current.ID {
			all = append(all, info)
		}
	}
	if s.noFolder {
		all = all[1:]
	}
	q := s.switcher.query.Value
	if q == "" {
		return all
	}
	keys := make([]string, len(all))
	for i, info := range all { // its name and its folders' names
		keys[i] = info.Title() + " " + filepath.Base(info.Root)
		for _, f := range info.Folders {
			keys[i] += " " + filepath.Base(f)
		}
	}
	var out []restore.Info
	for _, h := range fuzzy.Rank(q, keys, 0) {
		out = append(out, all[h.Index])
	}
	return out
}

// currentWorkspaceInfo is the open workspace as a list shows it.
func (s *State) currentWorkspaceInfo() restore.Info {
	info := restore.Info{ID: s.workspaceID(), Name: s.space.name, Root: s.rootAbs(), File: s.space.file}
	for _, f := range s.folders {
		info.Folders = append(info.Folders, f.path)
	}
	return info
}

func (s *State) switcherVisibleRows() int { return max(1, min(spaceRows, s.frameH-8)) }

func (s *State) switcherClamp() {
	n := len(s.switcherChoices())
	s.switcher.cursor = min(max(s.switcher.cursor, 0), max(n-1, 0))
	s.switcher.reveal(s.switcher.cursor, s.switcherVisibleRows())
}

func (s *State) switcherKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	sw := &s.switcher
	switch {
	case k.Key == flatte.KeyEscape:
		s.closeSwitcher()
	case k.Key == flatte.KeyEnter:
		s.switcherChoose(sw.cursor, fx)
	case k.Key == flatte.KeyUp || k.Key == flatte.KeyCharacter && k.Mod == flatte.ModCtrl && k.Rune == 'k':
		sw.move(-1, len(s.switcherChoices()))
		sw.reveal(sw.cursor, s.switcherVisibleRows())
	case k.Key == flatte.KeyDown || k.Key == flatte.KeyCharacter && k.Mod == flatte.ModCtrl && k.Rune == 'j':
		sw.move(1, len(s.switcherChoices()))
		sw.reveal(sw.cursor, s.switcherVisibleRows())
	default:
		before := sw.query.Value
		s.inputEvent(k, fx)
		if sw.query.Value != before {
			sw.cursor, sw.top = 0, 0
		}
	}
}

func (s *State) switcherMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	if m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown {
		s.switcher.wheel(m, len(s.switcherChoices()), s.switcherVisibleRows())
		return
	}
	if m.Button != flatte.MouseLeft || m.Action != flatte.MousePress {
		return
	}
	switch {
	case m.Target == idSpaceButton: // its button again: a toggle
		s.closeSwitcher()
	case m.Target == idSpaceQuery:
		s.inputEvent(m, fx)
	case m.Target == idSpaceNew:
		s.closeSwitcher()
		s.newWorkspaceDialog(fx)
	case m.Target == idSpaceOpen:
		s.closeSwitcher()
		s.openWorkspaceDialog(fx)
	case m.Target == idSpaceSaveAs:
		s.closeSwitcher()
		s.saveWorkspaceAsDialog(fx)
	case strings.HasPrefix(m.Target, spaceRowPrefix):
		if i, ok := listRowOf(m.Target, spaceRowPrefix); ok {
			s.switcherChoose(i, fx)
		}
	case strings.HasPrefix(m.Target, "space."):
	default:
		s.closeSwitcher()
	}
}

// switcherChoose opens the workspace of choice i.
func (s *State) switcherChoose(i int, fx flatte.Effects[State]) {
	choices := s.switcherChoices()
	if i < 0 || i >= len(choices) {
		return
	}
	s.closeSwitcher()
	s.openWorkspace(choices[i], fx)
}

// workspaceButton is the switcher's title bar button: in a window the
// workspace's mark and name and a small chevron, quiet as the branch's
// beside it; in a terminal its name.
func (s *State) workspaceButton(g bool) layout.Node {
	title := s.workspaceTitle()
	tip := s.tip("Workspace "+title+" ("+workspaceDetail(s.currentWorkspaceInfo())+"): switch, new, open, save as", mSwitchWorkspace)
	if !g { // a terminal's: the name alone, as before (a ▾ there reads as a fold)
		return layout.Label{NodeBase: layout.NodeBase{ID: idSpaceButton, Tooltip: tip, Box: layout.Box{Interactive: true}}, Text: title, Style: strong, Truncate: true}
	}
	box := layout.Box{Round: true, Interactive: true}
	if s.switcher.open {
		box.Fill = layout.FillPressed
	}
	return layout.Row{
		NodeBase: layout.NodeBase{ID: idSpaceButton, H: layout.ControlSize(), PadLeft: 1, PadRight: 1, Gap: 1, Tooltip: tip, Box: box},
		Align:    layout.AlignCenter,
		Children: []layout.Node{
			kit.Icon(workspaceIcon(s.currentWorkspaceInfo()), layout.ColorSecondary),
			layout.Label{Text: title, Style: strong, Truncate: true},
			layout.Icon{NodeBase: layout.NodeBase{W: layout.Points(10)}, Name: layout.IconChevronDown, Text: "▾", Style: subtle},
		},
	}
}

// switcherPanel is the switcher's popover.
func (s *State) switcherPanel(frameW int) layout.Node {
	sw := &s.switcher
	field := sw.query.Layout(idSpaceQuery, true)
	field.Placeholder = "Filter workspaces"
	field.W = layout.Grow(1)
	children := []layout.Node{layout.Row{NodeBase: layout.NodeBase{H: layout.ControlSize(), Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
		kit.Chip{ID: idSpaceNew, Text: "New Workspace…", Icon: layout.IconPlus, Glyph: "+"}.Layout(),
		layout.NewSpacer(),
		kit.Chip{ID: idSpaceOpen, Text: "Open…"}.Layout(),
		kit.Chip{ID: idSpaceSaveAs, Text: "Save As…"}.Layout(),
	}}}
	choices := s.switcherChoices()
	visible := s.switcherVisibleRows()
	start, end := sw.top, min(sw.top+visible, len(choices))
	current := s.workspaceID()
	rows := make([]kit.ListRow, 0, max(end-start, 0))
	for i := start; i < end; i++ {
		info := choices[i]
		row := kit.ListRow{ID: spaceRowPrefix + strconv.Itoa(i), Icon: workspaceIcon(info), Title: info.Title(), Detail: workspaceDetail(info),
			DetailKeepEnd: workspaceDetailEnd(info), Selected: i == sw.cursor, Active: true, Tooltip: workspaceTooltip(info)}
		if !s.noFolder && info.ID == current {
			row.Icon, row.Glyph = layout.IconCheck, "✓"
		}
		rows = append(rows, row)
	}
	empty := "No workspaces"
	if sw.query.Value != "" {
		empty = "No matching workspaces"
	}
	return kit.Popover{ID: idSpacePanel, Anchor: idSpaceButton, Width: popoverWidth(frameW, spaceWidth, 36).AtMost(spacePoints),
		Field: field, FieldIcon: layout.IconSearch, Inset: true, Children: children, Rows: rows, Empty: empty,
		Footer: s.switcherHint()}.Layout()
}

// workspaceTooltip lists a workspace's folders in full, and its file.
func workspaceTooltip(info restore.Info) string {
	lines := []string{tildePath(info.Root)}
	for _, f := range info.Folders {
		lines = append(lines, tildePath(f))
	}
	if info.File != "" {
		lines = append(lines, "Saved as "+tildePath(info.File))
	}
	return strings.Join(lines, "\n")
}

// switcherContextMenu is a row's: open, rename, take off the list (not
// the open one).
func (s *State) switcherContextMenu(target string) []flatte.MenuItem {
	i, ok := listRowOf(target, spaceRowPrefix)
	choices := s.switcherChoices()
	if !ok || i < 0 || i >= len(choices) {
		return nil
	}
	info := choices[i]
	remove := action(actSpaceRemove, info.ID, "Remove from List")
	remove.Disabled = info.ID == s.workspaceID()
	return []flatte.MenuItem{
		action(actSpaceOpen, info.ID, "Open"),
		action(actSpaceRename, info.ID, "Rename…"),
		menuSep,
		remove,
	}
}

// switcherAction does a row's context menu choice.
func (s *State) switcherAction(act, id string, fx flatte.Effects[State]) {
	var info restore.Info
	for _, c := range s.switcherChoices() {
		if c.ID == id {
			info = c
		}
	}
	if info.ID == "" {
		return
	}
	switch act {
	case actSpaceOpen:
		s.closeSwitcher()
		s.openWorkspace(info, fx)
	case actSpaceRename:
		s.askWorkspaceName(askWorkspaceName, id, nil)
	case actSpaceRemove:
		if id == s.workspaceID() || s.restore.dir == "" {
			return
		}
		if err := restore.Remove(s.restore.dir, id); err != nil {
			s.notice = "Could not remove the workspace: " + err.Error()
			return
		}
		s.notice = "Removed " + info.Title() + " from the list"
		if info.File != "" {
			s.notice += " (" + filepath.Base(info.File) + " stays)"
		}
		s.refreshSwitcher(fx)
	}
}

// switcherHint is the switcher's footer: where Enter opens a workspace.
func (s *State) switcherHint() string {
	if s.shell != nil && !s.noFolder {
		return "↩ open in a new tab"
	}
	return "↩ open · the one left keeps its tabs and terminals"
}
