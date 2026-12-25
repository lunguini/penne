package app

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/restore"
)

// Workspace tabs: a native window (nativeWindow) shows one of its
// workspaces, and with more than one its header has a tab for each. The
// shown one's tab holds the header's own controls (the project, the branch);
// the others are a name. The tabs are the shell's: it answers the pointer on
// them (tabMouse) before the shown workspace hears of it.
const (
	idWorkTabs        = "wtabs"
	idWorkTabsView    = idWorkTabs + ".view"
	idWorkTabsContent = idWorkTabs + ".content"
	idWorkTabNew      = idWorkTabs + ".new"
	workTabPrefix     = "wtab:"
	workTabClose      = "wtabx:"
	// shownPrefix names whose frame it is (shellView).
	shownPrefix = "wtabs.shown:"

	actWorkTabClose  = "worktab.close"
	actWorkTabOthers = "worktab.closeOthers"
	actWorkTabOut    = "worktab.newWindow"
	actWorkTabTo     = "worktab.toWindow"
)

// The least a tab shows of itself before the strip scrolls, and the most of
// a name, in columns.
const (
	workTabCols      = 13
	shownWorkTabCols = 32
	workTabNameCols  = 28
	workTabGap       = 5  // points between two tabs
	workTabPad       = 18 // points at either end of a quiet tab: the close action's place
	workTabRule      = 14 // points tall, the hairline between two quiet tabs
	workTabRoom      = 24
)

// nativeWindow is a window of the system's: the workspaces in it, in the
// order of their tabs, and the one it shows. The shown one gets the window's
// events and is drawn; the others work on.
type nativeWindow struct {
	id           string
	spaces       []string // their IDs (Shell.windows)
	shown        string
	openW, openH int // its size in cells as it opens
	cols, rows   int // its size as the host last said

	strip tabScroll // where the tabs are scrolled to
	hover string    // the tab under the pointer ("" may be one: over)
	over  bool
	drag  workTabDrag
	// pressed is the workspace a button went down in, which hears of the
	// drag and the release although another shows meanwhile (nil: none).
	pressed *shellWindow
}

// workTabDrag is a tab held: a click until it has moved, then a drag to
// another place in the strip (slot) or out of the header (out).
type workTabDrag struct {
	hold  pointerHold
	id    string
	press flatte.MouseEvent // the press, for the header's control under it
	inner bool              // the shown tab was pressed: its controls get the click
	rect  layout.Rect
	x, y  float64
	slot  int
	out   bool
}

func (d workTabDrag) moving() bool { return d.hold.held && d.hold.moved }

// newID is an ID no window has had.
func (sh *Shell) newID() string {
	sh.next++
	return "w" + strconv.Itoa(sh.next)
}

// order is the workspaces open, window by window, in the order of their tabs.
func (sh *Shell) order() []string {
	var ids []string
	for _, n := range sh.natives {
		ids = append(ids, n.spaces...)
	}
	return ids
}

// native is the native window id (nil: none).
func (sh *Shell) native(id string) *nativeWindow {
	for _, n := range sh.natives {
		if n.id == id {
			return n
		}
	}
	return nil
}

// nativeOf is the native window w is in.
func (sh *Shell) nativeOf(w *shellWindow) *nativeWindow {
	for _, n := range sh.natives {
		if w != nil && slices.Contains(n.spaces, w.id) {
			return n
		}
	}
	return nil
}

// shownIn is the workspace native window id shows (nil: no such window).
func (sh *Shell) shownIn(id string) *shellWindow {
	if n := sh.native(id); n != nil {
		return sh.windows[n.shown]
	}
	return nil
}

// addNative is a new native window with nothing in it yet. The app's main
// window is used again when it is free: it has the header's look and keeps
// its place.
func (sh *Shell) addNative(w, h int) *nativeWindow {
	n := &nativeWindow{openW: w, openH: h}
	if sh.native("") != nil {
		n.id = sh.newID()
	}
	sh.natives = append(sh.natives, n)
	return n
}

