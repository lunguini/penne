package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
)

func TestSettingsPageOpensAndSaves(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	d, _ := editing(t, "long.txt", settingsAt(path))
	s := d.State()
	d.Send(cmdKey(','))
	s.settings.group = "agents"
	d.Resize(120, 80) // the whole page in view
	if !s.settingsShown() || s.tabName(settingsTab) != "Settings" || !strings.Contains(frameText(d.Frame()), "Worktree per session") {
		t.Fatalf("settings not shown:\n%s", frameText(d.Frame()))
	}
	for _, p := range s.recent {
		if p == settingsTab {
			t.Fatal("the settings page joined the recent files")
		}
	}
	nth(t, d, "[○ ]", 0) // the group's one switch: worktree per session
	s.settings.group = "terminal"
	d.Settle()
	nth(t, d, "1,000", 0)
	s.settings.group = "agents"
	d.Settle()
	c, err := loadSettingsForTest(path)
	if err != nil || !c.Agents.Worktree || c.Terminal.Scrollback != 1000 {
		t.Fatalf("saved %+v %v", c, err)
	}
	// A text field takes typing and commits on Enter.
	nth(t, d, "   claude", 0) // the agent command field, at its placeholder (x+1 is still the gap; nth clicks +1)
	typeText(d, "codex")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if c, _ := loadSettingsForTest(path); c.Agents.Command != "codex" || s.settings.field != "" {
		t.Fatalf("command %q field %q", c.Agents.Command, s.settings.field)
	}
	// Loaded at startup.
	d2 := flatest.Start(App(testState(t, copyFixture(t), settingsAt(path))), 120)
	t.Cleanup(d2.Close)
	d2.Settle()
	if got := d2.State().settings.cfg; !got.Agents.Worktree || got.Agents.Command != "codex" {
		t.Fatalf("not loaded: %+v", got)
	}
}

func TestEditorSettingsApply(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.settings.cfg.Editor.SpacesForTab = true
	d.Send(key(flatte.KeyTab))
	if got := s.currentFile().doc.Line(0); !strings.HasPrefix(got, "    line") {
		t.Fatalf("soft tab: %q", got)
	}
	s.settings.cfg.Editor.StepScroll = true
	d.Send(trackpad(s, idEditorBody, 0.5))
	if s.activePane().scroll != 0 || s.activePane().frac != 0 {
		t.Fatalf("half a line scrolled with line-by-line on: %d %v", s.activePane().scroll, s.activePane().frac)
	}
	d.Send(trackpad(s, idEditorBody, 0.5))
	if s.activePane().scroll != 1 || s.activePane().frac != 0 {
		t.Fatalf("a whole line: %d %v", s.activePane().scroll, s.activePane().frac)
	}
}

func TestTerminalSettingsApply(t *testing.T) {
	t.Parallel()
	runs, start := fakeStart(t)
	d, _ := editing(t, "long.txt", start)
	s := d.State()
	s.settings.cfg.Terminal.Shell = "/bin/zsh"
	s.settings.cfg.Terminal.Scrollback = 1000
	d.Send(flatte.MenuEvent{ID: mNewTerm})
	tm := s.terms.current()
	if got := strings.Join((*runs)[0][1:], " "); got != "/bin/zsh -l" {
		t.Fatalf("ran %q", got)
	}
	for i := range 1500 {
		tm.feed([]byte(strings.Repeat("x", 3) + string(rune('a'+i%26)) + "\r\n"))
	}
	if n := tm.screen.Scrollback(); n != 1000 {
		t.Fatalf("scrollback %d, want 1000", n)
	}
}

