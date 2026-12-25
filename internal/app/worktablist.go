package app

import (
	"slices"
	"strconv"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
)

// The list of all a window's workspaces: a button after the tabs, there only
// while the strip scrolls, says how many there are and drops the list, the
// one shown checked. (The switcher lists the workspaces kept, open or not;
// a terminal shows one workspace, with no tabs.)
const (
	idWorkListButton  = idWorkTabs + ".all"
	idWorkListPanel   = "worklist.panel"
	workListRowPrefix = "worklist.row:" // and the place in nativeWindow.spaces
	workListRows      = 12
	workListWidth     = 36
	workListPoints    = 260
)

type workList struct {
	open bool
	listScroll
}

// workListButton is the count and a chevron.
func (s *State) workListButton() layout.Node {
	n := strconv.Itoa(len(s.workTabs()))
	return withLabel(titleButton(idWorkListButton, layout.IconNone, n, "All workspaces", s.workList.open, kit.MenuChevron(s.workList.open, layout.ColorSecondary)), "All workspaces, "+n)
}

// withLabel is a title bar button of words with a screen reader's name.
func withLabel(button layout.Node, label string) layout.Node {
	row := button.(layout.Row)
	row.Access.Label = label
	row.Children = row.Children[1:] // the icon it has none of
	return row
}

func (s *State) workListVisible() int { return s.popoverRows(workListRows, 1) }

// toggleWorkList shows the list with the shown workspace picked, or closes it.
func (s *State) toggleWorkList() {
	if s.workList.open {
		s.workList.open = false
		return
	}
	s.closeOverlay()
	s.workList = workList{open: true}
	s.workList.cursor = max(slices.Index(s.workTabs(), s.shownWorkTab()), 0)
	s.workList.reveal(s.workList.cursor, s.workListVisible())
}

// shownWorkTab is the ID this workspace has in its window ("" in none).
func (s *State) shownWorkTab() string {
	if s.shell == nil {
		return ""
	}
	if w := s.shell.windowOf(s); w != nil {
		return w.id
	}
	return ""
}

// chooseWorkTab closes the list and shows its workspace i; the strip then
// scrolls to its tab (revealWorkTab).
func (s *State) chooseWorkTab(i int) {
	s.workList.open = false
	if tabs := s.workTabs(); i >= 0 && i < len(tabs) {
		s.shell.front(s.shell.windows[tabs[i]])
	}
}

func (s *State) workListKey(k flatte.KeyEvent, _ flatte.Effects[State]) {
	l, count := &s.workList, len(s.workTabs())
	n, ok := listStep(k, s.workListVisible())
	switch {
	case ok:
	case k.Key == flatte.KeyHome:
		n = -count
	case k.Key == flatte.KeyEnd:
		n = count
	case k.Key == flatte.KeyEnter:
		s.chooseWorkTab(l.cursor)
		return
	case k.Key == flatte.KeyEscape:
		l.open = false
		return
	}
	l.move(n, count)
	l.reveal(l.cursor, s.workListVisible())
}

func (s *State) workListMouse(m flatte.MouseEvent, _ flatte.Effects[State]) {
	if s.workList.wheel(m, len(s.workTabs()), s.workListVisible()) || m.Action != flatte.MousePress || m.Button != flatte.MouseLeft {
		return
	}
	if i, ok := listRowOf(m.Target, workListRowPrefix); ok {
		s.chooseWorkTab(i)
	} else if m.Target != idWorkListPanel { // the button too: a toggle
		s.workList.open = false
	}
}

func (s *State) workListPanel(frameW int) layout.Node {
	l, tabs := &s.workList, s.workTabs()
	first := min(l.top, len(tabs))
	end := min(first+s.workListVisible(), len(tabs))
	rows := make([]kit.ListRow, 0, end-first)
	for i := first; i < end; i++ {
		w := s.shell.windows[tabs[i]]
		row := kit.ListRow{ID: workListRowPrefix + strconv.Itoa(i), Title: s.shell.workTabName(s.shell.nativeOf(w), w), Icon: layout.IconFolder, Selected: i == l.cursor, Active: true}
		if !w.s.noFolder {
			info := w.s.currentWorkspaceInfo()
			row.Icon, row.Tooltip = workspaceIcon(info), w.s.workspaceTooltip(info) // two of one name have their folders in it
		}
		if w.s == s {
			row.Icon, row.Glyph = layout.IconCheck, "✓"
		} else if w.s.waitsForUser() { // as on its tab
			row.Icon, row.IconColor = layout.IconSparkle, layout.ColorWarning
			row.Tooltip += "\nAn agent waits for you"
		}
		rows = append(rows, row)
	}
	return kit.Popover{ID: idWorkListPanel, Anchor: idWorkListButton, Width: popoverWidth(frameW, workListWidth, 30).AtMost(workListPoints), Rows: rows}.Layout()
}
