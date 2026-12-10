package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/restore"
)

// Switching keeps each workspace's terminals: the one left lets go of its
// shells (kept in zmx), the one opened starts its own again.
func TestSwitchingKeepsEachWorkspacesTerminals(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh") // no history integration: not parallel
	state := stateAt(withState(t))
	first, second := realPath(t.TempDir()), realPath(t.TempDir())
	runs, start := fakeStart(t)
	d := launch(t, first, state, start)
	d.Send(flatte.MenuEvent{ID: mNewTerm})
	d.Settle()
	*runs = nil
	openVia(t, d, true, second)
	s := d.State()
	if s.rootAbs() != second || len(s.terms.list) != 0 || len(*runs) != 0 {
		t.Fatalf("the second workspace has terminals %d (started %v)", len(s.terms.list), *runs)
	}
	d.Send(flatte.MenuEvent{ID: mNewTerm})
	d.Settle()
	if got := *runs; len(got) != 1 || got[0][0] != second {
		t.Fatalf("the second workspace's terminal started %v", got)
	}
	*runs = nil
	openVia(t, d, true, first)
	if got := *runs; len(got) != 1 || got[0][0] != first || len(s.terms.list) != 1 {
		t.Fatalf("back in the first workspace: started %v, terminals %d", got, len(s.terms.list))
	}
}

