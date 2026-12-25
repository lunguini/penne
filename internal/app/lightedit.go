package app

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// The light editor: files opened on their own (`penne notes.txt`, Finder's
// Open With, the Dock), in no project. It is a window of editor tabs and
// nothing else: no Files, tool panes, agents, terminals, problems or git,
// and nothing that scans a folder. Highlighting, find and replace, multiple
// carets, themes and settings work as in a workspace; a language server
// starts, when a tab shows, only for a language that works on a lone file.
// Open Folder as Project turns the window into a workspace.
//
// State.light is the mode. It is noFolder too, so what a window with no
// folder skips (scans, git, kept state) the light editor skips as well;
// what this file decides is reached through the few checks of s.light
// elsewhere: Init, View (paneShown, windowStatus's edges), commandHere's
// callers (Menus, menu, the context menu, the launcher), the language
// servers (languageServerFor, languageRoot, stopGoneFolderServers), the
// linters and workspace problems. Where a file goes is routeOpen.

// idLightPromote is the light editor's header action.
const idLightPromote = "light.promote"

// NewLight returns the light editor's state for files opened on their own;
// Init opens them. Its root is the first file's folder (where dialogs
// start and its own files' tabs are named from).
func NewLight(paths ...string) *State {
	s := New(filepath.Dir(paths[0]))
	s.noFolder, s.light = true, true
	for _, p := range paths {
		s.openOnScan = append(s.openOnScan, nameIn(s.root, p))
	}
	return s
}

// NewLightLoaded is NewLight with its files read synchronously, for
// snapshots that render a single first frame.
func NewLightLoaded(paths ...string) *State {
	s := NewLight(paths...)
	names := s.openOnScan
	s.openOnScan = nil
	for _, name := range names {
		s.loadNow(name)
	}
	return s
}

// initLight is Init for the light editor: settings, extension packs (their
// themes) and the look at open files changing on disk; the files it was
// started with open at once. No scan, agents, git or tree watches.
func (s *State) initLight(fx flatte.Effects[State]) {
	s.loadSettings(fx)
	s.startExtensions(fx)
	s.watchDisk(fx)
	names := s.openOnScan
	s.openOnScan = nil
	for _, name := range names {
		s.openTab(name, true, fx)
	}
}

// openLight opens abs as a tab of the light editor; a window with no
// folder becomes one.
func (s *State) openLight(abs string, fx flatte.Effects[State]) {
	if s.shell != nil && s.shell.openLight(s, abs) {
		return // in the light editor's own window
	}
	if !s.light {
		s.light, s.newTab, s.root = true, false, filepath.Dir(abs)
		s.onboard.shown = false
		s.ownWindow()
	}
	s.openTab(nameIn(s.root, abs), true, fx)
}

// lightFiles are the light editor's file tabs, in order, by absolute path.
func (s *State) lightFiles() []string {
	var out []string
	for i := range s.panes {
		for _, t := range s.panes[i].tabs {
			if t.terminal == nil && t.path != "" && !isPage(t.path) {
				if p := onDisk(s.root, t.path); !slices.Contains(out, p) {
					out = append(out, p)
				}
			}
		}
	}
	return out
}

// openAsProject is Open Folder as Project: the Open Folder dialog, at the
// shown file's project (projectOf), whose folder chosen becomes the
// workspace with the light editor's files in its tabs, the shown one last.
func (s *State) openAsProject(fx flatte.Effects[State]) {
	dir := s.rootAbs()
	if f := s.currentFile(); f.path != "" && !isPage(f.path) {
		home, _ := s.deps.homeDir()
		dir = projectOf(onDisk(s.root, f.path), home)
	}
	s.chooseOpen(fx, "light.promote", flatte.OpenDialog{Title: "Open Folder as Project", Directory: dir, Folders: true},
		func(s *State, paths []string, err error) {
			switch {
			case err != nil:
				s.notice = "Could not show the open dialog: " + err.Error()
			case len(paths) > 0 && s.light:
				s.promoteLight(paths[0], fx)
			}
		})
}

// promoteLight makes root the workspace, opening the light editor's files
// in it (the shown one last, so it shows); unsaved edits are asked about
// as Open Folder asks.
func (s *State) promoteLight(root string, fx flatte.Effects[State]) {
	root, err := filepath.Abs(root)
	if err != nil {
		s.notice = err.Error()
		return
	}
	shown := ""
	if f := s.currentFile(); f.path != "" {
		shown = onDisk(s.root, f.path)
	}
	var names []string
	for _, p := range s.lightFiles() {
		if p != shown {
			names = append(names, nameIn(root, p))
		}
	}
	if shown != "" {
		names = append(names, nameIn(root, shown))
	}
	s.requestSwitch(root, names, fx)
}

// lightView is the light editor's frame below the overlays: a header with
// the shown file and Open Folder as Project, the editor panes and the
// status bar.
func (s *State) lightView(ctx flatte.RenderContext, g bool, pal *theme.Palette) []layout.Node {
	return s.panesOnlyView(s.lightHeader(g, ctx.FullScreen, ctx.Width), ctx, g, pal)
}

// panesOnlyView is a frame of header, the editor panes and the status bar:
// the windows with no project's panes (the light editor, a new tab).
func (s *State) panesOnlyView(header layout.Node, ctx flatte.RenderContext, g bool, pal *theme.Palette) []layout.Node {
	main := s.workspaceArea(g, pal)
	if g { // the gap the window leaves at either side of the panes
		gap := func() layout.Node { return layout.Col{NodeBase: layout.NodeBase{W: layout.Points(paneGapPoints)}} }
		main = layout.Row{NodeBase: layout.NodeBase{H: layout.Grow(1)}, Children: []layout.Node{gap(), main, gap()}}
	}
	return []layout.Node{header, main, s.status(g, ctx.Width)}
}

