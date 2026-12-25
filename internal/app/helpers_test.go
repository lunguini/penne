package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/window"
	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/semdiff"
	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/testgit"
	"github.com/lunguini/penne/internal/testwait"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/zmx"
)

type testOption func(*deps)

func testState(t testing.TB, root string, options ...testOption) *State {
	t.Helper()
	s := New(root)
	applyTestDeps(t, s, options...)
	return s
}

func testStateAt(t testing.TB, path string, options ...testOption) *State {
	t.Helper()
	s := NewAt(path)
	applyTestDeps(t, s, options...)
	return s
}

func testScannedState(t testing.TB, root, open string, options ...testOption) *State {
	t.Helper()
	s := NewScanned(root, open)
	applyTestDeps(t, s, options...)
	return s
}

func applyTestDeps(t testing.TB, s *State, options ...testOption) {
	t.Helper()
	s.setTool(toolAgents, true) // as a workspace that has had a session (New starts without it: TestAgentsPaneWaitsForASession)
	dir := t.TempDir()
	s.deps.configPath = func() (string, error) { return filepath.Join(dir, "settings.json"), nil }
	s.deps.stateDir = func() (string, error) { return filepath.Join(dir, "state"), nil }
	s.deps.settingsPath = func() (string, error) { return filepath.Join(dir, "claude.json"), nil }
	s.deps.agentHooksPath = func(k agent.Kind) (string, error) { return filepath.Join(dir, string(k)+"-hooks.json"), nil } // never the user's own
	s.deps.panicLogDir = func() (string, error) { return filepath.Join(dir, "logs"), nil }
	s.deps.panicked = func(p flatte.Panic) { t.Errorf("caught %v\n%s", p, p.Stack) } // a caught panic fails the test
	s.deps.startTerm = func([]string, string, []string, int, int, *term.Queue) (term.Process, error) {
		return nil, errors.New("no process in tests")
	}
	s.deps.zmxPath = func() string { return "" } // plain shells unless a test fakes zmx
	s.deps.listSessions = func(context.Context, string) (map[string]zmx.Session, error) { return map[string]zmx.Session{}, nil }
	s.deps.killSession = func(string, string) (bool, error) { return false, nil }
	s.terms.zmxMissingSaid = true // no notice in other tests' frames
	s.deps.listBranches = func(ctx context.Context, path string) (vcs.BranchState, error) {
		if !testPath(path) {
			return vcs.BranchState{}, vcs.ErrNoRepo
		}
		return vcs.ListBranches(ctx, path)
	}
	s.deps.openPulls = func(context.Context, string) ([]vcs.PullInfo, error) { return nil, errors.New("no network in tests") }
	s.deps.pullRequest = func(context.Context, string, string) (vcs.PullInfo, error) {
		return vcs.PullInfo{}, errors.New("no network in tests")
	}
	s.deps.askOpinion = func(context.Context, agent.OpinionAsk) (agent.Opinion, error) {
		t.Error("an agent was asked: it costs its user")
		return agent.Opinion{}, errors.New("no agents in tests")
	}
	ch := make(chan agent.Event)
	close(ch)
	s.deps.listenAgents = func() (receiver, error) { return fakeReceiver{ch}, nil }
	s.deps.listenCommands = nil // no socket unless a test brings one
	s.deps.listAgents = func(context.Context, string) ([]agent.Listed, error) {
		return nil, errors.New("off in tests")
	}
	s.deps.processParents = func(context.Context) map[int]int { return nil }
	s.deps.placeOf = func(ctx context.Context, path string) (string, string, error) {
		if !testPath(path) {
			return "", "", vcs.ErrNoRepo
		}
		return vcs.Place(ctx, path)
	}
	s.deps.homeDir = func() (string, error) { return dir, nil }
	s.deps.installedFonts = func() []window.FontFamily { return nil }
	s.deps.openURL = nil
	s.deps.trueColor = func() bool { return false }
	s.deps.revealPath = nil
	s.deps.newWorktree = func(context.Context, string) (string, string, error) {
		return "", "", errors.New("worktrees are disabled in tests")
	}
	s.deps.readStatuses = func(ctx context.Context, path string) (string, map[string]vcs.FileState, error) {
		if !testPath(path) {
			return "", nil, vcs.ErrNoRepo
		}
		return vcs.Statuses(ctx, path)
	}
	s.deps.readHead = func(ctx context.Context, path string) (vcs.BranchState, error) {
		if !testPath(path) {
			return vcs.BranchState{}, vcs.ErrNoRepo
		}
		return vcs.Head(ctx, path)
	}
	s.deps.moveToTrash = func(string, string) error { return errors.New("trash is disabled in tests") }
	s.deps.lspServer = func(string) (lsp.Server, bool) { return lsp.Server{}, false } // no server unless a test brings one
	s.deps.lspFind = func(string) (string, bool) { return "", false }
	s.deps.lspInstalls = nil // no downloads unless a test brings a manager
	s.deps.extensionsDir = func() (string, error) { return filepath.Join(dir, "extensions"), nil }
	s.deps.openVSX = nil                                    // no registry unless a test brings one
	s.deps.findProgram = func(string) bool { return false } // no agent on PATH unless a test says so
	s.deps.welcome = false                                  // no first-launch welcome unless a test asks (withWelcome)
	for _, option := range options {
		option(&s.deps)
	}
}