// show makes w the workspace its window shows; the keyboard stays with the
// window that has it.
func (sh *Shell) show(w *shellWindow) {
	n := sh.nativeOf(w)
	if n == nil || n.shown == w.id {
		return
	}
	if slices.Contains(n.spaces, sh.key) {
		sh.key = w.id
	}
	if old := sh.windows[n.shown]; old != nil {
		old.s.workList.open = false // another way to a tab was taken
	}
	n.shown = w.id
}

// front shows w and brings its window to the front with the keyboard.
func (sh *Shell) front(w *shellWindow) {
	sh.show(w)
	sh.key = w.id
	if n := sh.nativeOf(w); n != nil {
		sh.fx.FocusWindow(n.id)
	}
}

// comeForward brings the workspace to the front: it asks something, or was
// gone to from another.
func (s *State) comeForward() {
	if s.shell == nil {
		return
	}
	if w := s.shell.windowOf(s); w != nil {
		s.shell.front(w)
	}
}

// leaveNative takes w out of its window, which shows the next tab, or the
// one w was opened from while it is a new tab still; the last one takes the
// window with it.
func (sh *Shell) leaveNative(w *shellWindow) {
	n := sh.nativeOf(w)
	if n == nil {
		return
	}
	i := slices.Index(n.spaces, w.id)
	n.spaces = slices.Delete(n.spaces, i, i+1)
	if len(n.spaces) == 0 {
		sh.natives = slices.DeleteFunc(sh.natives, func(o *nativeWindow) bool { return o == n })
		return
	}
	if n.shown != w.id {
		return
	}
	n.shown = n.spaces[min(i, len(n.spaces)-1)]
	if w.s.onNewTab() && slices.Contains(n.spaces, w.opener) {
		n.shown = w.opener
	}
}

// moveOut gives w a window of its own.
func (sh *Shell) moveOut(w *shellWindow) {
	n := sh.nativeOf(w)
	if n == nil || len(n.spaces) < 2 {
		return
	}
	key := sh.key == w.id || slices.Contains(n.spaces, sh.key)
	sh.leaveNative(w)
	own := sh.addNative(w.s.frameW, w.s.frameH)
	own.spaces, own.shown = []string{w.id}, w.id
	if key {
		sh.front(w)
	}
}

// ownWindow gives a tab that became the light editor its own window.
func (s *State) ownWindow() {
	if s.shell != nil {
		s.shell.moveOut(s.shell.windowOf(s))
	}
}

// moveTo makes w the last tab of window to, and shows it there.
func (sh *Shell) moveTo(w *shellWindow, to *nativeWindow) {
	if to == nil || w == nil || slices.Contains(to.spaces, w.id) {
		return
	}
	sh.leaveNative(w)
	to.spaces = append(to.spaces, w.id)
	sh.front(w)
}

// tabbed are the native windows with workspaces: all but the light editor's.
func (sh *Shell) tabbed() []*nativeWindow {
	return slices.DeleteFunc(slices.Clone(sh.natives), func(n *nativeWindow) bool { return sh.windows[n.shown].s.light })
}

// mergeAll brings every workspace into the window in front.
func (sh *Shell) mergeAll() {
	all := sh.tabbed()
	if len(all) < 2 {
		return
	}
	to := all[0]
	if n := sh.nativeOf(sh.keyWindow()); slices.Contains(all, n) {
		to = n
	}
	shown := sh.windows[to.shown]
	for _, n := range all {
		if n == to {
			continue
		}
		for _, id := range slices.Clone(n.spaces) {
			sh.moveTo(sh.windows[id], to)
		}
	}
	sh.front(shown)
}