// File ▸ New Workspace… asks for its folders, then its name, and opens it:
// the first folder its root, the others added; the one left stays kept.
func TestNewWorkspaceFromTheFileMenu(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	a := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	b := realPath(restoreRoot(t, map[string]string{"b.txt": "b\n"}))
	home := realPath(restoreRoot(t, map[string]string{"home.txt": "home\n"}))
	d := launch(t, home, stateAt(dir))
	openAll(t, d, "home.txt")
	d.Send(flatte.MenuEvent{ID: mNewWorkspace})
	dlg, ok := d.Dialog()
	if !ok || dlg.Open == nil || !dlg.Open.Folders || !dlg.Open.Multiple {
		t.Fatalf("no folder dialog: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Paths: []string{a, b}})
	d.Settle()
	s := d.State()
	if s.activeOverlay() != overlayPrompt || s.prompt.query.Value != filepath.Base(a)+" + "+filepath.Base(b) {
		t.Fatalf("no name prompt: %+v", s.prompt)
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Names the new workspace of") {
		t.Fatalf("the prompt does not say what it names:\n%s", frame)
	}
	typeText(d, "Both") // replaces the selected default
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.rootAbs() != a || s.space.name != "Both" || s.folderOf(b) == nil || s.workspaceTitle() != "Both" {
		t.Fatalf("new workspace: root %q name %q folders %v", s.rootAbs(), s.space.name, rowIDs(s))
	}
	if !strings.Contains(frameText(d.Frame()), "Both") {
		t.Fatal("the title bar does not name the workspace")
	}
	if len(s.activeTabs()) != 0 {
		t.Fatalf("the new workspace took the old one's tabs: %v", tabPaths(s))
	}
	if last, _ := restore.Last(dir); last.Name != "Both" { // recorded once it opened, without waiting for a save
		t.Fatalf("Last = %+v", last)
	}
	list := restore.List(dir)
	if len(list) < 2 || list[0].Name != "Both" || !slices.Equal(list[0].Folders, []string{b}) || list[1].Root != home {
		t.Fatalf("kept workspaces %+v", list)
	}
	// The one left comes back with its tab.
	d.Send(flatte.MenuEvent{ID: mSwitchWorkspace})
	chooseWorkspace(t, d, home)
	if s.rootAbs() != home || s.currentFile().path != "home.txt" || s.space.name != "" {
		t.Fatalf("back home: root %q file %q name %q", s.rootAbs(), s.currentFile().path, s.space.name)
	}
}

// chooseWorkspace clicks the switcher's row of root's own workspace.
func chooseWorkspace(t *testing.T, d *flatest.Driver[State], root string) {
	t.Helper()
	d.Settle()
	s := d.State()
	if !s.switcher.open {
		t.Fatal("the switcher is not open")
	}
	i := slices.IndexFunc(s.switcherChoices(), func(info restore.Info) bool { return info.ID == restore.FolderID(root) })
	if i < 0 {
		t.Fatalf("no row for %s: %+v", root, s.switcherChoices())
	}
	clickTarget(t, d, spaceRowPrefix+strconv.Itoa(i))
	d.Settle()
}

// The title bar's switcher lists the workspaces with their folders, the
// open one checked; it filters as typed, opens one with a press, and a
// row's menu renames it or takes it off the list.
func TestWorkspaceSwitcherWalk(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	a := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	b := realPath(restoreRoot(t, map[string]string{"b.txt": "b\n"}))
	if err := restore.Save(dir, b, restore.Workspace{Panes: []restore.Pane{{Tabs: []restore.Tab{{Path: "b.txt"}}}}, Path: "b.txt"}); err != nil {
		t.Fatal(err)
	}
	both := restore.NewID()
	if err := (*restore.Checkpoint)(nil).Save(dir, both, b, restore.Workspace{Name: "Both", Folders: []string{a}}); err != nil {
		t.Fatal(err)
	}
	d := launch(t, a, stateAt(dir))
	s := d.State()
	clickTarget(t, d, idSpaceButton)
	d.Settle()
	if !s.switcher.open {
		t.Fatal("a press on the workspace's name did not open the switcher")
	}
	frame := frameText(d.Frame())
	for _, want := range []string{"Both", filepath.Base(b) + ", " + filepath.Base(a), "New Workspace…", "Save As…", "✓"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("the switcher does not show %q:\n%s", want, frame)
		}
	}
	if choices := s.switcherChoices(); len(choices) != 3 || choices[0].Root != a {
		t.Fatalf("choices %+v", choices)
	}
	// The picker's step keys: ⌃J/⌃K a row, Page Down/Up to the ends.
	ctrl := func(r rune) flatte.KeyEvent {
		return flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: r, Mod: flatte.ModCtrl}
	}
	for _, step := range []struct {
		k    flatte.KeyEvent
		want int
	}{{ctrl('j'), 1}, {key(flatte.KeyPageDown), 2}, {ctrl('k'), 1}, {key(flatte.KeyPageUp), 0}, {key(flatte.KeyDown), 1}, {key(flatte.KeyUp), 0}} {
		d.Send(step.k)
		if s.switcher.cursor != step.want || s.switcher.query.Value != "" {
			t.Fatalf("after %+v: cursor %d, query %q; want cursor %d", step.k, s.switcher.cursor, s.switcher.query.Value, step.want)
		}
	}
	typeText(d, "bot")
	if choices := s.switcherChoices(); len(choices) != 1 || choices[0].Name != "Both" {
		t.Fatalf("filtered %+v", choices)
	}
	d.Send(key(flatte.KeyEscape))
	if s.switcher.open {
		t.Fatal("Esc left the switcher open")
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'o', Mod: flatte.ModCtrl | flatte.ModAlt})
	d.Settle()
	if !s.switcher.open || s.switcher.query.Value != "" {
		t.Fatal("⌃⌥O did not open the switcher afresh")
	}
	chooseWorkspace(t, d, b)
	if s.rootAbs() != b || s.space.name != "" || s.currentFile().path != "b.txt" {
		t.Fatalf("b's workspace: root %q name %q file %q", s.rootAbs(), s.space.name, s.currentFile().path)
	}

	// A row's menu: rename the workspace left, take Both off the list.
	d.Send(flatte.MenuEvent{ID: mSwitchWorkspace})
	d.Settle()
	rowOfRoot := func(name, root string) string {
		i := slices.IndexFunc(s.switcherChoices(), func(info restore.Info) bool { return info.Root == root && info.Name == name })
		if i < 0 {
			t.Fatalf("no row for %s %s: %+v", name, root, s.switcherChoices())
		}
		return spaceRowPrefix + strconv.Itoa(i)
	}
	if got := labels(s, rowOfRoot("", b)); !slices.Equal(got, []string{"Open", "Rename…"}) { // Remove from List is off for the open one
		t.Fatalf("the open workspace's menu %v", got)
	}
	pick(t, d, rowOfRoot("", a), "Rename…")
	if s.activeOverlay() != overlayPrompt || s.prompt.query.Value != filepath.Base(a) {
		t.Fatalf("no rename prompt: %+v", s.prompt)
	}
	typeText(d, "Alpha")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(flatte.MenuEvent{ID: mSwitchWorkspace})
	d.Settle()
	pick(t, d, rowOfRoot("Both", b), "Remove from List")
	d.Settle()
	var names []string
	for _, info := range restore.List(dir) {
		names = append(names, info.Title())
	}
	if slices.Contains(names, "Both") || !slices.Contains(names, "Alpha") {
		t.Fatalf("kept workspaces %v", names)
	}
}