func testPath(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	abs = realPath(abs)
	tmp, err := filepath.Abs(os.TempDir())
	if err != nil {
		return false
	}
	tmp = realPath(tmp)
	rel, err := filepath.Rel(tmp, abs)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func stateAt(dir string) testOption {
	return func(d *deps) {
		d.configPath = func() (string, error) { return filepath.Join(dir, "settings.json"), nil }
		d.stateDir = func() (string, error) { return dir, nil }
		d.settingsPath = func() (string, error) { return filepath.Join(dir, "claude.json"), nil }
		d.panicLogDir = func() (string, error) { return filepath.Join(dir, "logs"), nil }
	}
}

func settingsAt(path string) testOption {
	return func(d *deps) {
		dir := filepath.Dir(path)
		d.configPath = func() (string, error) { return path, nil }
		d.stateDir = func() (string, error) { return filepath.Join(dir, "state"), nil }
		d.settingsPath = func() (string, error) { return filepath.Join(dir, "claude.json"), nil }
		d.panicLogDir = func() (string, error) { return filepath.Join(dir, "logs"), nil }
	}
}

// trashTo is a Trash in dir: what is moved there keeps its name.
func trashTo(dir string) testOption {
	return func(d *deps) {
		d.hasTrash = true
		d.moveToTrash = func(root, p string) error {
			return os.Rename(filepath.Join(root, filepath.FromSlash(p)), filepath.Join(dir, filepath.Base(p)))
		}
	}
}

func stateOff() testOption {
	return func(d *deps) { d.stateDir = func() (string, error) { return "", nil } }
}

func testAgentSettings(t testing.TB) (string, testOption) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "claude.json")
	return path, stateAt(dir)
}

// Helpers the package's tests share, by what they do.

// --- Workspaces and drivers ---

// fakeReceiver returns the events a test supplies, then closes.
type fakeReceiver struct{ ch chan agent.Event }

func (f fakeReceiver) URL() string                { return "http://127.0.0.1:9/hook/test" }
func (f fakeReceiver) Key() string                { return "test-key" }
func (f fakeReceiver) Events() <-chan agent.Event { return f.ch }
func (f fakeReceiver) Close() error               { return nil }

// editing starts the app on a writable copy of the fixture with path open
// and the editor focused.
func editing(t *testing.T, path string, options ...testOption) (*flatest.Driver[State], string) {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	d := flatest.Start(App(testState(t, root, options...)), 120)
	t.Cleanup(d.Close)
	d.Settle()
	selectPath(t, d, path)
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if !d.State().currentFile().ready() || d.State().focused() != PaneEditor {
		t.Fatalf("%s did not open for editing", path)
	}
	return d, root
}

func launch(t *testing.T, root string, options ...testOption) *flatest.Driver[State] {
	t.Helper()
	d := flatest.Start(App(testState(t, root, options...)), 160)
	t.Cleanup(d.Close)
	d.Settle()
	return d
}