// stepWorkTab shows the workspace d tabs along in s's window, wrapping.
func (sh *Shell) stepWorkTab(s *State, d int) {
	w := sh.windowOf(s)
	if n := sh.nativeOf(w); n != nil {
		at := slices.Index(n.spaces, w.id) + d + len(n.spaces)
		sh.front(sh.windows[n.spaces[at%len(n.spaces)]])
	}
}

// requestClose closes w's tab, asking first as closing a window does.
func (sh *Shell) requestClose(w *shellWindow) {
	if w != nil {
		w.s.requestLeave("closing", w.fx)
	}
}

// closeOthers closes the other tabs of w's window one after another: the
// next once the one before has gone (left).
func (sh *Shell) closeOthers(w *shellWindow) {
	if n := sh.nativeOf(w); n != nil {
		sh.front(w)
		sh.closing = slices.DeleteFunc(slices.Clone(n.spaces), func(id string) bool { return id == w.id })
		sh.closeNext()
	}
}

// closeWindow closes window n: its tabs one after another, and with the last
// of them the window. Cancel at one keeps it and the rest.
func (sh *Shell) closeWindow(n *nativeWindow) {
	sh.closing = slices.Clone(n.spaces)
	sh.closeNext()
}

func (sh *Shell) closeNext() {
	for len(sh.closing) > 0 {
		w := sh.windows[sh.closing[0]]
		sh.closing = sh.closing[1:]
		if w == nil {
			continue
		}
		sh.requestClose(w) // left goes on with the rest
		if sh.windows[w.id] == w {
			sh.show(w) // it asks, or waits for a save and says so
		}
		return
	}
}

// settleNatives sends the shown workspaces the size their window has, which
// they did not hear of while hidden, before they are drawn.
func (sh *Shell) settleNatives() {
	for _, n := range slices.Clone(sh.natives) {
		if w := sh.windows[n.shown]; w != nil && w.started && n.cols > 0 && (w.s.frameW != n.cols || w.s.frameH != n.rows) {
			Handle(w.s, flatte.ResizeEvent{Width: n.cols, Height: n.rows}, w.fx)
		}
	}
}

// windowsOpen are the workspaces open, as the next launch is to open them.
// A window showing a New Tab or the Welcome, which are not kept, shows the
// folder tab nearest it: the first after it, else the last before.
func (sh *Shell) windowsOpen() []restore.Window {
	var out []restore.Window
	for _, n := range sh.natives {
		var win restore.Window
		at, after, before := slices.Index(n.spaces, n.shown), "", ""
		for i, id := range n.spaces {
			s := sh.windows[id].s
			if s.noFolder {
				continue
			}
			win.Open = append(win.Open, s.workspaceID())
			switch {
			case i == at:
				win.Shown = s.workspaceID()
			case i > at && after == "":
				after = s.workspaceID()
			case i < at:
				before = s.workspaceID()
			}
		}
		if len(win.Open) > 0 {
			if win.Shown == "" {
				win.Shown = after
				if after == "" {
					win.Shown = before
				}
			}
			out = append(out, win)
		}
	}
	return out
}

// --- the pointer ---

// workTabOf is the workspace whose tab or close action target is.
func workTabOf(target string) (id string, onClose, ok bool) {
	if id, ok = strings.CutPrefix(target, workTabPrefix); ok {
		return id, false, true
	}
	id, ok = strings.CutPrefix(target, workTabClose)
	return id, ok, ok
}

// mouse gives m to the tabs, else to the workspace it is over; a drag and
// its release go to the one it began in.
func (sh *Shell) mouse(m flatte.MouseEvent) {
	n := sh.native(m.Window)
	if n == nil || sh.tabMouse(n, m) {
		return
	}
	w := sh.windows[n.shown]
	if p := n.pressed; p != nil && sh.windows[p.id] == p && (m.Action == flatte.MouseRelease || m.Action == flatte.MouseMotion && m.Button != flatte.MouseNone) {
		w = p
	}
	switch {
	case m.Action == flatte.MouseRelease:
		n.pressed = nil
	case m.Action == flatte.MousePress && !isWheel(m.Button) && m.Button != flatte.MouseWheelLeft && m.Button != flatte.MouseWheelRight:
		n.pressed = w
	}
	if w != nil {
		Handle(w.s, m, w.fx)
	}
}

