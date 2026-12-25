package app

import (
	"path/filepath"
	"slices"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/restore"
)

// Shell is Penne with several workspaces: each is a tab in the header of a
// native window (nativeWindow, worktabs.go), and files of no open workspace
// go to one light editor window of their own. Every workspace is a State,
// run by the same Init, Handle and View as Penne alone (App), with its own
// Effects (flatte.Sub), so its work lands in it and is dropped once it
// closes. The shell routes events by native window to the workspace it shows
// (keys and menus to the one with the keyboard), declares the windows, and
// runs what spans them: quitting, opening a workspace in a new tab, the
// tabs, the light editor's window and the Dock's reopen.
type Shell struct {
	windows map[string]*shellWindow // every workspace open, by its own ID
	natives []*nativeWindow         // the native windows, as they opened
	key     string                  // the workspace with the keyboard: its window's shown one
	next    int                     // the next window's or workspace's number
	spaces  int                     // view ID ranges handed out (State.viewBase)
	fx      flatte.Effects[Shell]
	// quitting: a quit is asking each window in turn; done are the windows
	// that agreed.
	quitting bool
	done     map[string]bool
	closing  []string // the tabs Close Others has yet to ask
	// openAtQuit: the workspaces open as the quit began, kept for the next
	// launch.
	openAtQuit []restore.Window
	// lossTold: the windows open could not be kept, and it was said: a quit
	// asked again goes on.
	lossTold bool
	// appearance is the host's light or dark, for windows that open later.
	appearance flatte.Appearance
	away       bool // another app has the keyboard
	hub        *hub // what the windows share (shared.go)
	command    shellCommands
	deps       deps   // a new window's (the first window's, so tests stay off real files)
	version    string // for issue reports
}

// shellWindow is one workspace (or the light editor): its State and Effects.
type shellWindow struct {
	id      string
	s       *State
	fx      flatte.Effects[State]
	opener  string // the workspace it opened from
	started bool   // Init ran: it has its Effects
}

// NewShell returns the shell with first as its main window.
func NewShell(first *State) *Shell {
	sh := &Shell{windows: map[string]*shellWindow{}, deps: first.deps, version: first.version, hub: first.shared()}
	sh.add("", first)
	sh.natives = []*nativeWindow{{spaces: []string{""}}}
	return sh
}

// ShellApp wires the shell into a Flatte application.
func ShellApp(sh *Shell) flatte.App[Shell] {
	return flatte.App[Shell]{State: sh, Init: shellInit, Handle: shellHandle, View: shellView,
		Menus:   shellMenus,
		Windows: (*Shell).declare,
		ContextMenuAt: func(sh *Shell, target string, press flatte.MouseEvent) []flatte.MenuItem {
			w := sh.shownIn(press.Window)
			if w == nil {
				return nil
			}
			if items := sh.workTabMenu(sh.native(press.Window), target); items != nil {
				return items
			}
			return w.s.itemsHere(ContextMenuAt(w.s, target, press))
		},
		OnExit: func(sh *Shell) {
			for _, id := range sh.order() {
				sh.windows[id].s.stopLanguageServers()
			}
		},
		Panic: func(sh *Shell, p flatte.Panic, fx flatte.Effects[Shell]) {
			if w := sh.keyWindow(); w != nil {
				w.s.onPanic(p, w.fx)
			}
		}}
}

// add makes s workspace id, in no native window yet; Init starts it once the
// shell runs.
func (sh *Shell) add(id string, s *State) *shellWindow {
	s.shell, s.hub = sh, sh.hub
	s.joinLanguages()
	if len(sh.windows) > 0 || sh.spaces > 0 {
		sh.spaces++
		s.moveViews(sh.spaces * viewSpan)
	}
	win := &shellWindow{id: id, s: s}
	s.win = win
	sh.windows[id] = win
	return win
}

