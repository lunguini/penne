package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/restore"
)

// space is the workspace open: a named set of folders (the root and the
// added ones) with its own tabs, layout, terminals, agent sessions and
// settings, kept by restore under its ID. A folder opened by itself is
// its own workspace, unnamed, under the folder's ID (restore.FolderID).
type space struct {
	id   string // "": the root's own
	name string // "": called by the root's name
	file string // the workspace file it is saved as ("" none)
	// settings is the workspace's settings layer and project the root's
	// .penne/settings.json, both over the user's settings, the workspace's
	// on top (settingsLayers).
	settings, project json.RawMessage
	// shared is the workspace file as last read or written, so a save
	// writes it only when its name, folders or settings changed.
	shared []byte
}

// workspaceID is the open workspace's ID in the state.
func (s *State) workspaceID() string {
	if s.space.id != "" {
		return s.space.id
	}
	return restore.FolderID(s.rootAbs())
}

// workspaceTitle is how the open workspace is called.
func (s *State) workspaceTitle() string {
	return restore.Info{Name: s.space.name, Root: s.rootAbs()}.Title()
}

// projectSettingsFile is a folder's own settings, layered over the user's.
func projectSettingsFile(root string) string {
	return filepath.Join(root, ".penne", "settings.json")
}

// readProjectLayer reads root's .penne/settings.json (none: nil).
func readProjectLayer(root string) (json.RawMessage, error) {
	b, err := os.ReadFile(projectSettingsFile(root))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return config.ParseLayer(b)
}

// settingsLayers are the layers over the user's settings, lowest first.
func (s *State) settingsLayers() []json.RawMessage {
	return []json.RawMessage{s.space.project, s.space.settings}
}

// userSettings is what of the settings in use is the user's own, as the
// user's file keeps it: the layers' keys taken back off.
func (s *State) userSettings() (config.Settings, error) {
	return config.Underlay(s.settings.cfg, s.settings.disk, s.settingsLayers()...)
}

// layered is the user's settings c with the layers on top: the settings
// in use. With layers that cannot be read, c itself.
func (s *State) layered(c config.Settings) config.Settings {
	out, err := config.Overlay(c, s.settingsLayers()...)
	if err != nil {
		return c
	}
	return out
}

// adoptLayers makes project and settings the layers over the user's
// settings, applying the difference at once.
func (s *State) adoptLayers(project, settings json.RawMessage, fx flatte.Effects[State]) {
	if bytes.Equal(project, s.space.project) && bytes.Equal(settings, s.space.settings) {
		return
	}
	user, err := s.userSettings()
	if err != nil {
		user = s.settings.disk
	}
	s.space.project, s.space.settings = project, settings
	if next := s.layered(user); !config.Equal(next, s.settings.cfg) {
		s.useSettings(next, fx)
	}
}

// NewIn returns the state for a kept workspace (a launch from the app
// reopens the last one).
func NewIn(info restore.Info) *State {
	s := New(info.Root)
	if info.ID != restore.FolderID(info.Root) {
		s.space = space{id: info.ID, name: info.Name, file: info.File}
	}
	return s
}

// keptWorkspaces are the workspaces kept in dir whose folder is still
// there, most recent first (restore.List).
func keptWorkspaces(dir string) []restore.Info {
	var out []restore.Info
	for _, info := range restore.List(dir) {
		if st, err := os.Stat(info.Root); err == nil && st.IsDir() {
			out = append(out, info)
		}
	}
	return out
}

// workspaceIcon is a workspace's mark in lists: a folder's own is a
// folder, a named one (or one of several folders) folders.
func workspaceIcon(info restore.Info) layout.IconName {
	if info.Name == "" && len(info.Folders) == 0 {
		return layout.IconFolder
	}
	return layout.IconFolders
}

// workspaceDetail is what a list says of a workspace beside its title:
// its folder, or its folders' names.
func (s *State) workspaceDetail(info restore.Info) string {
	detail := s.tildePath(info.Root)
	if len(info.Folders) > 0 {
		names := []string{filepath.Base(info.Root)}
		for _, f := range info.Folders {
			names = append(names, filepath.Base(f))
		}
		detail = strings.Join(names, ", ")
	}
	if info.File != "" {
		detail += " · " + filepath.Base(info.File)
	}
	return detail
}

// workspaceDetailEnd is how much of workspaceDetail a cut keeps at its
// end: a path's last folder (and the file after it), so "~/Projects/…/penne"
// still says which folder it is; a list of names is cut at its end.
func workspaceDetailEnd(info restore.Info) int {
	if len(info.Folders) > 0 {
		return 0
	}
	end := len(filepath.Base(info.Root)) + 1 // with its separator
	if info.File != "" {
		end += len(" · " + filepath.Base(info.File))
	}
	return end
}

// openWorkspace opens a kept workspace (keeping the one open), from a
// list: the welcome, the switcher, the launcher.
func (s *State) openWorkspace(info restore.Info, fx flatte.Effects[State]) {
	if !s.noFolder && info.ID == s.workspaceID() {
		return
	}
	if info.File != "" {
		s.openWorkspaceFile(info.File, fx)
		return
	}
	s.requestSwitchTo(switchTarget{id: info.ID, root: info.Root, space: space{name: info.Name}}, fx)
}