// lightHeader is the light editor's title bar: the shown file's place and
// the action that opens a project.
func (s *State) lightHeader(g, full bool, frameW int) layout.Node {
	base := layout.NodeBase{H: layout.Fixed(1), PadLeft: 1, PadRight: 1}
	var kids []layout.Node
	if g {
		base = layout.NodeBase{H: layout.Points(TitleBarPoints), PadRight: 1}
		kids = append(kids, headerLead(full))
	}
	// As a document's title: the shown file's name, then its folder dimmed
	// (~ for home), at most a third of the bar, cut in the middle keeping
	// its last folder whole.
	title := []layout.Node{layout.NewSpacer()}
	if p := s.currentFile().path; p != "" && !isPage(p) {
		dir := filepath.Dir(onDisk(s.root, p))
		place := s.tildePath(dir)
		w := min(utf8.RuneCountInString(place), max(frameW/3, utf8.RuneCountInString(filepath.Base(dir))+2))
		title = []layout.Node{
			layout.Label{Text: baseName(p), Style: strong},
			layout.Label{NodeBase: layout.NodeBase{W: layout.Fixed(w)}, Text: place, Style: layout.TextStyle{Color: layout.ColorSecondary}, Truncate: true, KeepEnd: len(filepath.Base(dir)) + 1},
			layout.NewSpacer(),
		}
	}
	kids = append(kids, layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Align: layout.AlignCenter, Children: title})
	if g {
		kids = append(kids, s.historyButtons(), titleButton(idLightPromote, layout.IconFolder, commandOf(mOpenAsProject).label, "Open a folder as a project, with these files", false))
	} else {
		kids = append(kids, layout.Button{NodeBase: layout.NodeBase{ID: idLightPromote}, Label: commandOf(mOpenAsProject).label, Plain: true, Style: subtle})
	}
	return layout.Row{NodeBase: base, Align: layout.AlignCenter, Children: kids}
}

// lightDenied are the commands the light editor has no use for: the
// project's panes, searches and symbols, terminals, agents, git and review.
var lightDenied = map[string]bool{
	mAddFolder: true, mGoToSymbol: true, mFindInFiles: true, mReplaceInFiles: true, mFindFiles: true,
	mSearchPane: true, mToggleFiles: true, mToggleAgents: true, mToggleOutline: true, mToggleProblems: true,
	mRunLinters: true, mToggleTerm: true, mResetToolLayout: true, mShowWelcome: true, mTerminalFocus: true,
	mBranches: true, mAnnotate: true, mPane1: true, mPane2: true, mPane3: true, mPane4: true,
	mNewFile: true, mRenameFile: true, mMoveFile: true, mTrashFile: true, mCollapseAll: true, mExpandFolder: true, mSelectOpened: true,
}

// lightDeniedMenus are the menus (command ID prefixes) the light editor
// leaves out whole.
var lightDeniedMenus = []string{menuReviewPrefix, menuGitPrefix, menuAgentsPrefix, menuTermPrefix}

// lightActions are the context menu actions the light editor keeps: a
// tab's and a file's own, none that needs a project.
var lightActions = map[string]bool{
	actCloseTab: true, actCloseOthers: true, actCloseRight: true, actKeepTab: true, actOpen: true,
	actOpenSide: true, actCopy: true, actCopyRel: true, actReveal: true, actSplitTab: true,
}

// commandHere reports whether command or context action id has a place in
// this window: everything in a workspace but Open Folder as Project, in
// the light editor what lightDenied, lightDeniedMenus and lightActions
// leave. The workspace tabs' commands need windows.
func (s *State) commandHere(id string) bool {
	if slices.Contains(workTabCommands, id) && (s.shell == nil || s.light && id != mCloseWorkTab) {
		return false
	}
	if !s.light {
		return id != mOpenAsProject
	}
	if act, _, ok := strings.Cut(id, actSep); ok {
		return lightActions[act]
	}
	prefix, _, _ := strings.Cut(id, ".")
	return !lightDenied[id] && !slices.Contains(lightDeniedMenus, prefix)
}

// menusHere is a menu bar without the items commandHere leaves out, and
// without the menus that leaves empty.
func (s *State) menusHere(menus []flatte.Menu) []flatte.Menu {
	out := menus[:0]
	for _, m := range menus {
		if m.Items = s.itemsHere(m.Items); len(m.Items) > 0 {
			out = append(out, m)
		}
	}
	return out
}

// itemsHere is items without those commandHere leaves out (in submenus
// too), and without the separators that leaves doubled or at an end.
func (s *State) itemsHere(items []flatte.MenuItem) []flatte.MenuItem {
	var out []flatte.MenuItem
	for _, it := range items {
		switch {
		case it.Separator:
			if len(out) == 0 || out[len(out)-1].Separator {
				continue
			}
		case len(it.Items) > 0:
			if it.Items = s.itemsHere(it.Items); len(it.Items) == 0 {
				continue
			}
		case it.ID != "" && !s.commandHere(it.ID):
			continue
		}
		out = append(out, it)
	}
	for len(out) > 0 && out[len(out)-1].Separator {
		out = out[:len(out)-1]
	}
	return out
}