// start gives the window its Effects and runs Init in it.
func (sh *Shell) start(w *shellWindow) {
	s := w.s
	w.fx = flatte.Sub(sh.fx, func(sh *Shell) *State {
		if cur := sh.windows[w.id]; cur != nil && cur.s == s {
			return s
		}
		return nil // closed: its work's results are dropped
	})
	w.started = true
	Init(s, w.fx)
	if sh.appearance != flatte.AppearanceUnknown { // the host told the windows open then
		Handle(s, flatte.AppearanceEvent{Appearance: sh.appearance}, w.fx)
	}
}

func shellInit(sh *Shell, fx flatte.Effects[Shell]) {
	sh.fx = fx
	sh.hostShell(sh.hub, fx)
	for _, id := range sh.order() {
		sh.start(sh.windows[id])
	}
	sh.key = sh.natives[0].shown
	sh.startCommands()
}

// open adds and starts s: the tab after from's when tab is set, else in a
// native window of its own, the size of from's.
func (sh *Shell) open(s, from *State, tab bool) *shellWindow {
	s.deps, s.version = sh.deps, sh.version
	win := sh.add(sh.newID(), s)
	f := sh.windowOf(from)
	n := sh.nativeOf(f)
	switch {
	case tab && n != nil:
		win.opener = f.id
		n.spaces = slices.Insert(n.spaces, slices.Index(n.spaces, f.id)+1, win.id)
	case f != nil:
		n = sh.addNative(f.s.frameW, f.s.frameH)
		n.spaces, n.shown = []string{win.id}, win.id
	default:
		n = sh.addNative(0, 0)
		n.spaces, n.shown = []string{win.id}, win.id
	}
	sh.start(win)
	sh.front(win)
	return win
}

// windowOf is s's workspace (nil: none): the one it was given as it was
// added, not found again through the windows, as a frame asks several times.
func (sh *Shell) windowOf(s *State) *shellWindow {
	if s == nil || s.shell != sh {
		return nil
	}
	return s.win
}

// keyWindow is the workspace with the keyboard, else the one the window
// opened last shows.
func (sh *Shell) keyWindow() *shellWindow {
	if w := sh.windows[sh.key]; w != nil {
		return w
	}
	if len(sh.natives) == 0 {
		return nil
	}
	return sh.windows[sh.natives[len(sh.natives)-1].shown]
}

// declare is every native window as the host is to show it: with Penne's
// header for a title bar, and no tab group, as the tabs are the header's
// (worktabs.go), not the system's.
func (sh *Shell) declare() []flatte.Window {
	out := make([]flatte.Window, 0, len(sh.natives))
	for _, n := range sh.natives {
		w := sh.windows[n.shown]
		decl := flatte.Window{ID: n.id, Width: n.openW, Height: n.openH, MinWidth: 80, MinHeight: 20, HideTitleBar: true,
			Edited: slices.ContainsFunc(n.spaces, func(id string) bool { return len(sh.windows[id].s.dirtyFiles()) > 0 })}
		if f := w.s.currentFile(); f.path != "" && !isPage(f.path) {
			if _, diff := diffOf(f.path); !diff {
				decl.File = onDisk(w.s.root, f.path)
			}
		}
		out = append(out, decl)
	}
	return out
}

func shellView(sh *Shell, ctx flatte.RenderContext) flatte.Frame {
	w := sh.shownIn(ctx.Window)
	if w == nil {
		return flatte.Frame{Root: layout.Col{}}
	}
	frame := View(w.s, ctx)
	// A node of no size that names the workspace: a host sends a LayoutEvent
	// only when the rects changed, and another workspace shown in the window
	// has to hear its own before it is drawn, however alike the two are.
	if root, ok := frame.Root.(layout.Col); ok {
		none := layout.Points(0).Cells(0)
		root.Children = append(slices.Clip(root.Children), layout.Col{NodeBase: layout.NodeBase{ID: shownPrefix + w.id, W: none, H: none, NoPadding: true}})
		frame.Root = root
	}
	return frame
}

func shellMenus(sh *Shell) []flatte.Menu {
	w := sh.keyWindow()
	if w == nil {
		return nil
	}
	return Menus(w.s)
}