func restoreRoot(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// withState returns a temporary directory for tests that keep state across app instances.
func withState(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

func openWorkspace(t *testing.T, root string, width int, options ...testOption) *flatest.Driver[State] {
	t.Helper()
	d := flatest.Start(App(testState(t, root, options...)), width)
	t.Cleanup(d.Close)
	d.Settle()
	return d
}

// gitWorkspace is a repository with files committed, then rewritten on
// disk as changed says.
func gitWorkspace(t *testing.T, committed, changed map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		testgit.Run(t, root, args...)
	}
	write := func(files map[string]string) {
		for name, text := range files {
			p := filepath.Join(root, filepath.FromSlash(name))
			os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	run("init", "-q", "-b", "main")
	run("config", "core.autocrlf", "false") // commits keep the files' line endings, whatever the machine's git does
	write(committed)
	run("add", ".")
	run("commit", "-q", "-m", "init")
	write(changed)
	return root
}

// copyFixture is a writable copy of the test project.
func copyFixture(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), filepath.Base(fixture))
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	return root
}

// freshSettings returns a settings path for a test to inject.
func freshSettings(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	return p
}

func readFile(t *testing.T, root, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeSettings(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func loadSettingsForTest(path string) (config.Settings, error) {
	r, err := readSettingsFile(path)
	if err != nil {
		return config.Settings{}, err
	}
	return r.cfg, r.bad
}

func openAll(t *testing.T, d *flatest.Driver[State], paths ...string) {
	t.Helper()
	for _, p := range paths {
		d.State().focus.Select(int(PaneTree))
		selectPath(t, d, p)
		d.Send(key(flatte.KeyEnter))
		d.Settle()
	}
}

func openForDiff(t *testing.T, d *flatest.Driver[State], path string) *diffView {
	t.Helper()
	selectPath(t, d, path)
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(showChangesKey)
	d.Settle()
	s := d.State()
	dv := s.shownDiff()
	if s.currentFile().path != diffTab(path) || dv == nil || dv.loading {
		t.Fatalf("⇧⌘D showed %q (diff %v)", s.currentFile().path, dv)
	}
	return dv
}

// numbered is n lines "line 1" … "line n", each replaced where edits says.
func numbered(n int, edits map[int]string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		if e, ok := edits[i]; ok {
			b.WriteString(e)
		} else {
			fmt.Fprintf(&b, "line %d", i)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func semanticFixture() semdiff.Result {
	return semdiff.Result{
		OK:      true,
		Pairs:   map[int]int{1: 1},
		Marks:   [2]map[int][][2]int{{1: {{9, 14}}}, {1: {{9, 17}}}},
		Changes: []semdiff.Change{{A0: 1, A1: 2, B0: 1, B1: 2}},
		Renames: []semdiff.Rename{{From: "limit", To: "maxItems", Count: 6, Lines: []int{1}}},
		Symbols: []semdiff.Symbol{{Kind: "func", Name: "f", Old: "old", What: semdiff.Renamed, A0: 0, A1: 3, B0: 0, B1: 3}},
	}
}

func semanticWorkspace(t *testing.T, result semdiff.Result) (*flatest.Driver[State], *diffView) {
	t.Helper()
	root := gitWorkspace(t,
		map[string]string{"a.go": "func f() int {\n\treturn limit\n}\n"},
		map[string]string{"a.go": "func f() int {\n\treturn maxItems\n}\n"})
	d := openWorkspace(t, root, 200, semanticResult(result))
	return d, openForDiff(t, d, "a.go")
}

// openVia asks for the open dialog with ⌘O (or ⇧⌘O for folders) and
// answers it with path.
func openVia(t *testing.T, d *flatest.Driver[State], folders bool, path string) {
	t.Helper()
	k := cmdKey('o')
	if folders {
		k = cmdKey('o', flatte.ModShift)
	}
	d.Send(k)
	dlg, ok := d.Dialog()
	if !ok || dlg.Open == nil || dlg.Open.Folders != folders {
		t.Fatalf("no open dialog (folders=%v): %+v", folders, dlg)
	}
	d.Answer(flatte.DialogResult{Paths: []string{path}})
	d.Settle()
}

// realBranches lets the test see its repository's branches.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	testgit.Run(t, dir, args...)
}

// withLanguageServer runs fake as the server of every language named
// (Go unless none is), started over pipes instead of a process.
func withLanguageServer(fake *lsptest.Server, langs ...string) testOption {
	names := langs
	if len(names) == 0 {
		names = []string{"go"}
	}
	return func(d *deps) {
		d.lspServer = func(language string) (lsp.Server, bool) {
			if slices.Contains(names, language) {
				return lsp.Server{Command: "fake"}, true
			}
			return lsp.Server{}, false
		}
		d.lspFind = func(string) (string, bool) { return "fake", true }
		d.lspFactory = func(command string, args []string, root string) (lsp.Process, error) {
			return fake.Start(command, args, root)
		}
	}
}

// waitFor settles the app until cond holds, failing at the deadline: the
// language servers run in their own goroutines, so their reports land
// between settles.
func waitFor(t *testing.T, d *flatest.Driver[State], what string, cond func(*State) bool) {
	t.Helper()
	deadline := time.Now().Add(testwait.Deadline)
	for !cond(d.State()) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
		d.Settle()
	}
}

// fakeTerminal is a terminal with a screen and no process.
func fakeTerminal(t *testing.T) *terminal {
	t.Helper()
	return &terminal{screen: term.NewScreen(80, 10, term.NewQueue())}
}

// fakeStart records what terminals were asked to run, without a process.
func fakeStart(t *testing.T) (*[][]string, testOption) {
	t.Helper()
	var runs [][]string
	return &runs, func(d *deps) {
		d.startTerm = func(argv []string, dir string, env []string, cols, rows int, in *term.Queue) (term.Process, error) {
			runs = append(runs, append([]string{dir}, argv...))
			return nil, errors.New("no process in tests")
		}
	}
}

// withTerminal opens the panel on a process-less terminal whose input
// bytes go to the returned queue.
func withTerminal(t *testing.T, d *flatest.Driver[State]) (*terminal, *term.Queue) {
	t.Helper()
	s := d.State()
	p := s.ensureTerminalLeaf()
	q := term.NewQueue()
	tm := &terminal{screen: term.NewScreen(80, 10, q)}
	t.Cleanup(tm.screen.Close)
	s.terms.list = append(s.terms.list, tm)
	s.panes[p].tabs = append(s.panes[p].tabs, paneTab{terminal: tm})
	s.panes[p].shown = len(s.panes[p].tabs) - 1
	s.showTerminal(tm)
	s.terms.open = true
	d.Settle()
	return tm, q
}

func addFakeTerminal(s *State, tm *terminal) int {
	p := s.ensureTerminalLeaf()
	s.terms.list = append(s.terms.list, tm)
	s.panes[p].tabs = append(s.panes[p].tabs, paneTab{terminal: tm})
	if s.panes[p].shown < 0 {
		s.panes[p].shown = len(s.panes[p].tabs) - 1
	}
	return p
}

func paneTarget(s *State, p int, id string) string {
	if p == s.pane {
		return id
	}
	return paneID(p) + id
}

func tabTarget(s *State, p, i int) string {
	return paneTarget(s, p, tabPrefix+strconv.Itoa(i))
}

func tabRectAt(s *State, p, i int) (layout.Rect, bool) {
	r, ok := s.rects[tabTarget(s, p, i)]
	return r, ok
}

// withShell makes new terminals run script (sh -c) instead of a login
// shell: the test driver settles background work to completion, so each
// script must end on its own.
func withShell(t *testing.T, script string) testOption {
	t.Helper()
	return func(d *deps) {
		d.startTerm = func(_ []string, dir string, _ []string, cols, rows int, in *term.Queue) (term.Process, error) {
			return term.Start(term.Spec{Argv: []string{"/bin/sh", "-c", script}, Dir: dir, Cols: cols, Rows: rows}, in)
		}
	}
}

// withReports makes the next app's receiver deliver events, then end.
func withReports(t *testing.T, events ...agent.Event) testOption {
	t.Helper()
	copyEvents := append([]agent.Event(nil), events...)
	return func(d *deps) {
		d.listenAgents = func() (receiver, error) {
			ch := make(chan agent.Event, len(copyEvents))
			for _, e := range copyEvents {
				ch <- e
			}
			close(ch)
			return fakeReceiver{ch}, nil
		}
	}
}

func hookReport(name, session, terminal string, sec int, kv ...string) agent.Event {
	p := map[string]any{"hook_event_name": name, "session_id": session, "cwd": "/work/" + session}
	for i := 0; i+1 < len(kv); i += 2 {
		p[kv[i]] = kv[i+1]
	}
	return agent.Event{Name: name, Terminal: terminal, Payload: p, At: time.Unix(int64(sec), 0)}
}

// --- Input ---

// clickXY presses and releases the left button at (x, y), and settles.
func clickXY(d *flatest.Driver[State], x, y int) {
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
}

// nth clicks the n-th (from 0) occurrence of text right of the tree, into
// the text past any leading spaces.
func nth(t *testing.T, d *flatest.Driver[State], text string, n int) {
	t.Helper()
	x, y := textPos(t, d, text, n, treeCols, 0)
	clickXY(d, x+len(text)-len(strings.TrimLeft(text, " "))+1, y)
}

// clickText clicks text (its first occurrence starting in columns minX to
// maxX) clicks times with button.
func clickText(t *testing.T, d *flatest.Driver[State], text string, minX, maxX int, button flatte.MouseButton, clicks int) {
	t.Helper()
	x, y := textPos(t, d, text, 0, minX, maxX)
	for c := 1; c <= clicks; c++ {
		d.Send(flatte.MouseEvent{X: x, Y: y, Button: button, Action: flatte.MousePress, Clicks: c})
		d.Send(flatte.MouseEvent{X: x, Y: y, Button: button, Action: flatte.MouseRelease})
	}
	d.Settle()
}

func key(k flatte.Key) flatte.KeyEvent { return flatte.KeyEvent{Key: k} }
func char(r rune) flatte.KeyEvent      { return flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: r} }

func frameText(f flatte.Frame) string { return flatest.CleanFrame(f.Content) }

// selectPath moves the tree cursor to path, expanding parents on the way.
func selectPath(t *testing.T, d *flatest.Driver[State], path string) {
	t.Helper()
	d.State().tree.SelectVisible(0)
	parts := strings.Split(path, "/")
	for i := range parts {
		want := strings.Join(parts[:i+1], "/")
		if d.State().treeRowOf(want) != want {
			continue // joined to the folder in it
		}
		found := false
		for range 200 {
			if d.State().tree.CursorID() == want {
				found = true
				break
			}
			d.Send(key(flatte.KeyDown))
		}
		if !found {
			t.Fatalf("tree never reached %q", want)
		}
		if i < len(parts)-1 {
			d.Send(key(flatte.KeyRight))
		}
	}
}

func cmdKey(r rune, mods ...flatte.Mod) flatte.KeyEvent {
	m := flatte.ModSuper
	for _, x := range mods {
		m |= x
	}
	return flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: r, Mod: m}
}

// cmdChord is cmdKey, as the menus' chords were once written.
func cmdChord(r rune, mods ...flatte.Mod) flatte.KeyEvent { return cmdKey(r, mods...) }

// altKey is ⌥ and a letter.
func altKey(r rune) flatte.KeyEvent {
	return flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: r, Mod: flatte.ModAlt}
}