// openWorkspaceFile opens the workspace saved as the file at path (File ▸
// Open Workspace…, Finder, `penne x.penne-workspace`), read off the loop.
func (s *State) openWorkspaceFile(path string, fx flatte.Effects[State]) {
	path, err := filepath.Abs(path)
	if err != nil {
		s.notice = err.Error()
		return
	}
	home, _ := s.deps.homeDir()
	flatte.Go(fx, "open.workspaceFile",
		func(context.Context) (restore.Shared, error) { return readWorkspaceFile(path, home) },
		func(s *State, sh restore.Shared, err error) {
			if err != nil {
				s.notice = err.Error()
				return
			}
			s.openSharedWorkspace(path, sh, fx)
		})
}

// readWorkspaceFile reads the workspace file at path and checks its first
// folder is one; its error says so for the notice line.
func readWorkspaceFile(path, home string) (restore.Shared, error) {
	sh, err := restore.ReadShared(path)
	if err != nil {
		return sh, errors.New("Could not open the workspace: " + err.Error())
	}
	if st, err := os.Stat(sh.Folders[0]); err != nil || !st.IsDir() {
		return sh, errors.New("Could not open the workspace: " + tildeIn(home, sh.Folders[0]) + " is not a folder")
	}
	return sh, nil
}

// openSharedWorkspace opens sh, read from the workspace file at path.
func (s *State) openSharedWorkspace(path string, sh restore.Shared, fx flatte.Effects[State]) {
	if !s.noFolder && path == s.workspaceID() {
		return
	}
	s.requestSwitchTo(switchTarget{id: path, root: sh.Folders[0], space: space{name: sh.Name, file: path}}, fx)
}

// openWorkspaceDialog is File ▸ Open Workspace…: a workspace file.
func (s *State) openWorkspaceDialog(fx flatte.Effects[State]) {
	dir, _ := filepath.Abs(s.root)
	flatte.OpenFile(fx, "open.workspace", flatte.OpenDialog{Title: "Open Workspace", Directory: dir, Types: []string{strings.TrimPrefix(restore.FileExt, ".")}},
		func(s *State, paths []string, err error) {
			switch {
			case err != nil:
				s.notice = "Could not show the open dialog: " + err.Error()
			case len(paths) > 0:
				s.openWorkspaceFile(paths[0], fx)
			}
		})
}

// newWorkspaceDialog is File ▸ New Workspace…: its folders, then its name.
func (s *State) newWorkspaceDialog(fx flatte.Effects[State]) {
	flatte.OpenFile(fx, "open.newWorkspace", flatte.OpenDialog{Title: "New Workspace: Choose Its Folders", Directory: besideProject(s.project()), Folders: true, Multiple: true},
		func(s *State, paths []string, err error) {
			switch {
			case err != nil:
				s.notice = "Could not show the open dialog: " + err.Error()
			case len(paths) > 0:
				s.askWorkspaceName(askNewWorkspace, "", paths)
			}
		})
}

// askWorkspaceName opens the prompt for a workspace's name: a new one's
// (its folders), or workspace id's ("" the one open).
func (s *State) askWorkspaceName(ask promptAsk, id string, folders []string) {
	s.closeOverlay()
	p := prompt{open: true, ask: ask, workspace: id, folders: folders}
	name := ""
	switch {
	case ask == askNewWorkspace:
		var names []string
		for _, f := range folders {
			names = append(names, filepath.Base(f))
		}
		name = strings.Join(names, " + ")
	case id == "" || id == s.workspaceID():
		name = s.workspaceTitle()
	default:
		for _, info := range s.switcher.list {
			if info.ID == id {
				name = info.Title()
			}
		}
	}
	p.query.InsertText(name)
	p.query.SelectAll()
	s.prompt = p
}

// nameWorkspace does what the workspace prompt asked: names a new
// workspace and opens it, or renames one.
func (s *State) nameWorkspace(p prompt, fx flatte.Effects[State]) {
	name := strings.TrimSpace(p.query.Value)
	if name == "" {
		s.notice = "A workspace needs a name"
		return
	}
	switch {
	case p.ask == askNewWorkspace:
		s.createWorkspace(name, p.folders, fx)
	case p.workspace == "" || p.workspace == s.workspaceID():
		s.space.name = name
		s.writeState(fx)
	case s.restore.dir != "":
		if err := restore.Rename(s.restore.dir, p.workspace, name); err != nil {
			s.notice = "Could not rename the workspace: " + err.Error()
		}
		s.refreshSwitcher(fx)
	}
}