// shellHandle routes an event: window events and quitting are the shell's,
// what names its window goes there, the rest (keys, menus, pastes) to the
// key window.
func shellHandle(sh *Shell, ev flatte.Event, fx flatte.Effects[Shell]) {
	sh.noteUse(ev)
	defer sh.hub.followShared() // windows showing a document edited in another follow it
	defer sh.pace()
	defer sh.settleNatives()
	switch e := ev.(type) {
	case flatte.WindowEvent:
		sh.window(e)
		return
	case flatte.QuitRequest:
		sh.quit()
		return
	case flatte.OpenFilesEvent:
		sh.openPaths(e.Paths)
		return
	case flatte.AppearanceEvent, flatte.FocusEvent:
		if a, ok := ev.(flatte.AppearanceEvent); ok {
			sh.appearance = a.Appearance
		}
		if f, ok := ev.(flatte.FocusEvent); ok {
			sh.away = !f.Focused
		}
		for _, id := range sh.order() {
			if w := sh.windows[id]; w != nil {
				Handle(w.s, ev, w.fx)
			}
		}
		return
	case flatte.LayoutEvent:
		n := sh.native(e.Window)
		if n == nil {
			return
		}
		// The host reports only the main window's size as a ResizeEvent; a
		// window's own comes with its layout. The frame root has no ID, or
		// a press on the title strip would hit it and not drag the window.
		if r := e.Frame; r.W > 0 {
			n.cols, n.rows = r.W, r.H
			sh.settleNatives()
		}
		sh.to(e.Window, ev)
		sh.revealWorkTab(n)
		return
	case flatte.ResizeEvent:
		if n := sh.native(""); n != nil {
			n.cols, n.rows = e.Width, e.Height
		}
		sh.to("", ev)
		return
	case flatte.MouseEvent:
		sh.mouse(e)
		return
	case flatte.LeaveEvent:
		if n := sh.native(e.Window); n != nil && e.ID == idWorkTabs {
			n.over = false
			return
		}
		sh.to(e.Window, ev)
		return
	case flatte.MenuEvent:
		if sh.workTabAct(e.ID) {
			return
		}
	case flatte.ModifiersEvent:
		sh.to(e.Window, ev)
		return
	case flatte.DropEvent:
		sh.to(e.Window, ev)
		return
	}
	w := sh.keyWindow()
	if k, ok := ev.(flatte.KeyEvent); ok && k.Key == flatte.KeyEscape {
		if n := sh.nativeOf(w); n != nil && n.drag.moving() { // the tab goes back
			n.drag = workTabDrag{}
			return
		}
	}
	if w == nil { // no window open: a menu command opens one to act in
		w = sh.open(sh.blank(), nil, false)
	}
	Handle(w.s, ev, w.fx)
}

// pace has the workspaces that are not in front (another tab's, another
// window's) look less often.
func (sh *Shell) pace() {
	for id, w := range sh.windows {
		if w.started {
			w.s.setBehind(sh.away || id != sh.key && sh.windows[sh.key] != nil, w.fx)
		}
	}
}

// to hands ev to the workspace native window id shows, if it is open.
func (sh *Shell) to(id string, ev flatte.Event) {
	if w := sh.shownIn(id); w != nil {
		Handle(w.s, ev, w.fx)
	}
}

// blank is a window with no folder: the welcome.
func (sh *Shell) blank() *State {
	dir := ""
	if w := sh.keyWindow(); w != nil {
		dir = w.s.rootAbs()
	}
	return NewWithoutFolder(dir)
}

// window answers a native window's focus and close button, and the Dock.
func (sh *Shell) window(e flatte.WindowEvent) {
	switch e.Kind {
	case flatte.WindowFocused:
		if w := sh.shownIn(e.Window); w != nil {
			sh.key = w.id
		}
	case flatte.WindowCloseRequest:
		if w := sh.shownIn(e.Window); w != nil {
			sh.key = w.id
			sh.closeWindow(sh.nativeOf(w))
		}
	case flatte.WindowReopen:
		sh.reopen()
	}
}

