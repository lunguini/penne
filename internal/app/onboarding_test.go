package app

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/restore"
)

// withWelcome shows the welcome on a first launch, with agents on PATH.
func withWelcome(agents ...string) testOption {
	return func(d *deps) {
		d.welcome = true
		d.findProgram = func(p string) bool { return slices.Contains(agents, p) }
	}
}

// chooseOnboard picks option i of the welcome's choice key, through its
// popup when the page is too narrow for the options side by side.
func chooseOnboard(t *testing.T, d *flatest.Driver[State], key string, i int) {
	t.Helper()
	option := onboardChoice + key + ":" + strconv.Itoa(i)
	if _, ok := onScreen(d)[option]; !ok {
		clickID(t, d, onboardChoice+key)
		d.Settle()
	}
	clickID(t, d, option)
	d.Settle()
}

// scrollWelcome turns the wheel over the welcome n notches down.
func scrollWelcome(t *testing.T, d *flatest.Driver[State], n int) {
	t.Helper()
	r, ok := onScreen(d)[idOnboardView]
	if !ok {
		t.Fatalf("no welcome page:\n%s", frameText(d.Frame()))
	}
	for range n {
		d.Send(flatte.MouseEvent{X: r.X + 3, Y: r.Y + 3, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	}
	d.Settle()
}

// clickRow presses a list row by its title, at its left.
func clickRow(t *testing.T, d *flatest.Driver[State], id string) {
	t.Helper()
	r, ok := onScreen(d)[id]
	if !ok {
		t.Fatalf("no %q on screen:\n%s", id, frameText(d.Frame()))
	}
	clickXY(d, r.X+2, r.Y)
}

// readSaved is the settings file as saved.
func readSaved(t *testing.T, dir string) config.Settings {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A first launch welcomes: the choices take effect at once and are
// saved, Esc skips it, and the next launch does not show it again.
func TestFirstLaunchWelcomesAndSavesItsChoices(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), t.TempDir()
	d := launch(t, root, stateAt(dir), withWelcome("claude", "codex"))
	s := d.State()
	frame := frameText(d.Frame())
	if !s.onboard.shown || !strings.Contains(frame, "Welcome to Penne") {
		t.Fatalf("no welcome on a first launch:\n%s", frame)
	}
	if s.focused() != PaneEditor {
		t.Fatalf("focus %v, want the editor", s.focused())
	}
	if !strings.Contains(frame, "None yet: a folder you open") || strings.Contains(frame, "Get Started") {
		t.Fatalf("recents not shown, or the page not taller than the pane:\n%s", frame)
	}
	scrollWelcome(t, d, 40) // the wheel scrolls the page to its end
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Claude Code and Codex") || !strings.Contains(frame, "Get Started") {
		t.Fatalf("agents not shown at the page's end:\n%s", frame)
	}

	if !strings.Contains(frameText(d.Frame()), "Connect Claude Code…") {
		t.Fatalf("Claude Code is on PATH and cannot be connected from the page:\n%s", frameText(d.Frame()))
	}
	chooseOnboard(t, d, keyKeymap, slices.IndexFunc(keymapOptions, func(o appearanceOption) bool { return o.value == "intellij" }))
	chooseOnboard(t, d, keyMode, 2) // Dark
	theme := slices.IndexFunc(themeOptions, func(o appearanceOption) bool { return o.value != "" })
	chooseOnboard(t, d, keyTheme, theme)
	c := d.State().settings.cfg
	if c.Keymap.Preset != "intellij" || c.Appearance.Mode != config.ModeDark || c.Appearance.Theme != themeOptions[theme].value {
		t.Fatalf("choices not applied: %+v %+v", c.Keymap, c.Appearance)
	}
	if d.State().settings.frameAppearance() != flatte.AppearanceDark {
		t.Fatal("the dark choice does not show at once")
	}
	if got := d.State().settings.keymap.Selected(); keymapOptions[got].value != "intellij" {
		t.Fatalf("the Settings page's keymap shows %d", got)
	}
	saved := readSaved(t, dir)
	if saved.Keymap.Preset != "intellij" || saved.Appearance.Mode != config.ModeDark || saved.Welcomed {
		t.Fatalf("saved %+v %+v welcomed %v", saved.Keymap, saved.Appearance, saved.Welcomed)
	}
	if !d.State().onboard.shown || !strings.Contains(frameText(d.Frame()), "Get Started") {
		t.Fatal("a choice closed the welcome")
	}

	d.Send(key(flatte.KeyEscape))
	d.Settle()
	if d.State().onboard.shown || strings.Contains(frameText(d.Frame()), "Welcome to Penne") {
		t.Fatal("Esc did not skip the welcome")
	}
	if !readSaved(t, dir).Welcomed {
		t.Fatal("skipping did not save Welcomed")
	}

	again := launch(t, root, stateAt(dir), withWelcome())
	if again.State().onboard.shown {
		t.Fatal("the welcome showed again after it was skipped")
	}
}

// Skip is one click; a settings file already there means no welcome.
func TestWelcomeSkipAndExistingSettings(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), t.TempDir()
	d := launch(t, root, stateAt(dir), withWelcome())
	scrollWelcome(t, d, 40)
	clickID(t, d, idOnboardSkip)
	d.Settle()
	if d.State().onboard.shown || !readSaved(t, dir).Welcomed {
		t.Fatal("Skip did not close and save the welcome")
	}

	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "settings.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if launch(t, root, stateAt(other), withWelcome()).State().onboard.shown {
		t.Fatal("a launch with a settings file welcomed")
	}
}