// tabMouse handles m when it is the tabs'; the shown tab's controls are
// clicked on release, as a press may begin a drag of the tab.
func (sh *Shell) tabMouse(n *nativeWindow, m flatte.MouseEvent) bool {
	id, onClose, onTab := workTabOf(m.Target)
	if m.Action == flatte.MouseMotion {
		n.hover, n.over = id, onTab
	}
	if n.drag.hold.held {
		return sh.dragWorkTab(n, m)
	}
	if m.Action != flatte.MousePress {
		return false
	}
	many := len(n.spaces) > 1
	if many && !onTab && (m.Target == idSpaceButton || m.Target == idBranchButton) {
		id, onTab = n.shown, true
	}
	switch m.Button {
	case flatte.MouseWheelUp, flatte.MouseWheelDown, flatte.MouseWheelLeft, flatte.MouseWheelRight:
		if !many || !onTab && !strings.HasPrefix(m.Target, idWorkTabs) {
			return false
		}
		rects := sh.windows[n.shown].s.rects
		n.strip.by(m, rects[idWorkTabsView], rects[idWorkTabsContent])
		return true
	case flatte.MouseLeft, flatte.MouseMiddle:
	default:
		return false
	}
	w := sh.windows[id]
	switch {
	case m.Target == idWorkTabNew:
		if m.Button == flatte.MouseLeft {
			sh.newTab(sh.windows[n.shown].s)
		}
		return true
	case !onTab || w == nil:
		return false
	case onClose || m.Button == flatte.MouseMiddle:
		sh.requestClose(w)
		return true
	}
	x, y := m.Point()
	n.drag = workTabDrag{id: id, press: m, inner: id == n.shown, x: x, y: y}
	if r, ok := sh.windows[n.shown].s.rects[workTabPrefix+id]; ok {
		n.drag.rect = r
	}
	n.drag.hold.press(m, moveDragThreshold)
	sh.front(w)
	return true
}

// dragWorkTab follows the tab held, and drops it on release.
func (sh *Shell) dragWorkTab(n *nativeWindow, m flatte.MouseEvent) bool {
	d := &n.drag
	w := sh.windows[d.id]
	switch {
	case w == nil || !slices.Contains(n.spaces, d.id):
		n.drag = workTabDrag{} // it closed or moved meanwhile
		return false
	case m.Action == flatte.MouseMotion && m.Button != flatte.MouseLeft:
		n.drag = workTabDrag{} // released where the window did not hear of it
		return false
	case m.Action == flatte.MouseMotion:
		if d.hold.move(m) {
			d.x, d.y = m.Point()
			d.slot, d.out = sh.workTabDrop(n, d.x, d.y)
		}
	case m.Action == flatte.MouseRelease:
		drop := *d
		n.drag = workTabDrag{}
		switch {
		case m.Cancel:
		case drop.hold.moved && drop.out:
			sh.moveOut(w)
		case drop.hold.moved:
			n.moveTab(drop.id, drop.slot)
		case drop.inner:
			Handle(w.s, drop.press, w.fx)
			Handle(w.s, m, w.fx)
		}
	}
	return true
}

// workTabDrop is where a tab dropped at x, y (in cells) goes: before which
// tab, or out of the header.
func (sh *Shell) workTabDrop(n *nativeWindow, x, y float64) (slot int, out bool) {
	s := sh.windows[n.shown].s
	below := 1.0
	if s.line > 0 {
		below = TitleBarPoints / s.line
	}
	if y < -1 || y > below+1 || x < -2 || x > float64(s.frameW)+2 {
		return 0, true
	}
	for i, id := range n.spaces {
		if r, ok := s.rects[workTabPrefix+id]; ok && x < float64(r.X)+float64(r.W)/2 {
			return i, false
		}
	}
	return len(n.spaces), false
}