// Rename Workspace… names the one open; Remove Folder from Workspace
// takes the added folder the Files cursor is in out.
func TestRenameWorkspaceAndRemoveFolder(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	a := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	b := realPath(restoreRoot(t, map[string]string{"b.txt": "b\n"}))
	d := launch(t, a, stateAt(dir))
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mAddFolder})
	d.Answer(flatte.DialogResult{Paths: []string{b}})
	d.Settle()
	d.Send(flatte.MenuEvent{ID: mRenameWorkspace})
	if s.prompt.query.Value != filepath.Base(a) {
		t.Fatalf("rename prompt %q", s.prompt.query.Value)
	}
	typeText(d, "Work")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.workspaceTitle() != "Work" {
		t.Fatalf("title %q", s.workspaceTitle())
	}
	s.selectTreeID(b)
	if item := fileItem(s, mRemoveFolder); item.Disabled || item.Label != "Remove "+filepath.Base(b)+" from Workspace" {
		t.Fatalf("the menu item %+v", item)
	}
	d.Send(flatte.MenuEvent{ID: mRemoveFolder})
	d.Settle()
	if s.folderOf(b) != nil {
		t.Fatal("the folder stayed")
	}
	if item := fileItem(s, mRemoveFolder); !item.Disabled {
		t.Fatal("Remove Folder is on with no added folder chosen")
	}
	if !s.keepState() {
		t.Fatal("not kept")
	}
	if info, _ := restore.Last(dir); info.Name != "Work" || len(info.Folders) != 0 {
		t.Fatalf("kept %+v", info)
	}
}

// When the kept session cannot move to the file's ID, the workspace stays
// the one it was: later saves still reach its session.
func TestSaveWorkspaceAsKeepsTheSessionWhenItCannotMove(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	a := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	d := launch(t, a, stateAt(dir))
	s := d.State()
	was := s.workspaceID()
	if !s.keepState() {
		t.Fatal("not kept")
	}
	store := restore.StoreFile(dir)
	if err := os.Remove(store); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(store, 0o700); err != nil { // unreadable as the store
		t.Fatal(err)
	}
	file := filepath.Join(a, "team"+restore.FileExt)
	s.saveWorkspaceAs(file, flatte.Effects[State]{})
	if s.workspaceID() != was || s.space.file != "" {
		t.Fatalf("the workspace is %q (file %q), its session left at %q", s.workspaceID(), s.space.file, was)
	}
	if !strings.Contains(s.notice, "Could not") {
		t.Fatalf("notice %q", s.notice)
	}
}