// newTab opens a tab with no workspace, its picker showing: a tab
// of from's window (the light editor's has its own windows, so a tab of
// none).
func (sh *Shell) newTab(from *State) {
	blank := sh.blank()
	blank.newTab = true
	sh.open(blank, from, from != nil && !from.light)
}

// reopen is the Dock icon clicked with no window: the workspace opened
// last, else the welcome.
func (sh *Shell) reopen() {
	if len(sh.windows) > 0 {
		return
	}
	s := sh.blank()
	if dir, err := sh.deps.stateDir(); err == nil && dir != "" {
		if info, ok := restore.Last(dir); ok {
			s = NewIn(info)
		}
	}
	sh.open(s, nil, false)
}

// quit asks every window in turn (each saves or keeps its own), then
// quits.
func (sh *Shell) quit() {
	if sh.quitting {
		if w := sh.windows[sh.key]; w != nil && w.s.leaveAfterChange != "" {
			w.s.requestLeave("quitting", w.fx) // it waits: asked again, it offers not to
		}
		return
	}
	sh.quitting, sh.done, sh.closing = true, map[string]bool{}, nil
	sh.openAtQuit = sh.windowsOpen()
	sh.quitNext()
}

func (sh *Shell) quitNext() {
	for _, id := range sh.order() {
		w := sh.windows[id]
		if !sh.done[id] || w.s.leaveWait() != "" { // an auto-save since it was asked lands first
			w.s.requestLeave("quitting", w.fx)
			if sh.quitting && !sh.done[id] { // or if it is waited for
				sh.front(w)
			}
			return
		}
	}
	if err := sh.keepOpen(sh.openAtQuit); err != nil && !sh.lossTold {
		// As a save that fails does: it stays open, for the user to see why.
		sh.lossTold = true
		sh.stayed()
		if w := sh.keyWindow(); w != nil {
			w.s.notice = "Stayed open: could not keep the windows that were open, so they would not come back: " + err.Error() + " Quit again to leave anyway."
		}
		return
	}
	for _, w := range sh.windows {
		w.s.endOpinions()
	}
	sh.fx.Quit()
}

// left is a window agreeing to a quit, or its close done.
func (sh *Shell) left(s *State) {
	w := sh.windowOf(s)
	if w == nil {
		return
	}
	if sh.quitting {
		sh.done[w.id] = true
		sh.quitNext()
		return
	}
	sh.close(w)
	sh.closeNext()
}

// stayed is a quit or close given up.
func (sh *Shell) stayed() {
	sh.quitting, sh.done, sh.closing = false, nil, nil
}

// close closes workspace w: its terminals let go of their shells (zmx keeps
// them for when the workspace opens again), its servers stop and its work
// is dropped.
func (sh *Shell) close(w *shellWindow) {
	w.s.endWaits(w.fx)
	w.s.leaveShared()
	w.s.closeAllTerminals()
	w.s.endOpinions()
	w.s.leaveLanguageServers()
	w.fx.Stop()
	n := sh.nativeOf(w)
	sh.leaveNative(w)
	w.s.win = nil
	delete(sh.windows, w.id)
	if sh.key == w.id {
		sh.key = ""
		switch {
		case n != nil && len(n.spaces) > 0:
			sh.key = n.shown
		case len(sh.natives) > 0:
			sh.key = sh.natives[len(sh.natives)-1].shown
		}
	}
}

// keepOpen records the workspaces open, for the next launch to reopen.
func (sh *Shell) keepOpen(windows []restore.Window) error {
	dir, err := sh.deps.stateDir()
	if err != nil {
		return err
	}
	if dir == "" {
		return nil // nothing is kept at all
	}
	return restore.SetOpen(dir, windows)
}