// moveTab puts tab id before the one at slot.
func (n *nativeWindow) moveTab(id string, slot int) {
	at := slices.Index(n.spaces, id)
	if at < 0 {
		return
	}
	if slot > at {
		slot--
	}
	n.spaces = slices.Insert(slices.Delete(n.spaces, at, at+1), min(slot, len(n.spaces)-1), id)
}

// revealWorkTab scrolls the strip to the shown tab.
func (sh *Shell) revealWorkTab(n *nativeWindow) {
	rects := sh.windows[n.shown].s.rects
	id := workTabPrefix + n.shown
	if r, ok := rects[id]; ok {
		n.strip.reveal(id, r, rects[idWorkTabsView], rects[idWorkTabsContent])
	}
}

// --- menus and commands ---

// workTabMenu is a tab's context menu (nil: target is no tab).
func (sh *Shell) workTabMenu(n *nativeWindow, target string) []flatte.MenuItem {
	id, _, ok := workTabOf(target)
	if !ok && (target == idSpaceButton || target == idBranchButton) && len(sh.windows) > 1 {
		id, ok = n.shown, true
	}
	w := sh.windows[id]
	if !ok || w == nil || w.s.light {
		return nil
	}
	others, out := action(actWorkTabOthers, id, "Close Others"), action(actWorkTabOut, id, "Move to New Window")
	others.Disabled, out.Disabled = len(n.spaces) < 2, len(n.spaces) < 2
	items := []flatte.MenuItem{action(actWorkTabClose, id, "Close"), others, menuSep, out}
	var to []flatte.MenuItem
	for _, o := range sh.tabbed() {
		if o == n {
			continue
		}
		label := sh.workTabName(o, sh.windows[o.shown])
		if more := len(o.spaces) - 1; more > 0 {
			label += " and " + strconv.Itoa(more) + " more"
		}
		to = append(to, action(actWorkTabTo, id+"\x00"+o.id, label))
	}
	if len(to) > 0 {
		items = append(items, flatte.MenuItem{Label: "Move to Window", Items: to})
	}
	if !w.s.noFolder {
		items = append(items, menuSep, action(actCopy, w.s.rootAbs(), "Copy Path"))
	}
	return items
}

// workTabAct does a tab's context menu choice; false: id is no such.
func (sh *Shell) workTabAct(id string) bool {
	act, arg, _ := strings.Cut(id, actSep)
	arg, to, _ := strings.Cut(arg, "\x00")
	w := sh.windows[arg]
	switch act {
	case actWorkTabClose:
		sh.requestClose(w)
	case actWorkTabOthers:
		sh.closeOthers(w)
	case actWorkTabOut:
		sh.moveOut(w)
	case actWorkTabTo:
		sh.moveTo(w, sh.native(to))
	default:
		return false
	}
	return true
}

// workTabCommands are the commands about workspace tabs, which only a host
// with windows has.
var workTabCommands = []string{mNextWorkTab, mPrevWorkTab, mCloseWorkTab, mMoveWorkTabOut, mMergeWindows}

// workTabCommand runs one of them in s's window.
func (sh *Shell) workTabCommand(s *State, id string) {
	switch id {
	case mNextWorkTab:
		sh.stepWorkTab(s, 1)
	case mPrevWorkTab:
		sh.stepWorkTab(s, -1)
	case mCloseWorkTab:
		sh.requestClose(sh.windowOf(s))
	case mMoveWorkTabOut:
		sh.moveOut(sh.windowOf(s))
	case mMergeWindows:
		sh.mergeAll()
	}
}