func TestNewAgentSession(t *testing.T) {
	t.Parallel()
	runs, start := fakeStart(t)
	var makeWorktree func(context.Context, string) (string, string, error)
	worktree := func(d *deps) {
		d.newWorktree = func(ctx context.Context, root string) (string, string, error) {
			return makeWorktree(ctx, root)
		}
	}
	d, root := editing(t, "long.txt", start, worktree)
	s := d.State()
	// Worktrees off: the workspace.
	d.Send(flatte.MenuEvent{ID: mNewAgent})
	d.Settle() // installed-agent lookup runs off the loop
	if len(*runs) != 1 || !strings.HasSuffix((*runs)[0][0], strings.TrimPrefix(root, "/private")) {
		t.Fatalf("runs %v (root %s)", *runs, root)
	}
	if !s.terms.open || s.focused() != PaneTerminal || s.terms.current().label != "agent" {
		t.Fatalf("terminal not shown as the agent's")
	}
	// Worktrees on: the session's own.
	s.settings.cfg.Agents.Worktree = true
	wt := filepath.Join(t.TempDir(), "proj-agents", "session-1") // made, as git worktree add does
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	makeWorktree = func(context.Context, string) (string, string, error) {
		return wt, "penne/session-1", nil
	}
	d.Send(flatte.MenuEvent{ID: mNewAgent})
	d.Settle()
	if got := (*runs)[1][0]; got != wt {
		t.Fatalf("ran in %q", got)
	}
	if s.terms.current().label != "session-1" || !strings.Contains(s.notice, "penne/session-1") {
		t.Fatalf("label %q notice %q", s.terms.current().label, s.notice)
	}
	// A failed worktree falls back to the workspace and says why.
	makeWorktree = func(context.Context, string) (string, string, error) {
		return "", "", errors.New("not in a git repository")
	}
	d.Send(flatte.MenuEvent{ID: mNewAgent})
	d.Settle()
	if len(*runs) != 3 || !strings.Contains(s.notice, "not in a git repository") {
		t.Fatalf("fallback: runs %d notice %q", len(*runs), s.notice)
	}
}

