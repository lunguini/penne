package app

import (
	"path/filepath"
	"slices"
	"strconv"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/restore"
)

// Shell is Penne with a window per workspace: in a desktop window host
// each workspace is a native window tab ("workspaces" tab group), and files
// of no open workspace go to one light editor window of their own. Every
// window is a State, run by the same Init, Handle and View as Penne alone
// (App), with its own Effects (flatte.Sub), so its work lands in it and is
// dropped once it closes. The shell routes events by window (keys and
// menus to the key window), declares the windows, and runs what spans
// them: quitting, opening a workspace in a new tab, closing a tab, the
// light editor's window and the Dock's reopen.
type Shell struct {
	windows map[string]*shellWindow
	order   []string // window IDs, as they opened
	key     string   // the window with the keyboard (WindowFocused)
	next    int      // the next window's number
	spaces  int      // view ID ranges handed out (State.viewBase)
	fx      flatte.Effects[Shell]
	// quitting: a quit is asking each window in turn; done are the windows
	// that agreed.
	quitting bool
	done     map[string]bool
	// openAtQuit: the workspaces open as the quit began, kept for the next
	// launch.
	openAtQuit []string
	// appearance is the host's light or dark, for windows that open later.
	appearance flatte.Appearance
	away       bool // another app has the keyboard
	hub        *hub // what the windows share (shared.go)
	command    shellCommands
	deps       deps   // a new window's (the first window's, so tests stay off real files)
	version    string // for issue reports
}

// shellWindow is one window: its State and Effects.
type shellWindow struct {
	id      string
	s       *State
	fx      flatte.Effects[State]
	tabWith string // the window it opened as a tab of
	started bool   // Init ran: it has its Effects
	w, h    int    // its size in cells as it opens
}

// Tab groups: workspaces tab together; the light editor has its own.
const (
	tabsWorkspaces = "workspaces"
	tabsLight      = "light"
)

// NewShell returns the shell with first as its main window.
func NewShell(first *State) *Shell {
	sh := &Shell{windows: map[string]*shellWindow{}, deps: first.deps, version: first.version, hub: first.shared()}
	sh.add("", first, "", 0, 0)
	return sh
}

// ShellApp wires the shell into a Flatte application.
func ShellApp(sh *Shell) flatte.App[Shell] {
	return flatte.App[Shell]{State: sh, Init: shellInit, Handle: shellHandle, View: shellView,
		Menus:   shellMenus,
		Windows: (*Shell).declare,
		ContextMenuAt: func(sh *Shell, target string, press flatte.MouseEvent) []flatte.MenuItem {
			w := sh.windows[press.Window]
			if w == nil {
				return nil
			}
			return w.s.itemsHere(ContextMenuAt(w.s, target, press))
		},
		OnExit: func(sh *Shell) {
			for _, id := range sh.order {
				sh.windows[id].s.stopLanguageServers()
			}
		},
		Panic: func(sh *Shell, p flatte.Panic, fx flatte.Effects[Shell]) {
			if w := sh.keyWindow(); w != nil {
				w.s.onPanic(p, w.fx)
			}
		}}
}

// add makes s window id; Init starts it once the shell runs.
func (sh *Shell) add(id string, s *State, tabWith string, w, h int) *shellWindow {
	s.shell, s.hub = sh, sh.hub
	s.joinLanguages()
	if len(sh.windows) > 0 || sh.spaces > 0 {
		sh.spaces++
		s.moveViews(sh.spaces * viewSpan)
	}
	win := &shellWindow{id: id, s: s, tabWith: tabWith, w: w, h: h}
	sh.windows[id] = win
	sh.order = append(sh.order, id)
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
	for _, id := range slices.Clone(sh.order) {
		sh.start(sh.windows[id])
	}
	sh.key = sh.order[0]
	sh.startCommands()
}

// open adds and starts a window for s, as a tab of from's window when
// tabWith is set, the size of the window it opened from.
func (sh *Shell) open(s, from *State, tabWith bool) *shellWindow {
	sh.next++
	id := "w" + strconv.Itoa(sh.next)
	s.deps, s.version = sh.deps, sh.version
	w, h := 0, 0
	with := ""
	if f := sh.windowOf(from); f != nil {
		w, h = f.s.frameW, f.s.frameH
		if tabWith {
			with = f.id
		}
	}
	win := sh.add(id, s, with, w, h)
	sh.start(win)
	sh.key = id
	return win
}

// windowOf is s's window (nil: none).
func (sh *Shell) windowOf(s *State) *shellWindow {
	if s == nil {
		return nil
	}
	for _, id := range sh.order {
		if w := sh.windows[id]; w.s == s {
			return w
		}
	}
	return nil
}

// keyWindow is the window with the keyboard, else the last opened.
func (sh *Shell) keyWindow() *shellWindow {
	if w := sh.windows[sh.key]; w != nil {
		return w
	}
	if len(sh.order) == 0 {
		return nil
	}
	return sh.windows[sh.order[len(sh.order)-1]]
}