// workTabItems are the menu bar's items for them.
func (s *State) workTabItems() []flatte.MenuItem {
	var items []flatte.MenuItem
	for _, id := range workTabCommands {
		it := s.commandItem(id)
		switch id {
		case mCloseWorkTab:
		case mMergeWindows:
			it.Disabled = len(s.shell.tabbed()) < 2
		default:
			it.Disabled = len(s.workTabs()) < 2
		}
		items = append(items, it)
	}
	return items
}

// --- the header ---

// workTabs are the workspaces of the window s is in (none: not in a shell).
func (s *State) workTabs() []string {
	if s.shell == nil {
		return nil
	}
	if n := s.shell.nativeOf(s.shell.windowOf(s)); n != nil {
		return n.spaces
	}
	return nil
}

// workTabName is w's name on its tab in n, with its folder's when another
// tab there has the same.
func (sh *Shell) workTabName(n *nativeWindow, w *shellWindow) string {
	title := func(s *State) string {
		switch {
		case s.onNewTab():
			return "New Tab"
		case s.noFolder:
			return "Welcome"
		}
		return s.workspaceTitle()
	}
	name := title(w.s)
	for _, id := range n.spaces {
		if o := sh.windows[id]; o != w && title(o.s) == name && !w.s.noFolder {
			return name + " · " + filepath.Base(filepath.Dir(w.s.rootAbs()))
		}
	}
	return name
}

// waitsForUser reports whether an agent of this workspace waits for the user.
func (s *State) waitsForUser() bool {
	return slices.ContainsFunc(s.agents.sessions.Ordered(), func(a *agent.Session) bool { return a.State.NeedsUser() })
}

// workTabStrip is n's tabs in a row: as wide as what they say, or (fill)
// sharing the room, each no narrower than is readable, and scrolled when
// that is still too much, with a list of them all after it. place is the shown workspace's controls.
func (sh *Shell) workTabStrip(n *nativeWindow, g, fill bool, place []layout.Node) layout.Node {
	var tabs []layout.Node
	line := func() layout.Node {
		return layout.Col{NodeBase: layout.NodeBase{ID: idWorkTabs + ".insert", W: layout.Points(kit.InsertWidth), H: titleRow(g), NoPadding: true, Box: layout.Box{Fill: layout.FillAccentMark}}}
	}
	slot := -1
	if n.drag.moving() && !n.drag.out {
		slot = n.drag.slot
	}
	for i, id := range n.spaces {
		if i == slot {
			tabs = append(tabs, line())
		} else if i > 0 {
			tabs = append(tabs, n.tabGap(i))
		}
		tabs = append(tabs, sh.workTab(n, sh.windows[id], g, fill, place))
	}
	if slot == len(n.spaces) {
		tabs = append(tabs, line())
	}
	base := layout.NodeBase{ID: idWorkTabs, H: titleRow(g), Box: layout.Box{ReportLeave: true}, Access: layout.Access{Role: layout.AccessTabGroup, Label: "Workspaces"}}
	if !fill {
		return layout.Row{NodeBase: base, Align: layout.AlignCenter, Children: tabs}
	}
	base.W = layout.Grow(1)
	least := shownWorkTabCols + (len(n.spaces)-1)*(workTabCols+1)
	strip := layout.Row{NodeBase: base, Children: []layout.Node{layout.Scroll{
		NodeBase: layout.NodeBase{ID: idWorkTabsView, W: layout.Grow(1), H: titleRow(g)}, ScrollX: true, OffsetX: n.strip.off,
		Child: layout.Row{NodeBase: layout.NodeBase{ID: idWorkTabsContent, W: layout.Size{Kind: layout.SizeContent, Value: least}, H: titleRow(g)}, Align: layout.AlignCenter, Children: tabs},
	}}}
	// What scrolls hides some: a button after it says how many there are.
	return layout.Fit{Preferred: strip, MinWidth: layout.Fixed(least), Fallback: layout.Row{
		NodeBase: layout.NodeBase{W: layout.Grow(1)}, Align: layout.AlignCenter, Children: []layout.Node{strip,
			layout.Col{NodeBase: layout.NodeBase{W: layout.Points(workTabGap).Cells(1), NoPadding: true}}, // off a name cut at the strip's end
			sh.windows[n.shown].s.workListButton()},
	}}
}

