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

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/term"
)

// freshSettings removes the test settings file, so a test starts from the
// defaults.
func freshSettings(t *testing.T) string {
	t.Helper()
	p, _ := configPath()
	os.Remove(p)
	t.Cleanup(func() { os.Remove(p) })
	return p
}

// nth clicks the n-th (from 0) occurrence of text right of the tree.
func nth(t *testing.T, d *flatest.Driver[State], text string, n int) {
	t.Helper()
	lines := strings.Split(frameText(d.Frame()), "\n")
	for y, line := range lines {
		for from := 0; ; {
			i := strings.Index(line[from:], text)
			if i < 0 {
				break
			}
			x := len([]rune(line[:from+i]))
			from += i + len(text)
			if x < treeCols {
				continue
			}
			if n == 0 {
				x += len(text) - len(strings.TrimLeft(text, " ")) + 1 // into the text, past leading spaces
				d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
				d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
				d.Settle()
				return
			}
			n--
		}
	}
	t.Fatalf("%q #%d not in:\n%s", text, n, frameText(d.Frame()))
}

func TestSettingsPageOpensAndSaves(t *testing.T) {
	path := freshSettings(t)
	d, _ := editing(t, "long.txt")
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
	c, err := config.Load(path)
	if err != nil || !c.Agents.Worktree || c.Terminal.Scrollback != 1000 {
		t.Fatalf("saved %+v %v", c, err)
	}
	// A text field takes typing and commits on Enter.
	nth(t, d, "   claude", 0) // the agent command field, at its placeholder (x+1 is still the gap; nth clicks +1)
	typeText(d, "codex")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if c, _ := config.Load(path); c.Agents.Command != "codex" || s.settings.field != "" {
		t.Fatalf("command %q field %q", c.Agents.Command, s.settings.field)
	}
	// Loaded at startup.
	d2 := flatest.Start(App(New(copyFixture(t))), 120)
	t.Cleanup(d2.Close)
	d2.Settle()
	if got := d2.State().settings.cfg; !got.Agents.Worktree || got.Agents.Command != "codex" {
		t.Fatalf("not loaded: %+v", got)
	}
}

func TestEditorSettingsApply(t *testing.T) {
	freshSettings(t)
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.settings.cfg.Editor.SpacesForTab = true
	d.Send(key(flatte.KeyTab))
	if got := s.file.doc.Line(0); !strings.HasPrefix(got, "    line") {
		t.Fatalf("soft tab: %q", got)
	}
	s.settings.cfg.Editor.StepScroll = true
	d.Send(trackpad(s, idEditorBody, 0.5))
	if s.file.scroll != 0 || s.file.frac != 0 {
		t.Fatalf("half a line scrolled with line-by-line on: %d %v", s.file.scroll, s.file.frac)
	}
	d.Send(trackpad(s, idEditorBody, 0.5))
	if s.file.scroll != 1 || s.file.frac != 0 {
		t.Fatalf("a whole line: %d %v", s.file.scroll, s.file.frac)
	}
}

// fakeStart records what terminals were asked to run, without a process.
func fakeStart(t *testing.T) *[][]string {
	t.Helper()
	var runs [][]string
	old := startTerm
	startTerm = func(argv []string, dir string, env []string, cols, rows int, in *term.Queue) (*term.Proc, error) {
		runs = append(runs, append([]string{dir}, argv...))
		return nil, errors.New("no process in tests")
	}
	t.Cleanup(func() { startTerm = old })
	return &runs
}

func TestTerminalSettingsApply(t *testing.T) {
	freshSettings(t)
	runs := fakeStart(t)
	d, _ := editing(t, "long.txt")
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
	freshSettings(t)
	runs := fakeStart(t)
	d, root := editing(t, "long.txt")
	s := d.State()
	// Worktrees off: the workspace.
	d.Send(flatte.MenuEvent{ID: mNewAgent})
	if len(*runs) != 1 || !strings.HasSuffix((*runs)[0][0], strings.TrimPrefix(root, "/private")) {
		t.Fatalf("runs %v (root %s)", *runs, root)
	}
	if !s.terms.open || s.focused() != PaneTerminal || s.terms.current().label != "agent" {
		t.Fatalf("terminal not shown as the agent's")
	}
	// Worktrees on: the session's own.
	s.settings.cfg.Agents.Worktree = true
	old := newWorktree
	t.Cleanup(func() { newWorktree = old })
	newWorktree = func(context.Context, string) (string, string, error) {
		return "/wt/proj-agents/session-1", "penne/session-1", nil
	}
	d.Send(flatte.MenuEvent{ID: mNewAgent})
	d.Settle()
	if got := (*runs)[1][0]; got != "/wt/proj-agents/session-1" {
		t.Fatalf("ran in %q", got)
	}
	if s.terms.current().label != "session-1" || !strings.Contains(s.notice, "penne/session-1") {
		t.Fatalf("label %q notice %q", s.terms.current().label, s.notice)
	}
	// A failed worktree falls back to the workspace and says why.
	newWorktree = func(context.Context, string) (string, string, error) {
		return "", "", errors.New("not in a git repository")
	}
	d.Send(flatte.MenuEvent{ID: mNewAgent})
	d.Settle()
	if len(*runs) != 3 || !strings.Contains(s.notice, "not in a git repository") {
		t.Fatalf("fallback: runs %d notice %q", len(*runs), s.notice)
	}
}