// declare is every window as the host is to show it.
func (sh *Shell) declare() []flatte.Window {
	out := make([]flatte.Window, 0, len(sh.order))
	for _, id := range sh.order {
		w := sh.windows[id]
		decl := flatte.Window{ID: id, TabGroup: tabsWorkspaces, TabWith: w.tabWith,
			Width: w.w, Height: w.h, MinWidth: 80, MinHeight: 20, Edited: len(w.s.dirtyFiles()) > 0}
		if w.s.light {
			decl.TabGroup = tabsLight
		}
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
	w := sh.windows[ctx.Window]
	if w == nil {
		return flatte.Frame{Root: layout.Col{}}
	}
	return View(w.s, ctx)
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
		for _, id := range slices.Clone(sh.order) {
			if w := sh.windows[id]; w != nil {
				Handle(w.s, ev, w.fx)
			}
		}
		return
	case flatte.LayoutEvent:
		w := sh.windows[e.Window]
		if w == nil {
			return
		}
		// The host reports only the main window's size as a ResizeEvent; a
		// window's own comes with its layout. The frame root has no ID, or
		// a press on the title strip would hit it and not drag the window.
		if r := e.Frame; r.W > 0 && e.Window != "" && (r.W != w.s.frameW || r.H != w.s.frameH) {
			Handle(w.s, flatte.ResizeEvent{Width: r.W, Height: r.H}, w.fx)
		}
		Handle(w.s, ev, w.fx)
		return
	case flatte.ResizeEvent:
		sh.to("", ev)
		return
	case flatte.MouseEvent:
		sh.to(e.Window, ev)
		return
	case flatte.LeaveEvent:
		sh.to(e.Window, ev)
		return
	case flatte.ModifiersEvent:
		sh.to(e.Window, ev)
		return
	case flatte.DropEvent:
		sh.to(e.Window, ev)
		return
	}
	w := sh.keyWindow()
	if w == nil { // no window open: a menu command opens one to act in
		w = sh.open(sh.blank(), nil, false)
	}
	Handle(w.s, ev, w.fx)
}

// pace has the windows that are not in front look less often.
func (sh *Shell) pace() {
	for id, w := range sh.windows {
		if w.started {
			w.s.setBehind(sh.away || id != sh.key && sh.windows[sh.key] != nil, w.fx)
		}
	}
}

// to hands ev to window id, if it is open.
func (sh *Shell) to(id string, ev flatte.Event) {
	if w := sh.windows[id]; w != nil {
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

// window answers a window's focus, close button, tab bar "+" and the Dock.
func (sh *Shell) window(e flatte.WindowEvent) {
	switch e.Kind {
	case flatte.WindowFocused:
		if sh.windows[e.Window] != nil {
			sh.key = e.Window
		}
	case flatte.WindowCloseRequest:
		if w := sh.windows[e.Window]; w != nil {
			sh.key = e.Window
			w.s.requestLeave("closing", w.fx)
		}
	case flatte.WindowNewTab:
		var from *State
		if w := sh.windows[e.Window]; w != nil {
			from = w.s
		}
		sh.newTab(from)
	case flatte.WindowReopen:
		sh.reopen()
	}
}

// newTab opens a window tab with no workspace, its picker showing: a tab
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
	if len(sh.order) > 0 {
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
	sh.quitting, sh.done = true, map[string]bool{}
	sh.openAtQuit = sh.workspaces()
	sh.quitNext()
}

func (sh *Shell) quitNext() {
	for _, id := range sh.order {
		w := sh.windows[id]
		if !sh.done[id] || w.s.leaveWait() != "" { // an auto-save since it was asked lands first
			sh.key = id
			w.s.requestLeave("quitting", w.fx)
			return
		}
	}
	sh.keepOpen(sh.openAtQuit)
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
}

// stayed is a quit or close given up.
func (sh *Shell) stayed() {
	sh.quitting, sh.done = false, nil
}

// close closes window w: its terminals let go of their shells (zmx keeps
// them for when the workspace opens again), its servers stop and its work
// is dropped.
func (sh *Shell) close(w *shellWindow) {
	w.s.endWaits(w.fx)
	w.s.leaveShared()
	w.s.closeAllTerminals()
	w.s.endOpinions()
	w.s.leaveLanguageServers()
	w.fx.Stop()
	delete(sh.windows, w.id)
	sh.order = slices.DeleteFunc(sh.order, func(id string) bool { return id == w.id })
	if sh.key == w.id {
		sh.key = ""
		if len(sh.order) > 0 {
			sh.key = sh.order[len(sh.order)-1]
		}
	}
}

// workspaces are the IDs of the workspaces open, in window order.
func (sh *Shell) workspaces() []string {
	var ids []string
	for _, id := range sh.order {
		if s := sh.windows[id].s; !s.noFolder {
			ids = append(ids, s.workspaceID())
		}
	}
	return ids
}

// keepOpen records the workspaces open, for the next launch to reopen.
func (sh *Shell) keepOpen(ids []string) {
	dir, err := sh.deps.stateDir()
	if err != nil || dir == "" {
		return
	}
	_ = restore.SetOpen(dir, ids)
}

// RestoreOpen opens the workspaces the last quit left open, other than
// the main window's, as tabs beside it.
func (sh *Shell) RestoreOpen() {
	dir, err := sh.deps.stateDir()
	if err != nil || dir == "" {
		return
	}
	main := sh.windows[""]
	for _, info := range restore.Opened(dir) {
		if main != nil && !main.s.noFolder && info.ID == main.s.workspaceID() {
			continue
		}
		s := NewIn(info)
		s.deps, s.version = sh.deps, sh.version
		with := ""
		if main != nil {
			with = main.id
		}
		sh.next++
		sh.add("w"+strconv.Itoa(sh.next), s, with, 0, 0)
	}
}

// openWorkspace opens t in its own window: the one it is open in already
// (from, a window with nothing in it, closes then), else a new tab of
// from's window. False: from opens it itself (a window with no workspace
// yet becomes it).
func (sh *Shell) openWorkspace(from *State, t switchTarget) bool {
	for _, id := range sh.order {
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
		sh.key = id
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
	for _, id := range sh.order {
		if w := sh.windows[id]; w.s.light {
			w.s.openLight(abs, w.fx)
			sh.key = id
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
			sh.key = w.id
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
	for _, id := range sh.order {
		w := sh.windows[id]
		if !w.s.noFolder && w.s.routeOpen(abs, false) == routeWorkspace {
			return w
		}
	}
	return nil
}