// tabGap is the room before tab i, with a hairline when the tabs at both its
// sides are quiet: neither shown nor under the pointer.
func (n *nativeWindow) tabGap(i int) layout.Node {
	gap := layout.Row{NodeBase: layout.NodeBase{W: layout.Points(workTabGap).Cells(1), H: layout.Points(workTabRule).Cells(1), NoPadding: true}}
	for _, id := range n.spaces[i-1 : i+1] {
		if id == n.shown || n.over && id == n.hover {
			return gap
		}
	}
	gap.Children = []layout.Node{layout.NewSpacer(),
		layout.Col{NodeBase: layout.NodeBase{W: layout.Points(separatorPoints).Cells(0), H: layout.Grow(1), Box: layout.Box{Fill: layout.FillSeparator}}}, layout.NewSpacer()}
	return gap
}

// titleRow is a title bar control's height; a line in a terminal.
func titleRow(g bool) layout.Size {
	if g {
		return titleControl()
	}
	return layout.Fixed(1)
}

// workTab is w's tab in n. A quiet one is its name with the same room at
// either end; the close action under the pointer and the unsaved dot take the
// room after it, so that no tab is ever another width.
func (sh *Shell) workTab(n *nativeWindow, w *shellWindow, g, fill bool, place []layout.Node) layout.Node {
	name, shown := sh.workTabName(n, w), w.id == n.shown
	said, waits, unsaved := name, !shown && w.s.waitsForUser(), len(w.s.dirtyFiles()) > 0
	if waits {
		said += ", waits for you"
	}
	if unsaved {
		said += ", unsaved"
	}
	base := layout.NodeBase{ID: workTabPrefix + w.id, H: titleRow(g), Box: layout.Box{Round: true, Tight: true, Interactive: !shown},
		Access: layout.Access{Role: layout.AccessTab, Label: said, Selected: shown}}
	hidden := layout.Access{Role: layout.AccessHidden} // said is the tab's name
	pad := func(points, cells int) layout.Node {
		return layout.Col{NodeBase: layout.NodeBase{W: layout.Points(points).Cells(cells), NoPadding: true}}
	}
	end := pad(16, 2)
	switch over := n.over && n.hover == w.id; {
	case unsaved && !over:
		end = kit.Action{ID: workTabClose + w.id, Icon: layout.IconDot, Glyph: "●", Tooltip: "Unsaved — close", Label: "Close " + name, Color: layout.ColorWarning}.Layout()
	case shown || over:
		end = kit.Action{ID: workTabClose + w.id, Icon: layout.IconClose, Glyph: "✕", Tooltip: w.s.tip("Close", mCloseWorkTab), Label: "Close " + name}.Layout()
	}
	if shown {
		base.Box.Fill, base.PadRight = w.s.paneFill(), 1
		kids := slices.Clone(place)
		if len(kids) == 0 { // no workspace yet
			base.PadLeft, base.Gap = 1, 1
			kids = []layout.Node{layout.Row{NodeBase: layout.NodeBase{Access: hidden}, Children: []layout.Node{layout.Label{Text: name, Style: strong, Truncate: true}}}}
		}
		if fill {
			base.W = layout.Grow(shownWorkTabCols)
			kids = append(kids, layout.NewSpacer())
		}
		return layout.Row{NodeBase: base, Align: layout.AlignCenter, Children: append(kids, end)}
	}
	base.NoPadding = true
	base.Tooltip = name
	if !w.s.noFolder {
		base.Tooltip = w.s.tildePath(w.s.rootAbs())
		if b := w.s.branches.info.Branch; b != "" {
			base.Tooltip += "\nBranch " + b
		}
	}
	label := layout.Label{Text: cutName(name, workTabNameCols), Style: layout.TextStyle{Color: layout.ColorSecondary}, Truncate: true}
	text := layout.Row{NodeBase: layout.NodeBase{Gap: 1, Access: hidden}, Align: layout.AlignCenter}
	if fill {
		base.W, text.W, label.W = layout.Grow(workTabCols), layout.Grow(1), layout.Grow(1)
	}
	if waits { // the Agents button's own mark: the unsaved dot is a dot
		text.Children = append(text.Children, kit.Icon(layout.IconSparkle, layout.ColorWarning))
		base.Tooltip += "\nAn agent waits for you"
	}
	text.Children = append(text.Children, label)
	return layout.Row{NodeBase: base, Align: layout.AlignCenter, Children: []layout.Node{pad(workTabPad, 2), text, end, pad(workTabPad-16, 0)}}
}