func TestSettingsPageScrolls(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(cmdKey(','))
	s.settings.group = "agents"
	d.Resize(120, 20) // shorter than the group
	d.Settle()
	r := s.rects[idSettingsView]
	for range 20 {
		d.Send(flatte.MouseEvent{X: r.X + 5, Y: r.Y + 3, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	}
	if s.settings.scroll.at == 0 || !strings.Contains(frameText(d.Frame()), "Agent terminals on demand") {
		t.Fatalf("scroll %v:\n%s", s.settings.scroll.at, frameText(d.Frame()))
	}
	// The page's end is its padding below the last setting, so the last
	// line of that setting's description shows.
	if !strings.Contains(frameText(d.Frame()), "keeps") || !strings.Contains(frameText(d.Frame()), "running.") {
		t.Fatalf("the last setting is cut off:\n%s", frameText(d.Frame()))
	}
	end := s.settings.scroll
	d.Send(flatte.MouseEvent{X: r.X + 5, Y: r.Y + 3, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	if s.settings.scroll != end {
		t.Fatal("scrolled past the page's end")
	}
}

// TestEscapeOnPagesGoesBackToTheFiles: pages have no buffer; Escape there
// (it crashed on Settings) hands focus to the files.
func TestEscapeOnPagesGoesBackToTheFiles(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, map[string]string{"a.txt": "b\n"})
	d := openWorkspace(t, root, 160)
	for _, open := range []flatte.KeyEvent{cmdKey(','), changedFilesKey} {
		d.Send(open)
		d.Settle()
		if d.State().focused() != PaneEditor {
			t.Fatalf("%+v: the page has no focus", open)
		}
		d.Send(key(flatte.KeyEscape))
		if s := d.State(); s.focused() != PaneTree || !isPage(s.currentFile().path) {
			t.Fatalf("%+v then Escape: focus %v on %q", open, s.focused(), s.currentFile().path)
		}
	}
	// A diff tab, and an editor with nothing open, the same.
	d.Send(cmdKey('w'))
	d.Send(cmdKey('w'))
	d.State().focus.Select(int(PaneTree))
	selectPath(t, d, "a.txt")
	d.Send(showChangesKey)
	d.Settle()
	d.Send(key(flatte.KeyEscape))
	if s := d.State(); s.shownDiff() == nil || s.focused() != PaneTree {
		t.Fatalf("diff then Escape: focus %v on %q", s.focused(), s.currentFile().path)
	}
	d.Send(cmdKey('w'))
	d.State().focus.Select(int(PaneEditor))
	d.Send(key(flatte.KeyEscape))
	if s := d.State(); s.focused() != PaneTree {
		t.Fatalf("empty editor then Escape: focus %v", s.focused())
	}
}

func TestSettingsGroupsListOnTheLeft(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(cmdKey(','))
	d.Resize(140, 50)
	d.Settle()
	frame := frameText(d.Frame())
	for _, want := range []string{"Appearance", "Editor", "Languages", "Agents", "Translucency"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("frame lacks %q:\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "Worktree per session") {
		t.Fatal("another group's settings show")
	}
	s.settings.scroll.at = 3
	nth(t, d, "Languages", 0)
	if s.settings.shownGroup() != "languages" || s.settings.scroll.at != 0 {
		t.Fatalf("group %q scroll %v", s.settings.shownGroup(), s.settings.scroll.at)
	}
	if !strings.Contains(frameText(d.Frame()), "Add an extension") {
		t.Fatalf("the Languages group does not show:\n%s", frameText(d.Frame()))
	}
	s.settings.group = "nonsense"
	if s.settings.shownGroup() != "appearance" {
		t.Fatal("an unknown group does not fall back to the first")
	}
}

func TestSettingsSearchFindsAcrossGroups(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(cmdKey(','))
	d.Resize(160, 60)
	d.Send(flatte.MenuEvent{ID: mFind})
	if s.settings.field != keySettingsSearch {
		t.Fatal("⌘F did not focus the search")
	}
	typeText(d, "font")
	frame := frameText(d.Frame())
	for _, want := range []string{"Search", "Interface font", "Code font"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("search lacks %q:\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "Worktree per session") || strings.Contains(frame, "Translucency") {
		t.Fatalf("search shows settings that do not match:\n%s", frame)
	}
	typeText(d, " zzz")
	if !strings.Contains(frameText(d.Frame()), "No settings match") {
		t.Fatalf("no empty state:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEscape))
	if s.settings.query.Value != "" || s.settings.field != "" {
		t.Fatal("Esc did not end the search")
	}
	// ↑/↓ move through the groups while no field has focus.
	d.Send(key(flatte.KeyDown))
	if s.settings.shownGroup() != "editor" {
		t.Fatalf("↓ showed %q", s.settings.shownGroup())
	}
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyUp))
	if s.settings.shownGroup() != "appearance" {
		t.Fatalf("↑ showed %q", s.settings.shownGroup())
	}
}

func TestAChangedSettingResets(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	d, _ := editing(t, "long.txt", settingsAt(path))
	s := d.State()
	d.Send(cmdKey(','))
	s.settings.group = "agents"
	d.Resize(160, 60)
	if strings.Contains(frameText(d.Frame()), "↺") {
		t.Fatal("a default setting offers a reset")
	}
	nth(t, d, "[○ ]", 0) // worktree on
	if !s.settings.cfg.Agents.Worktree || !strings.Contains(frameText(d.Frame()), "↺") {
		t.Fatalf("no reset for a changed setting:\n%s", frameText(d.Frame()))
	}
	nth(t, d, "↺", 0)
	d.Settle()
	if s.settings.cfg.Agents.Worktree {
		t.Fatal("reset did not turn it off")
	}
	if c, _ := loadSettingsForTest(path); c.Agents.Worktree {
		t.Fatal("the reset was not saved")
	}
	s.settings.cfg.Agents.Command = "codex"
	s.settings.cmd.InsertText("codex")
	s.resetSetting(keyAgentCommand, flatte.Effects[State]{})
	if s.settings.cfg.Agents.Command != "" || s.settings.cmd.Value != "" {
		t.Fatalf("command %q field %q", s.settings.cfg.Agents.Command, s.settings.cmd.Value)
	}
}

func TestLanguagesAddsAnExtension(t *testing.T) {
	t.Parallel()
	path := freshSettings(t)
	d, _ := editing(t, "long.txt", settingsAt(path))
	s := d.State()
	d.Send(cmdKey(','))
	s.settings.group = "languages"
	d.Resize(160, 60)
	nth(t, d, "Language…", 0)
	if s.language.open || !strings.Contains(s.notice, "extension") {
		t.Fatalf("no extension: open %v notice %q", s.language.open, s.notice)
	}
	nth(t, d, ".ext", 0)
	typeText(d, "ZZ")
	nth(t, d, "Language…", 0)
	if !s.language.open || s.language.ext != ".zz" {
		t.Fatalf("picker open %v ext %q", s.language.open, s.language.ext)
	}
	typeText(d, "python")
	d.Send(key(flatte.KeyEnter))
	if s.language.open || s.settings.cfg.LanguageExtensions[".zz"] != "python" {
		t.Fatalf("not added: %v", s.settings.cfg.LanguageExtensions)
	}
	d.Settle()
	if c, _ := loadSettingsForTest(path); c.LanguageExtensions[".zz"] != "python" {
		t.Fatalf("not saved: %v", c.LanguageExtensions)
	}
	if f := frameText(d.Frame()); !strings.Contains(f, "Always use Python for") || !strings.Contains(f, ".zz") || s.settings.addExt.Value != "" {
		t.Fatalf("not listed, or the field kept its text:\n%s", frameText(d.Frame()))
	}
}

func TestNormalExt(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"rs": ".rs", ".RS": ".rs", " ..go ": ".go"} {
		if got, ok := normalExt(in); !ok || got != want {
			t.Errorf("normalExt(%q) = %q %v", in, got, ok)
		}
	}
	for _, bad := range []string{"", ".", "a b", "a/b", "tar.gz", "*"} {
		if _, ok := normalExt(bad); ok {
			t.Errorf("normalExt(%q) ok", bad)
		}
	}
}

// In a window, the shown file's folder at the strip's far end takes only
// the room the tabs leave: it once took all of it, so the tabs' view
// shrank and a tab past it (Settings, say) could not be clicked.
// Kept serial: the terminal test host shares one cell palette.
func TestTheFolderNeverTakesTheTabsRoom(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	d := flatest.StartWith(App(testState(t, root)), flatest.Options{Width: 160, Height: 40, Graphical: true})
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	s.openTab(filepath.Join(root, "docs", "notes.md"), true, flatte.Effects[State]{})
	d.Send(cmdKey(','))
	d.Settle()
	for _, i := range []int{0, 1, 0, 1} {
		d.Frame()
		c := layout.Compose(View(s, flatte.RenderContext{Width: 160, Height: 40, Graphical: true}).Root, 160, 40)
		id := s.id(tabPrefix) + strconv.Itoa(i)
		r := c.Rects[id]
		if hit, _ := c.HitTest(r.X+r.W/2, r.Y); hit != id {
			t.Fatalf("a press on tab %d (%+v) hit %q", i, r, hit)
		}
		d.Send(flatte.MouseEvent{X: r.X + r.W/2, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1})
		d.Send(flatte.MouseEvent{X: r.X + r.W/2, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
		d.Settle()
		if s.currentFile().path != s.activeTabs()[i].path {
			t.Fatalf("tab %d shows %q", i, s.currentFile().path)
		}
	}
}

func TestTheSettingsTabShowsAgainFromAnotherTab(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	d.Send(cmdKey(','))
	d.Settle()
	nth(t, d, "long.txt", 0)
	if d.State().settingsShown() {
		t.Fatal("the file's tab did not show the file")
	}
	nth(t, d, "Settings", 0)
	if !d.State().settingsShown() {
		t.Fatalf("the Settings tab did not show Settings:\n%s", frameText(d.Frame()))
	}
}

// A narrow editor keeps the page readable: the groups shrink to icons
// (their names as tooltips) and the search moves onto the page; a wide one
// keeps the named list.
// Kept serial: the terminal test host shares one cell palette.
func TestNarrowSettingsShrinkTheGroupsToIcons(t *testing.T) {
	for _, c := range []struct {
		width   int
		compact bool
	}{{160, false}, {90, true}} {
		root := t.TempDir()
		if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
			t.Fatal(err)
		}
		d := flatest.StartWith(App(testState(t, root)), flatest.Options{Width: c.width, Height: 40, Graphical: true})
		d.Send(cmdKey(','))
		d.Settle()
		d.Frame()
		s := d.State()
		if got := s.rects[idSettingsGroups].W == settingsCompactWidth; got != c.compact {
			t.Errorf("width %d: compact %v, want %v (list %+v page %+v)", c.width, got, c.compact, s.rects[idSettingsGroups], s.rects[idSettingsView])
		}
		d.Close()
	}
}

// The settings group list widens and narrows by its border, like the
// panes, keeps its width with the workspace, and a double-click puts it
// back.
// Kept serial: the terminal test host shares one cell palette.
func TestTheSettingsGroupListResizes(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	d := flatest.StartWith(App(testState(t, root)), flatest.Options{Width: 160, Height: 40, Graphical: true})
	t.Cleanup(d.Close)
	d.Send(cmdKey(','))
	d.Settle()
	d.Frame()
	s := d.State()
	c := layout.Compose(View(s, flatte.RenderContext{Width: 160, Height: 40, Graphical: true}).Root, 160, 40)
	r := c.Rects[idSplitSettings]
	if hit, _ := c.HitTest(r.X, r.Y+3); hit != idSplitSettings {
		t.Fatalf("the border (%+v) hits %q", r, hit)
	}
	before := s.rects[idSettingsGroups].W
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y + 3, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1})
	d.Send(flatte.MouseEvent{X: r.X + 6, Y: r.Y + 3, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{X: r.X + 6, Y: r.Y + 3, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
	if got := s.rects[idSettingsGroups].W; got != before+6 {
		t.Fatalf("dragged 6 columns: list %d wide, was %d", got, before)
	}
	kept := s.snapshot().Sizes // the sizes of the kind shown (this driver reports no window line)
	if s.sizes.window {
		kept = *s.snapshot().Window
	}
	if int(kept.SettingsW) != before+6 {
		t.Fatalf("width not kept: %+v", kept)
	}
	d.Send(flatte.MouseEvent{X: r.X + 6, Y: r.Y + 3, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 2})
	d.Settle()
	if got := s.rects[idSettingsGroups].W; got != settingsGroupWidth {
		t.Fatalf("double-click: list %d wide, want %d", got, settingsGroupWidth)
	}
}

// The page decides its group list in the frame it draws, with no layout
// before it: icons alone below settingsCompactBelow columns, named at it.
func TestSettingsGroupsFitTheFrameTheyAreDrawnIn(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.setCurrentFile(fileAt(settingsTab))
	for _, c := range []struct {
		width   int
		compact bool
	}{{settingsCompactBelow - 1, true}, {settingsCompactBelow, false}, {120, false}} {
		for _, g := range []bool{false, true} {
			r := layout.Compose(s.settingsPage(g), c.width, 40).Rects
			if got := r[idSettingsGroups].W == settingsCompactWidth; got != c.compact {
				t.Errorf("width %d (window %v): compact %v, want %v (list %+v)", c.width, g, got, c.compact, r[idSettingsGroups])
			}
		}
	}
}

func TestSettingsFormFitsTheCurrentWidth(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.setCurrentFile(fileAt(settingsTab))
	// Simulate a wide previous frame followed by a narrow current one. The
	// form must take its branch from the width it is composed into now.
	s.rects = map[string]layout.Rect{idSettingsView: {W: 200}}
	rowID := setPrefix + "row:" + keyTheme
	wide := layout.Compose(s.settingsLayout(false, false), 160, 40).Rects[rowID]
	narrow := layout.Compose(s.settingsLayout(false, false), 100, 40).Rects[rowID]
	if wide.W > settingsMaxCols || wide.W == 0 {
		t.Fatalf("wide form row is %d columns, want a capped nonzero width: %+v", wide.W, wide)
	}
	if narrow.W >= wide.W {
		t.Fatalf("narrow form row %d kept the previous frame's width %d: narrow %+v wide %+v", narrow.W, wide.W, narrow, wide)
	}
}

func TestSettingsKeyboardSelection(t *testing.T) {
	t.Parallel()
	d, _ := onSettings(t, "keyboard")
	s := d.State()
	s.ensureShortcutTree()
	s.focus.Select(int(PaneEditor))
	active := func(n layout.Node) bool {
		for _, r := range n.(layout.Col).Children {
			if row, ok := r.(layout.Row); ok && row.Box.Selected {
				return true
			}
		}
		return false
	}
	if active(s.settingsGroupList(true)) || !active(s.shortcutTree()) {
		t.Error("only the commands tree should show keyboard selection")
	}
	s.settings.keymap.Open()
	if active(s.settingsGroupList(true)) || active(s.shortcutTree()) {
		t.Error("a menu owns the keyboard")
	}
}