func TestSettingsPageScrolls(t *testing.T) {
	freshSettings(t)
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
	if s.settings.scroll.at == 0 || !strings.Contains(frameText(d.Frame()), "Worktree per session") {
		t.Fatalf("scroll %v:\n%s", s.settings.scroll.at, frameText(d.Frame()))
	}
	// The page's end is its padding below the last setting, so the last
	// line of that setting's description shows.
	if !strings.Contains(frameText(d.Frame()), "checkout.") {
		t.Fatalf("the last setting is cut off:\n%s", frameText(d.Frame()))
	}
	end := s.settings.scroll
	d.Send(flatte.MouseEvent{X: r.X + 5, Y: r.Y + 3, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	if s.settings.scroll != end {
		t.Fatal("scrolled past the page's end")
	}
}

func TestTranslucentSidebarsSwitchLive(t *testing.T) {
	path := freshSettings(t)
	d, _ := editing(t, "long.txt")
	if d.Frame().Translucent {
		t.Fatal("translucent by default")
	}
	d.Send(cmdKey(','))
	d.Resize(120, 50)
	nth(t, d, "[○ ]", 0) // Appearance comes first
	if c, err := config.Load(path); err != nil || !c.Appearance.Translucent {
		t.Fatalf("saved %+v %v", c, err)
	}
	if !d.Frame().Translucent {
		t.Fatal("the next frame is not translucent")
	}
}

// TestEscapeOnPagesGoesBackToTheFiles: pages have no buffer; Escape there
// (it crashed on Settings) hands focus to the files.
func TestEscapeOnPagesGoesBackToTheFiles(t *testing.T) {
	freshSettings(t)
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, map[string]string{"a.txt": "b\n"})
	d := openWorkspace(t, root, 160)
	for _, open := range []flatte.KeyEvent{cmdKey(','), changedFilesKey} {
		d.Send(open)
		d.Settle()
		if d.State().focused() != PaneEditor {
			t.Fatalf("%+v: the page has no focus", open)
		}
		d.Send(key(flatte.KeyEscape))
		if s := d.State(); s.focused() != PaneTree || !isPage(s.file.path) {
			t.Fatalf("%+v then Escape: focus %v on %q", open, s.focused(), s.file.path)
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
		t.Fatalf("diff then Escape: focus %v on %q", s.focused(), s.file.path)
	}
	d.Send(cmdKey('w'))
	d.State().focus.Select(int(PaneEditor))
	d.Send(key(flatte.KeyEscape))
	if s := d.State(); s.focused() != PaneTree {
		t.Fatalf("empty editor then Escape: focus %v", s.focused())
	}
}

func TestSettingsGroupsListOnTheLeft(t *testing.T) {
	freshSettings(t)
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(cmdKey(','))
	d.Resize(140, 50)
	d.Settle()
	frame := frameText(d.Frame())
	for _, want := range []string{"Appearance", "Editor", "Languages", "Agents", "Translucent sidebars"} {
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
	freshSettings(t)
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
	if strings.Contains(frame, "Worktree per session") || strings.Contains(frame, "Translucent sidebars") {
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
	path := freshSettings(t)
	d, _ := editing(t, "long.txt")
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
	if c, _ := config.Load(path); c.Agents.Worktree {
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
	path := freshSettings(t)
	d, _ := editing(t, "long.txt")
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
	if c, _ := config.Load(path); c.LanguageExtensions[".zz"] != "python" {
		t.Fatalf("not saved: %v", c.LanguageExtensions)
	}
	if !strings.Contains(frameText(d.Frame()), "Always use Python for .zz") || s.settings.addExt.Value != "" {
		t.Fatalf("not listed, or the field kept its text:\n%s", frameText(d.Frame()))
	}
}

func TestNormalExt(t *testing.T) {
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
func TestTheFolderNeverTakesTheTabsRoom(t *testing.T) {
	freshSettings(t)
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	d := flatest.StartWith(App(New(root)), flatest.Options{Width: 160, Height: 40, Graphical: true})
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
		if s.file.path != s.tabs[i].path {
			t.Fatalf("tab %d shows %q", i, s.file.path)
		}
	}
}

func TestTheSettingsTabShowsAgainFromAnotherTab(t *testing.T) {
	freshSettings(t)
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
func TestNarrowSettingsShrinkTheGroupsToIcons(t *testing.T) {
	freshSettings(t)
	for _, c := range []struct {
		width   int
		compact bool
	}{{160, false}, {90, true}} {
		root := t.TempDir()
		if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
			t.Fatal(err)
		}
		d := flatest.StartWith(App(New(root)), flatest.Options{Width: c.width, Height: 40, Graphical: true})
		d.Send(cmdKey(','))
		d.Settle()
		d.Frame()
		s := d.State()
		if got := s.settingsCompact(); got != c.compact {
			t.Errorf("width %d: compact %v, want %v (list %+v page %+v)", c.width, got, c.compact, s.rects[idSettingsGroups], s.rects[idSettingsView])
		}
		d.Close()
	}
}

// The settings group list widens and narrows by its border, like the
// panes, keeps its width with the workspace, and a double-click puts it
// back.
func TestTheSettingsGroupListResizes(t *testing.T) {
	freshSettings(t)
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	d := flatest.StartWith(App(New(root)), flatest.Options{Width: 160, Height: 40, Graphical: true})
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