// altZ is ⌥Z, Soft Wrap's chord.
var altZ = flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'z', Mod: flatte.ModAlt}

// modKey is a character with modifiers mod.
func modKey(r rune, mod flatte.Mod) flatte.KeyEvent {
	return flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: r, Mod: mod}
}

func typeText(d *flatest.Driver[State], s string) {
	for _, r := range s {
		d.Send(char(r))
	}
}

// typeInto replaces a Settings field's text and presses Enter.
func typeInto(d *flatest.Driver[State], key, text string) {
	s := d.State()
	s.settings.field = key
	s.settings.fieldOf(key).SelectAll()
	if text == "" {
		d.Send(flatte.KeyEvent{Key: flatte.KeyBackspace})
	} else {
		typeText(d, text)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter})
	d.Settle()
}

func click(x, y int) flatte.MouseEvent {
	return flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress}
}

// editorPressAt makes a precise primary-button press at editor-local cells.
func editorPressAt(s *State, x, y float64) flatte.MouseEvent {
	r := s.editorBody
	return flatte.MouseEvent{
		X: r.X + int(x), Y: r.Y + int(y), PreciseX: float64(r.X) + x, PreciseY: float64(r.Y) + y, HasPrecise: true,
		Target: idEditorBody, TargetRect: r, Button: flatte.MouseLeft, Action: flatte.MousePress,
	}
}