// createWorkspace makes a workspace called name of folders (the first its
// root) and opens it.
func (s *State) createWorkspace(name string, folders []string, fx flatte.Effects[State]) {
	root := folders[0]
	if s.restore.dir == "" { // nothing kept: the folders open as they are
		s.requestSwitch(root, nil, fx)
		return
	}
	id := restore.NewID()
	if err := restore.Create(s.restore.dir, id, root, restore.Workspace{Name: name, Folders: folders[1:]}); err != nil {
		s.notice = "Could not make the workspace: " + err.Error()
		return
	}
	s.requestSwitchTo(switchTarget{id: id, root: root, space: space{name: name}}, fx)
}

// saveWorkspaceAsDialog is File ▸ Save Workspace As…: the workspace is
// written as a file to share (its name, folders and settings), and is
// that file's from then on.
func (s *State) saveWorkspaceAsDialog(fx flatte.Effects[State]) {
	dir, name := s.rootAbs(), s.workspaceTitle()
	if s.space.file != "" {
		dir = filepath.Dir(s.space.file)
	}
	flatte.SaveFile(fx, "save.workspace", flatte.SaveDialog{Title: "Save Workspace As", Directory: dir, Name: name + restore.FileExt, Types: []string{strings.TrimPrefix(restore.FileExt, ".")}},
		func(s *State, path string, err error) {
			switch {
			case err != nil:
				s.notice = "Could not show the save dialog: " + err.Error()
			case path != "":
				s.saveWorkspaceAs(path, fx)
			}
		})
}

// saveWorkspaceAs writes the workspace open as the file at path and makes
// it that file's workspace.
func (s *State) saveWorkspaceAs(path string, fx flatte.Effects[State]) {
	path, err := filepath.Abs(path)
	if err != nil {
		s.notice = err.Error()
		return
	}
	if !restore.IsWorkspaceFile(path) {
		path += restore.FileExt
	}
	name := s.space.name
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	w := s.snapshot()
	sh := restore.Shared{Name: name, Folders: append([]string{s.rootAbs()}, w.Folders...), Settings: s.space.settings}
	if err := restore.WriteShared(path, sh); err != nil {
		s.notice = "Could not save the workspace: " + err.Error()
		return
	}
	if s.restore.dir != "" && s.restore.loaded {
		s.keepState()
		if err := restore.Move(s.restore.dir, s.workspaceID(), path); err != nil {
			// Its session is still under the old ID: switching IDs now would
			// leave it behind and start an empty one.
			s.notice = "Could not keep the workspace with " + s.tildePath(path) + ": " + err.Error()
			return
		}
	}
	s.space.id, s.space.file, s.space.name = path, path, name
	s.space.shared, _ = restore.MarshalShared(path, sh)
	s.notice = "Saved the workspace as " + s.tildePath(path)
	s.writeState(fx)
}

// removeWorkspaceFolder is File ▸ Remove Folder from Workspace: the added
// folder the Files cursor is in.
func (s *State) removeWorkspaceFolder(fx flatte.Effects[State]) {
	if f := s.cursorFolder(); f != nil {
		s.removeFolder(f.path, fx)
	}
}

// cursorFolder is the added folder the Files cursor is in (nil: the
// root's, or none).
func (s *State) cursorFolder() *folder {
	return s.folderOf(strings.TrimSuffix(s.tree.CursorID(), placeholderSuffix))
}

// busyPlainTerminals are the terminals leaving the workspace would stop in
// the middle of a command: plain shells (no zmx session keeps them) whose
// command is still running.
func (s *State) busyPlainTerminals() []*terminal {
	var out []*terminal
	for _, tm := range s.terms.list {
		if tm.session == "" && terminalBusy(tm) {
			out = append(out, tm)
		}
	}
	return out
}

// terminalBusy reports whether tm's shell is running a command: another
// process group has its terminal, or its integration marked a command
// that has not ended.
func terminalBusy(tm *terminal) bool {
	if tm.exited {
		return false
	}
	if p, ok := tm.proc.(interface{ Busy() bool }); ok && p.Busy() {
		return true
	}
	cmds := tm.screen.Commands()
	return len(cmds) > 0 && cmds[len(cmds)-1].Ran && !cmds[len(cmds)-1].Ended
}

// confirmStopBusy asks before leaving the workspace (what: "leaving this
// workspace", "quitting") stops the commands n plain shells are running;
// idle ones end without a question. leave runs once the user agreed
// (their button), stay (nil: nothing) when they did not.
func (s *State) confirmStopBusy(n int, what, button string, leave, stay func(*State), fx flatte.Effects[State]) {
	if s.confirmingQuit {
		return
	}
	s.confirmingQuit = true
	title := "1 terminal is running a command that will stop"
	if n > 1 {
		title = strconv.Itoa(n) + " terminals are running commands that will stop"
	}
	flatte.Alert(fx, "switch.busy", flatte.AlertDialog{
		Title:   title,
		Message: "Their shells are not kept in zmx, so " + what + " ends them.",
		Buttons: []string{button, "Cancel"},
	}, func(s *State, choice int, err error) {
		s.confirmingQuit = false
		switch {
		case err == nil && choice == 0:
			leave(s)
			return
		case err != nil: // no dialogs on this host: never stop them silently
			s.notice = title + ": end it before " + what
		}
		if stay != nil {
			stay(s)
		}
	})
}