// Save Workspace As… writes a file of the workspace's name, folders and
// settings; the workspace is the file's from then on, and the file opens
// it (from Finder) with its settings over the user's.
func TestSaveWorkspaceAsAndOpenTheFile(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	a := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	b := realPath(restoreRoot(t, map[string]string{"b.txt": "b\n"}))
	other := realPath(restoreRoot(t, map[string]string{"o.txt": "o\n"}))
	d := launch(t, a, stateAt(dir))
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mAddFolder})
	d.Answer(flatte.DialogResult{Paths: []string{b}})
	d.Settle()
	openAll(t, d, "a.txt")
	d.Send(flatte.MenuEvent{ID: mSaveWorkspaceAs})
	dlg, ok := d.Dialog()
	if !ok || dlg.Save == nil || dlg.Save.Name != filepath.Base(a)+restore.FileExt || dlg.Save.Directory != a {
		t.Fatalf("no save dialog: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Paths: []string{filepath.Join(a, "team")}})
	d.Settle()
	file := filepath.Join(a, "team"+restore.FileExt)
	var raw struct {
		Name    string   `json:"name"`
		Folders []string `json:"folders"`
	}
	data, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(data, &raw) != nil || raw.Name != "team" || !slices.Equal(raw.Folders, []string{".", b}) {
		t.Fatalf("the file %s: %v", data, err)
	}
	if s.workspaceID() != file || s.workspaceTitle() != "team" {
		t.Fatalf("the workspace is %q %q", s.workspaceID(), s.workspaceTitle())
	}
	if !s.keepState() {
		t.Fatal("not kept")
	}
	for _, info := range restore.List(dir) {
		if info.ID == restore.FolderID(a) {
			t.Fatalf("the folder's own workspace is still kept: %+v", restore.List(dir))
		}
	}

	openVia(t, d, true, other)
	sh, _ := restore.ReadShared(file)
	sh.Settings = json.RawMessage(`{"editor":{"tabWidth":3}}`)
	if err := restore.WriteShared(file, sh); err != nil {
		t.Fatal(err)
	}
	if s.settings.cfg.Editor.TabWidth == 3 {
		t.Fatal("the file's settings apply before it opens")
	}
	d.Send(flatte.OpenFilesEvent{Paths: []string{file}})
	d.Settle()
	if s.rootAbs() != a || s.folderOf(b) == nil || s.workspaceTitle() != "team" || s.currentFile().path != "a.txt" {
		t.Fatalf("the file opened root %q folders %v title %q file %q", s.rootAbs(), rowIDs(s), s.workspaceTitle(), s.currentFile().path)
	}
	if s.settings.cfg.Editor.TabWidth != 3 {
		t.Fatalf("the file's settings: tab width %d", s.settings.cfg.Editor.TabWidth)
	}
}

// A workspace's settings and its root's .penne/settings.json lie over the
// user's (the workspace's on top); a change made in Penne saves only the
// user's own, and leaving the workspace takes its settings off.
func TestWorkspaceSettingsLayerOverTheUsers(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	writeSettings(t, filepath.Join(dir, "settings.json"), `{"editor": {"tabWidth": 8, "softWrap": true}}`)
	a := realPath(restoreRoot(t, map[string]string{
		"a.txt":                "a\n",
		".penne/settings.json": `{"editor": {"tabWidth": 2, "cursor": "underline"}} // the project's` + "\n",
	}))
	plain := realPath(restoreRoot(t, map[string]string{"p.txt": "p\n"}))
	file := filepath.Join(a, "w"+restore.FileExt)
	if err := restore.WriteShared(file, restore.Shared{Folders: []string{a}, Settings: json.RawMessage(`{"editor": {"tabWidth": 4}}`)}); err != nil {
		t.Fatal(err)
	}
	d := flatest.Start(App(testStateAt(t, file, stateAt(dir))), 160)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	if e := s.settings.cfg.Editor; e.TabWidth != 4 || e.Cursor != "underline" || !e.SoftWrap {
		t.Fatalf("layered editor settings %+v", e)
	}
	d.Send(flatte.MenuEvent{ID: mSoftWrap})
	d.Settle()
	saved, err := loadSettingsForTest(filepath.Join(dir, "settings.json"))
	if err != nil || saved.Editor.TabWidth != 8 || saved.Editor.SoftWrap || saved.Editor.Cursor != "" {
		t.Fatalf("the user's file took the layers: %+v, %v", saved.Editor, err)
	}
	if e := s.settings.cfg.Editor; e.TabWidth != 4 || e.SoftWrap {
		t.Fatalf("after the change %+v", e)
	}
	openVia(t, d, true, plain)
	if e := s.settings.cfg.Editor; e.TabWidth != 8 || e.Cursor != "" || e.SoftWrap {
		t.Fatalf("another workspace kept the layers: %+v", e)
	}
	if !config.Equal(s.settings.cfg, saved) {
		t.Fatalf("settings in use %+v, the file %+v", s.settings.cfg.Editor, saved.Editor)
	}
}

// The launcher lists the workspaces kept (the open one marked) and opens
// the one chosen; the welcome lists them too.
func TestLauncherAndWelcomeOpenWorkspaces(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	a := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	b := realPath(restoreRoot(t, map[string]string{"b.txt": "b\n"}))
	both := restore.NewID()
	if err := (*restore.Checkpoint)(nil).Save(dir, both, b, restore.Workspace{Name: "Zebra Team", Folders: []string{a}}); err != nil {
		t.Fatal(err)
	}
	d := launch(t, a, stateAt(dir))
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "zebra")
	d.Settle()
	if len(s.quick.entries) == 0 || s.quick.entries[s.quick.cursor].label != "Zebra Team" || s.quick.entries[s.quick.cursor].group != "Workspaces" {
		t.Fatalf("\"zebra\" picks %+v", s.quick.entries)
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "↩ open workspace") || !strings.Contains(frame, filepath.Base(b)+", "+filepath.Base(a)) {
		t.Fatalf("the launcher's row:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.workspaceID() != both || s.rootAbs() != b || s.folderOf(a) == nil {
		t.Fatalf("opened %q root %q", s.workspaceID(), s.rootAbs())
	}
	d.Send(flatte.MenuEvent{ID: mShowWelcome})
	d.Settle()
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "RECENT WORKSPACES") || len(s.recentRows()) != 1 {
		t.Fatalf("the welcome lists the others, not the open one:\n%s", frame)
	}
	i := slices.IndexFunc(s.onboard.recent, func(info restore.Info) bool { return info.ID == restore.FolderID(a) })
	clickRow(t, d, onboardRecent+strconv.Itoa(i))
	if s.workspaceID() != restore.FolderID(a) {
		t.Fatalf("the welcome's row opened %q", s.workspaceID())
	}
}