// press clicks the control whose ID is target, through the frame.
func press(t *testing.T, d *flatest.Driver[State], target string) {
	t.Helper()
	d.Frame()
	label := map[string]string{idDiskUse: "Show Disk Version", idDiskKeep: "This Version", idDiskCompare: "Compare"}[target]
	if d.State().diskFile() != nil && d.State().diskFile().disk.ver.Gone {
		label = map[string]string{idDiskUse: "Close Tab", idDiskKeep: "This Version"}[target]
	}
	for y, l := range strings.Split(frameText(d.Frame()), "\n") {
		if i := strings.Index(l, label); i >= 0 {
			d.Send(flatte.MouseEvent{X: len([]rune(l[:i])) + 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
			d.Settle()
			return
		}
	}
	t.Fatalf("no %q on screen:\n%s", label, frameText(d.Frame()))
}

// trackpad is a window's wheel event: lines (fractional) at a precise
// pointer over target.
func trackpad(s *State, target string, lines float64) flatte.MouseEvent {
	r := s.editorBody
	b := flatte.MouseWheelDown
	if lines < 0 {
		b = flatte.MouseWheelUp
	}
	return flatte.MouseEvent{X: r.X + 5, Y: r.Y + 1, PreciseX: float64(r.X) + 5, PreciseY: float64(r.Y) + 1, HasPrecise: true,
		Button: b, Action: flatte.MousePress, Scroll: lines, Target: target, TargetRect: r}
}

func cmdJ() flatte.KeyEvent {
	return flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'j', Mod: flatte.ModSuper}
}

func pick(t *testing.T, d *flatest.Driver[State], target, label string) {
	t.Helper()
	for _, it := range ContextMenu(d.State(), target) {
		if it.Label == label {
			if it.Disabled {
				t.Fatalf("%q on %q is disabled", label, target)
			}
			d.Send(flatte.MenuEvent{ID: it.ID, Target: target})
			if len(d.State().terms.list) == 0 { // a live shell never settles
				d.Settle()
			}
			return
		}
	}
	t.Fatalf("no %q on %q: %+v", label, target, ContextMenu(d.State(), target))
}

func labels(s *State, target string) (out []string) {
	return menuActionLabels(ContextMenu(s, target))
}

// menuActionLabels returns enabled menu labels, omitting separator rows.
func menuActionLabels(items []flatte.MenuItem) (out []string) {
	for _, it := range items {
		if !it.Separator && !it.Disabled {
			out = append(out, it.Label)
		}
	}
	return out
}

// --- Reading the frame ---

// textPos is where the n-th (from 0) occurrence of text is drawn in the
// frame, counting only those starting in columns minX to maxX (maxX ≤ 0:
// to the edge), in cells.
func textPos(t *testing.T, d *flatest.Driver[State], text string, n, minX, maxX int) (x, y int) {
	t.Helper()
	for y, line := range strings.Split(frameText(d.Frame()), "\n") {
		for from := 0; ; {
			i := strings.Index(line[from:], text)
			if i < 0 {
				break
			}
			x := utf8.RuneCountInString(line[:from+i])
			from += i + len(text)
			if x < minX || maxX > 0 && x >= maxX {
				continue
			}
			if n == 0 {
				return x, y
			}
			n--
		}
	}
	t.Fatalf("%q #%d not in columns %d–%d of:\n%s", text, n, minX, maxX, frameText(d.Frame()))
	return 0, 0
}

// textAt is where text is first drawn in the frame.
func textAt(t *testing.T, d *flatest.Driver[State], text string) (x, y int) {
	t.Helper()
	return textPos(t, d, text, 0, 0, 0)
}

// tabPaths lists the tabs, a preview's path in parentheses.
func tabPaths(s *State) string {
	var out []string
	for _, tb := range s.activeTabs() {
		if tb.preview {
			out = append(out, "("+tb.path+")")
		} else {
			out = append(out, tb.path)
		}
	}
	return strings.Join(out, " ")
}

// frameLayout is the driver's frame composed, for hit tests.
func frameLayout(d *flatest.Driver[State]) layout.Composition {
	s := d.State()
	_, comp := flatte.ComposeFrame(d.Frame(), s.frameW, s.frameH)
	return comp
}

// pressID presses the middle of id's area in the frame.
func pressID(t *testing.T, d *flatest.Driver[State], id string) {
	t.Helper()
	r, ok := frameLayout(d).Rects[id]
	if !ok || r.W == 0 || r.H == 0 {
		t.Fatalf("%s has no area:\n%s", id, frameText(d.Frame()))
	}
	d.Send(flatte.MouseEvent{X: r.X + r.W/2, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MousePress}) // no Settle: a live shell's reads never settle
}

// clickTarget clicks a visible hit region, including a layout.Run target
// whose fragment rect is only available through HitTest.
func clickTarget(t *testing.T, d *flatest.Driver[State], id string) {
	t.Helper()
	comp := frameLayout(d)
	for y := range d.State().frameH {
		for x := range d.State().frameW {
			if target, _ := comp.HitTest(x, y); target == id {
				clickXY(d, x, y)
				return
			}
		}
	}
	t.Fatalf("%s has no hit region:\n%s", id, frameText(d.Frame()))
}

// termHeaderHandle is a point of the active terminal pane's header that
// is the header itself (past its tabs and actions), to drag it by.
func termHeaderHandle(t *testing.T, d *flatest.Driver[State]) (int, int) {
	t.Helper()
	frame := frameLayout(d)
	header := frame.Rects[idTermHeader]
	for x := header.X + header.W - 1; x >= header.X; x-- {
		if target, _ := frame.HitTest(x, header.Y); target == idTermHeader {
			return x, header.Y
		}
	}
	t.Fatalf("no bare header to drag %+v", header)
	return 0, 0
}

// tabRects is the active pane's shown tabs in the last layout.
func tabRects(s *State) []layout.Rect { return s.visibleTabRects(s.pane) }

// capturesFx has app's Init leave its Effects in fx, for a test that
// calls a tick's fold as the timer would.
func capturesFx(app *flatte.App[State], fx *flatte.Effects[State]) {
	init := app.Init
	app.Init = func(s *State, e flatte.Effects[State]) { *fx = e; init(s, e) }
}

// shortcutChords is command id's chords as text, "  " between them;
// "Not bound" with none.
func (s *State) shortcutChords(id string) string {
	if chords := s.shortcutChordList(id); len(chords) > 0 {
		return strings.Join(chords, "  ")
	}
	return unboundLabel
}

// windowFrame draws s as a window host does: View, the scene's layout,
// and a layout changed from delivered handed back and drawn again, at
// most twice. It returns the layout delivered last and the time View, the
// scene and Handle of the layouts took.
func windowFrame(s *State, wl flatte.LayoutEvent, m layout.Metrics, delivered map[string]layout.PointRect) (_ map[string]layout.PointRect, view, scene, handle time.Duration) {
	for pass := 0; ; pass++ {
		t1 := time.Now()
		fr := View(s, flatte.RenderContext{Width: s.frameW, Height: s.frameH, Graphical: true})
		t2 := time.Now()
		got := layout.LayoutScene(fr.Root, float64(s.frameW)*m.Column, float64(s.frameH)*m.Line, m)
		view, scene = view+t2.Sub(t1), scene+time.Since(t2)
		if pass == 2 || maps.Equal(got.Rects, delivered) {
			return delivered, view, scene, handle
		}
		delivered = got.Rects
		rects := map[string]layout.Rect{}
		for id, r := range got.Rects {
			rects[id] = r.Cells(m)
		}
		t3 := time.Now()
		Handle(s, flatte.LayoutEvent{Frame: layout.Rect{W: s.frameW, H: s.frameH}, FramePoints: layout.PointRect{W: float64(s.frameW) * m.Column, H: float64(s.frameH) * m.Line}, Rects: rects, PointRects: maps.Clone(got.Rects), Line: wl.Line, Faces: wl.Faces, MeasureProse: wl.MeasureProse}, flatte.Effects[State]{})
		handle += time.Since(t3)
	}
}

// labelsOnly is the items of a menu by their labels.
func labelsOnly(items []flatte.MenuItem) (out []string) {
	for _, item := range items {
		out = append(out, item.Label)
	}
	return
}