// cutName is name, at most n characters.
func cutName(name string, n int) string {
	if r := []rune(name); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return name
}

// newWorkTabButton is the + after the tabs, or after the one workspace's
// controls.
func (s *State) newWorkTabButton(g bool) layout.Node {
	if !g {
		return kit.Action{ID: idWorkTabNew, Icon: layout.IconPlus, Glyph: "+", Tooltip: s.tip("New Tab", mNewTab)}.Layout()
	}
	return titleIcon(idWorkTabNew, layout.IconPlus, "New Tab", s.tip("New Tab", mNewTab), false, false)
}

// tabbedHeader is the header of a window with several workspaces: the tabs
// from the left, then the search field, in the middle while the tabs leave
// it there, else at the end, else as its icon; Back and Forward are always
// before it. row is a line of the header.
func (s *State) tabbedHeader(n *nativeWindow, g bool, place []layout.Node, info layout.Node, row func(...layout.Node) layout.Node) layout.Node {
	strip, plus, field := s.shell.workTabStrip(n, g, false, place), s.newWorkTabButton(g), s.goToFileButton(g)
	if !g {
		return row(strip, plus, info, field, s.titleToolbar(g))
	}
	grow := func(kids ...layout.Node) layout.Node {
		return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Align: layout.AlignCenter, Children: kids}
	}
	room := layout.NewSpacer() // left bare, to drag the window by
	room.W = layout.Points(workTabRoom)
	history := s.historyButtons()
	icon := titleButton(idGoToFile, layout.IconSearch, "", s.tip("Search anything", mGoToFile), false)
	scrolled := row(s.shell.workTabStrip(n, g, true, place), plus, room, history, icon)
	small := layout.Fit{Preferred: row(strip, plus, info, history, icon), Measure: row(strip, plus, room, history, icon), Fallback: scrolled}
	right := layout.Fit{Preferred: row(strip, plus, info, history, field), Measure: row(strip, plus, room, history, field), Fallback: small}
	return layout.Fit{Preferred: row(grow(strip, plus, info, history), field, grow(layout.NewSpacer())),
		Measure: row(strip, plus, history, field, strip, plus, history), Fallback: right}
}

// workTabGhost is the dragged tab under the pointer.
func (s *State) workTabGhost(g bool, pal *theme.Palette) layout.Node {
	n := s.draggedTab()
	if !g || n == nil {
		return nil
	}
	w := s.shell.windows[n.drag.id]
	return ghostBox(n.drag.x, n.drag.y, layout.Rect{W: min(n.drag.rect.W, workTabNameCols), H: n.drag.rect.H}, pal,
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: s.shell.workTabName(n, w), Truncate: true})
}

// draggedTab is the window s shows in while a tab is dragged in it (nil:
// none is).
func (s *State) draggedTab() *nativeWindow {
	if s.shell == nil {
		return nil
	}
	if n := s.shell.nativeOf(s.shell.windowOf(s)); n != nil && n.drag.moving() && s.shell.windows[n.drag.id] != nil {
		return n
	}
	return nil
}