// RestoreOpen opens the workspaces the last quit left open beside the main
// window's: each window with its tabs in their order, the one it showed
// showing. The main window is the one that had its workspace.
func (sh *Shell) RestoreOpen() {
	dir, err := sh.deps.stateDir()
	if err != nil || dir == "" {
		return
	}
	first, main := sh.windows[""], sh.native("")
	if first == nil || main == nil {
		return
	}
	mine := ""
	if !first.s.noFolder {
		mine = first.s.workspaceID()
	}
	windows := restore.OpenWindows(dir)
	at := max(0, slices.IndexFunc(windows, func(w restore.Window) bool { return slices.Contains(w.Open, mine) }))
	infos := map[string]restore.Info{}
	for _, info := range restore.Opened(dir) {
		infos[info.ID] = info
	}
	for i, win := range windows {
		n := main
		if i != at {
			n = &nativeWindow{id: sh.newID()}
		} else if slices.Contains(win.Open, mine) {
			n.spaces = nil // it takes its place among them
		}
		for _, id := range win.Open {
			info, ok := infos[id]
			w := first
			if id != mine {
				if !ok {
					continue
				}
				s := NewIn(info)
				s.deps, s.version = sh.deps, sh.version
				w = sh.add(sh.newID(), s)
			}
			n.spaces = append(n.spaces, w.id)
			if id == win.Shown && (i != at || slices.Contains(win.Open, mine)) {
				n.shown = w.id
			}
		}
		if n != main && len(n.spaces) > 0 {
			if !slices.Contains(n.spaces, n.shown) || n.shown == "" {
				n.shown = n.spaces[0]
			}
			sh.natives = append(sh.natives, n)
		}
	}
}

// openWorkspace opens t in its own window: the one it is open in already
// (from, a window with nothing in it, closes then), else a new tab of
// from's window. False: from opens it itself (a window with no workspace
// yet becomes it).
func (sh *Shell) openWorkspace(from *State, t switchTarget) bool {
	for _, id := range sh.order() {
		w := sh.windows[id]
		if w.s.noFolder || w.s.workspaceID() != t.id {
			continue
		}
		for _, name := range t.open {
			w.s.openWhenScanned(name, w.fx)
		}
		if empty := sh.windowOf(from); empty != nil && from.idle() {
			sh.close(empty)
		}
		sh.front(w)
		return true
	}
	if from.noFolder {
		return false
	}
	s := New(t.root)
	if t.id != restore.FolderID(t.root) {
		s.space = space{id: t.id, name: t.space.name, file: t.space.file}
	}
	s.openOnScan = slices.Clone(t.open)
	if len(t.open) > 0 {
		s.focus.Select(int(PaneEditor))
	}
	sh.open(s, from, true)
	return true
}

// openLight opens abs in the light editor's window, opening one if there
// is none. False: from is that window, or has no folder (it becomes it).
func (sh *Shell) openLight(from *State, abs string) bool {
	if from.light || from.noFolder {
		return false
	}
	for _, id := range sh.order() {
		if w := sh.windows[id]; w.s.light {
			w.s.openLight(abs, w.fx)
			sh.front(w)
			return true
		}
	}
	sh.open(NewLight(abs), from, false)
	return true
}

// openPaths opens what the system handed over (Finder, the Dock): a file
// in the workspace window whose project holds it, anything else as the
// key window would open it (a folder in a new tab, a lone file in the
// light editor).
func (sh *Shell) openPaths(paths []string) {
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		if w := sh.holding(abs); w != nil {
			w.s.openSystem(abs, w.fx)
			sh.front(w)
			continue
		}
		w := sh.keyWindow()
		if w == nil {
			w = sh.open(sh.blank(), nil, false)
		}
		w.s.openSystem(abs, w.fx)
	}
}

// holding is the workspace window a file belongs in (nil: none).
func (sh *Shell) holding(abs string) *shellWindow {
	if restore.IsWorkspaceFile(abs) {
		return nil
	}
	for _, id := range sh.order() {
		w := sh.windows[id]
		if !w.s.noFolder && w.s.routeOpen(abs, false) == routeWorkspace {
			return w
		}
	}
	return nil
}