// fileItem is the File menu's item id.
func fileItem(s *State, id string) flatte.MenuItem {
	for _, m := range Menus(s) {
		for _, it := range m.Items {
			if it.ID == id {
				return it
			}
		}
	}
	return flatte.MenuItem{}
}

// Leaving a workspace whose plain shells (no zmx) are running commands
// asks first; Cancel stays, Switch goes. Idle plain shells end silently.
func TestSwitchingAsksBeforeStoppingBusyShells(t *testing.T) {
	t.Parallel()
	a, b := realPath(t.TempDir()), realPath(t.TempDir())
	d := launch(t, a)
	s := d.State()
	idle, busy := fakeTerminal(t), fakeTerminal(t)
	idle.feed([]byte("\x1b]133;A\x07$ \x1b]133;B\x07ls\r\n\x1b]133;C\x07a.txt\r\n\x1b]133;D;0\x07"))
	busy.feed([]byte("\x1b]133;A\x07$ \x1b]133;B\x07make serve\r\n\x1b]133;C\x07listening\r\n"))
	addFakeTerminal(s, idle)
	if len(s.busyPlainTerminals()) != 0 {
		t.Fatal("an idle shell counts as busy")
	}
	addFakeTerminal(s, busy)
	if got := s.busyPlainTerminals(); len(got) != 1 || got[0] != busy {
		t.Fatalf("busy %v", got)
	}
	openVia(t, d, true, b)
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || dlg.Alert.Title != "1 terminal is running a command that will stop" || s.rootAbs() != a {
		t.Fatalf("no question before stopping the command: %+v root %q", dlg.Alert, s.rootAbs())
	}
	d.Answer(flatte.DialogResult{Button: 1}) // Cancel
	d.Settle()
	if s.rootAbs() != a || len(s.terms.list) != 2 {
		t.Fatalf("Cancel left: root %q terminals %d", s.rootAbs(), len(s.terms.list))
	}
	busy.session = "penne-kept" // in zmx: kept, so no question
	if len(s.busyPlainTerminals()) != 0 {
		t.Fatal("a shell kept in zmx counts")
	}
	busy.session = ""
	openVia(t, d, true, b)
	d.Answer(flatte.DialogResult{Button: 0}) // Switch
	d.Settle()
	if s.rootAbs() != b || len(s.terms.list) != 0 {
		t.Fatalf("Switch: root %q terminals %d", s.rootAbs(), len(s.terms.list))
	}
}

// A workspace's folder cut short in the switcher keeps its own name at
// the end; a named workspace has the folders mark.
func TestWorkspaceSwitcherKeepsAPathsEnd(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	deep := filepath.Join(t.TempDir(), "a-rather-long-folder-name", "another-long-folder-in-the-way", "and-one-more-level-of-it", "proj")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	deep = realPath(deep)
	if err := restore.Save(dir, deep, restore.Workspace{}); err != nil {
		t.Fatal(err)
	}
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n"}), stateAt(dir))
	d.Send(flatte.MenuEvent{ID: mSwitchWorkspace})
	d.Settle()
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "…/proj") {
		t.Fatalf("the cut path lost its folder's name:\n%s", frame)
	}
	if workspaceIcon(restore.Info{Name: "Both", Root: deep}) != layout.IconFolders {
		t.Fatal("a named workspace is not marked with folders")
	}
}