// View ▸ Show Welcome brings it back, listing recent projects; one opens
// with a click.
func TestShowWelcomeListsAndOpensRecentProjects(t *testing.T) {
	t.Parallel()
	dir, root, recent := t.TempDir(), t.TempDir(), restoreRoot(t, map[string]string{"main.go": "package main\n"})
	var c restore.Checkpoint
	if err := c.Save(dir, restore.FolderID(recent), recent, restore.Workspace{}); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(dir))
	if d.State().onboard.shown {
		t.Fatal("welcomed with recent projects")
	}
	d.Send(flatte.MenuEvent{ID: mShowWelcome})
	d.Settle()
	frame := frameText(d.Frame())
	if !d.State().onboard.shown || !strings.Contains(frame, filepath.Base(recent)) {
		t.Fatalf("Show Welcome: shown %v\n%s", d.State().onboard.shown, frame)
	}
	clickRow(t, d, recentRow(t, d.State(), recent))
	s := d.State()
	if s.onboard.shown || realPath(s.root) != realPath(recent) {
		t.Fatalf("root %q after opening %q (welcome shown %v)", s.root, recent, s.onboard.shown)
	}
}

// With no folder open, the empty state lists the recent projects too, and
// a first launch with no folder welcomes instead of asking for one.
func TestNoFolderOffersRecentProjects(t *testing.T) {
	t.Parallel()
	d, _, stateDir, _ := launchWithoutFolder(t)
	if _, ok := d.Dialog(); !ok {
		t.Fatal("no Open Folder dialog without a welcome")
	}
	d.Answer(flatte.DialogResult{})
	d.Settle()
	if rows := d.State().recentRows(); len(rows) != 0 {
		t.Fatalf("%d recent rows with no session", len(rows))
	}
	recent := restoreRoot(t, map[string]string{"a.go": "package a\n"})
	var c restore.Checkpoint
	if err := c.Save(stateDir, restore.FolderID(recent), recent, restore.Workspace{}); err != nil {
		t.Fatal(err)
	}
	d.State().onboard.recent = restore.List(stateDir)
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "No folder open") || !strings.Contains(frame, filepath.Base(recent)) {
		t.Fatalf("no recent project in the empty state:\n%s", frame)
	}
	clickRow(t, d, onboardRecent+"0")
	if s := d.State(); s.noFolder || realPath(s.root) != realPath(recent) {
		t.Fatalf("root %q, noFolder %v", s.root, s.noFolder)
	}
}

func TestFirstLaunchWithoutFolderWelcomesInsteadOfAsking(t *testing.T) {
	t.Parallel()
	s := NewWithoutFolder(t.TempDir())
	applyTestDeps(t, s, stateAt(t.TempDir()), withWelcome())
	d := flatest.Start(App(s), 160)
	t.Cleanup(d.Close)
	d.Settle()
	if _, asked := d.Dialog(); asked || !d.State().onboard.shown {
		t.Fatalf("dialog %v, welcome %v", asked, d.State().onboard.shown)
	}
	clickID(t, d, idOnboardOpen)
	d.Settle()
	if dlg, ok := d.Dialog(); !ok || dlg.Open == nil || !dlg.Open.Folders {
		t.Fatalf("Open Folder… did not ask for a folder: %+v", dlg)
	}
}

// Opening a recent project from the welcome leaves this one as a switch
// does: its state is kept, and the welcome lists it next time.
func TestWelcomeRecentKeepsTheProjectLeft(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root := restoreRoot(t, map[string]string{"a.go": "package a\n"})
	recent := restoreRoot(t, map[string]string{"main.go": "package main\n"})
	var c restore.Checkpoint
	if err := c.Save(dir, restore.FolderID(recent), recent, restore.Workspace{}); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(dir))
	openAll(t, d, "a.go")
	typeText(d, "x")
	d.Send(flatte.MenuEvent{ID: mShowWelcome})
	d.Settle()
	clickRow(t, d, recentRow(t, d.State(), recent))
	if s := d.State(); realPath(s.root) != realPath(recent) {
		t.Fatalf("root %q after opening %q", s.root, recent)
	}
	d.Send(flatte.MenuEvent{ID: mShowWelcome})
	d.Settle()
	if frame := frameText(d.Frame()); !strings.Contains(frame, filepath.Base(root)) {
		t.Fatalf("the project left is not among the recent ones:\n%s", frame)
	}
	clickRow(t, d, recentRow(t, d.State(), root))
	waitFor(t, d, "a.go back", func(s *State) bool { f := s.files["a.go"]; return f != nil && f.ready() })
	if f := d.State().files["a.go"]; !f.doc.Dirty() || !strings.HasPrefix(lineText(f, 0), "x") {
		t.Fatalf("the unsaved edit of the project left is lost: %q", lineText(f, 0))
	}
}

// recentRow is the welcome's row of root's own workspace (the list holds
// the open one too, which shows no row).
func recentRow(t *testing.T, s *State, root string) string {
	t.Helper()
	for i, info := range s.onboard.recent {
		if info.ID == restore.FolderID(root) {
			return onboardRecent + strconv.Itoa(i)
		}
	}
	t.Fatalf("no recent row for %s: %+v", root, s.onboard.recent)
	return ""
}

// A file opened while the welcome shows, shows in its place.
func TestAFileOpenedOverTheWelcomeShows(t *testing.T) {
	t.Parallel()
	d, _ := closable(t, withWelcome())
	s := d.State()
	if !s.onboard.shown {
		t.Fatal("no welcome")
	}
	d.Send(flatte.MenuEvent{ID: mGoToFile})
	typeText(d, "long")
	d.Settle()
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.onboard.shown || !strings.Contains(frameText(d.Frame()), "package x") {
		t.Fatalf("long.go does not show:\n%s", frameText(d.Frame()))
	}
}
