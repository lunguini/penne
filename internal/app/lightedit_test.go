package app

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/vcs"
)

// serviceCalls counts the starts of what a workspace runs and the light
// editor must not: the agents' receiver, git reads, terminals and linters.
type serviceCalls struct{ agents, git, terms, lint atomic.Int32 }

func (c *serviceCalls) record(d *deps) {
	agents, statuses, branches, head := d.listenAgents, d.readStatuses, d.listBranches, d.readHead
	d.listenAgents = func() (receiver, error) { c.agents.Add(1); return agents() }
	d.readStatuses = func(ctx context.Context, p string) (string, map[string]vcs.FileState, error) {
		c.git.Add(1)
		return statuses(ctx, p)
	}
	d.listBranches = func(ctx context.Context, p string) (vcs.BranchState, error) { c.git.Add(1); return branches(ctx, p) }
	d.readHead = func(ctx context.Context, p string) (vcs.BranchState, error) { c.git.Add(1); return head(ctx, p) }
	d.startTerm = func([]string, string, []string, int, int, *term.Queue) (term.Process, error) {
		c.terms.Add(1)
		return nil, context.Canceled
	}
	d.lint = func(context.Context, string, string, ...string) ([]byte, error) { c.lint.Add(1); return nil, nil }
}

// lightEditor starts the light editor on paths, as `penne <file>` does.
func lightEditor(t *testing.T, width int, paths []string, options ...testOption) (*flatest.Driver[State], *serviceCalls) {
	t.Helper()
	calls := &serviceCalls{}
	s := NewLight(paths...)
	applyTestDeps(t, s, append(options, calls.record)...)
	d := flatest.Start(App(s), width)
	t.Cleanup(d.Close)
	d.Settle()
	return d, calls
}

func TestRouteOpen(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	added := realPath(restoreRoot(t, map[string]string{"b.txt": "b\n"}))
	loose := realPath(restoreRoot(t, map[string]string{"c.txt": "c\n"}))
	workspace := func(busy bool) *State {
		s := testState(t, root, noKeptState)
		s.folders = []*folder{{path: added}}
		if busy { // a file operation: the workspace cannot be left now
			s.fileOp = &treeOperation{}
		}
		return s
	}
	light := NewLight(filepath.Join(loose, "c.txt"))
	noFolder := NewWithoutFolder(loose)
	for _, tc := range []struct {
		name string
		s    *State
		path string
		dir  bool
		want openRoute
	}{
		{"a workspace's own file", workspace(false), filepath.Join(root, "a.txt"), false, routeWorkspace},
		{"an added folder's file", workspace(false), filepath.Join(added, "b.txt"), false, routeWorkspace},
		{"a loose file, the workspace can be left", workspace(false), filepath.Join(loose, "c.txt"), false, routeProject},
		{"a loose file, the workspace cannot be left", workspace(true), filepath.Join(loose, "c.txt"), false, routeBeside},
		{"the workspace's folder", workspace(false), root, true, routeNone},
		{"another folder", workspace(false), loose, true, routeFolder},
		{"a file, no folder open", noFolder, filepath.Join(root, "a.txt"), false, routeLight},
		{"a file, the light editor", light, filepath.Join(root, "a.txt"), false, routeLight},
		{"a folder, the light editor", light, root, true, routeFolder},
		{"the light editor's folder", light, loose, true, routeFolder},
	} {
		if got := tc.s.routeOpen(tc.path, tc.dir); got != tc.want {
			t.Errorf("%s: route %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestLightEditorShowsOnlyItsEditorsAndStartsNoServices(t *testing.T) {
	t.Parallel()
	dir := realPath(restoreRoot(t, map[string]string{"notes.txt": "hello\n", "other.md": "# Other\n"}))
	d, calls := lightEditor(t, 140, []string{filepath.Join(dir, "notes.txt")})
	s := d.State()
	if !s.light || !s.noFolder || s.scanRunning || s.root != dir {
		t.Fatalf("light %v noFolder %v scanning %v root %q", s.light, s.noFolder, s.scanRunning, s.root)
	}
	if s.currentFile().path != "notes.txt" || !s.currentFile().ready() {
		t.Fatalf("shown %q ready %v", s.currentFile().path, s.currentFile().ready())
	}
	frame := frameText(d.Frame())
	for _, chrome := range []string{"Files", "Agents", "Terminal", "Problems", "other.md", "Scanning", "Search anything"} {
		if strings.Contains(frame, chrome) {
			t.Errorf("the light editor shows %q:\n%s", chrome, frame)
		}
	}
	for _, want := range []string{"notes.txt", "hello", "Open Folder as Project"} {
		if !strings.Contains(frame, want) {
			t.Errorf("no %q in the light editor:\n%s", want, frame)
		}
	}
	// Commands of the IDE do nothing here: no terminal, no linter.
	d.Send(menuEvent(mToggleTerm))
	d.Send(menuEvent(mNewTerm))
	d.Send(menuEvent(mRunLinters))
	d.Settle()
	if calls.agents.Load()+calls.git.Load()+calls.terms.Load()+calls.lint.Load() > 0 {
		t.Fatalf("services started: agents %d git %d terminals %d linters %d", calls.agents.Load(), calls.git.Load(), calls.terms.Load(), calls.lint.Load())
	}
	if d.State().terms.open || len(d.State().terms.list) > 0 {
		t.Fatal("a terminal opened in the light editor")
	}
	var titles []string
	for _, m := range Menus(d.State()) {
		titles = append(titles, m.Title)
		for _, it := range m.Items {
			if it.ID == mToggleFiles || it.ID == mAddFolder || it.ID == mFindInFiles {
				t.Errorf("menu %s offers %s", m.Title, it.ID)
			}
		}
	}
	if slices.Contains(titles, "Git") || slices.Contains(titles, "Agents") || slices.Contains(titles, "Terminal") || slices.Contains(titles, "Review") {
		t.Fatalf("menus %v", titles)
	}
	if got := d.State().title(); got != "notes.txt — Penne" {
		t.Fatalf("title %q", got)
	}
}

// Editing works as in a workspace: typing, find and multiple carets.
func TestLightEditorEdits(t *testing.T) {
	t.Parallel()
	dir := realPath(restoreRoot(t, map[string]string{"notes.txt": "one two one\n"}))
	d, _ := lightEditor(t, 140, []string{filepath.Join(dir, "notes.txt")})
	typeText(d, "x")
	d.Send(menuEvent(mSelectAllOccurrences)) // the word at the caret: "xone"
	d.Settle()
	f := d.State().currentFile()
	if got := f.doc.Line(0); got != "xone two one" || !f.doc.Dirty() {
		t.Fatalf("line %q dirty %v", got, f.doc.Dirty())
	}
	d.Send(menuEvent(mFind))
	d.Settle()
	typeText(d, "one")
	d.Settle()
	if fs := d.State().find; !fs.open || len(fs.matches) != 2 {
		t.Fatalf("find open %v, %d matches:\n%s", fs.open, len(fs.matches), frameText(d.Frame()))
	}
}

// More files opened on their own join as tabs, by absolute path when they
// are in another folder; clicking a tab shows it.
func TestLightEditorTakesMoreFilesAsTabs(t *testing.T) {
	t.Parallel()
	dir := realPath(restoreRoot(t, map[string]string{"a.txt": "alpha\n"}))
	other := realPath(restoreRoot(t, map[string]string{"b.md": "# Beta\n"}))
	d, calls := lightEditor(t, 140, []string{filepath.Join(dir, "a.txt")})
	b := filepath.Join(other, "b.md")
	d.Send(openFilesEvent(b))
	d.Settle()
	s := d.State()
	if !s.light || s.root != dir || tabPaths(s) != "a.txt "+b || s.currentFile().path != b {
		t.Fatalf("light %v root %q tabs %q shown %q", s.light, s.root, tabPaths(s), s.currentFile().path)
	}
	if head := firstLine(frameText(d.Frame())); !strings.Contains(head, "b.md") || !strings.Contains(head, filepath.Base(other)) {
		t.Fatalf("the title bar does not name b.md in its folder: %q", head)
	}
	clickText(t, d, "a.txt", 0, 140, flatte.MouseLeft, 1)
	if head := firstLine(frameText(d.Frame())); !strings.Contains(head, "a.txt") || !strings.Contains(head, filepath.Base(dir)) {
		t.Fatalf("the title bar did not follow the tab: %q", head)
	}
	if got := d.State().currentFile().path; got != "a.txt" {
		t.Fatalf("clicking the tab showed %q", got)
	}
	if !strings.Contains(frameText(d.Frame()), "alpha") {
		t.Fatalf("a.txt's text is not shown:\n%s", frameText(d.Frame()))
	}
	if calls.git.Load() > 0 || calls.agents.Load() > 0 {
		t.Fatal("a second file started services")
	}
}

// A launch from Finder with a file and no folder to reopen opens the
// light editor rather than asking for a folder or opening a project.
func TestLaunchWithoutFolderOpensTheLightEditor(t *testing.T) {
	t.Parallel()
	home := restoreRoot(t, map[string]string{"private.txt": "x"})
	other := realPath(restoreRoot(t, map[string]string{"c.md": "# c\n", ".git/HEAD": "ref: refs/heads/main\n"}))
	calls := &serviceCalls{}
	s := NewWithoutFolder(home)
	applyTestDeps(t, s, stateAt(t.TempDir()), calls.record)
	d := flatest.Start(App(s), 140)
	t.Cleanup(d.Close)
	d.Send(openFilesEvent(filepath.Join(other, "c.md")))
	d.Settle()
	s = d.State()
	if dlg, asked := d.Dialog(); asked {
		t.Fatalf("asked: %+v", dlg)
	}
	if !s.light || s.root != other || s.currentFile().path != "c.md" || s.scanRunning {
		t.Fatalf("light %v root %q shown %q", s.light, s.root, s.currentFile().path)
	}
	if calls.agents.Load()+calls.git.Load() > 0 {
		t.Fatalf("services started: agents %d git %d", calls.agents.Load(), calls.git.Load())
	}
	if frame := frameText(d.Frame()); strings.Contains(frame, "private.txt") || strings.Contains(frame, "No folder open") {
		t.Fatalf("frame:\n%s", frame)
	}
}

// Open Folder as Project asks for a folder at the shown file's project;
// the folder chosen becomes the workspace, with the light editor's files
// in its tabs and the workspace's services started.
func TestLightEditorOpensAsProject(t *testing.T) {
	t.Parallel()
	repo := realPath(restoreRoot(t, map[string]string{".git/HEAD": "ref: refs/heads/main\n", "docs/plan.md": "# Plan\n", "main.go": "package main\n"}))
	loose := realPath(restoreRoot(t, map[string]string{"x.txt": "x\n"}))
	d, calls := lightEditor(t, 140, []string{filepath.Join(loose, "x.txt"), filepath.Join(repo, "docs", "plan.md")}, stateAt(t.TempDir()))
	if got := d.State().currentFile().path; got != filepath.Join(repo, "docs", "plan.md") {
		t.Fatalf("shown %q", got)
	}
	clickText(t, d, "Open Folder as Project", 0, 140, flatte.MouseLeft, 1)
	dlg, ok := d.Dialog()
	if !ok || dlg.Open == nil || !dlg.Open.Folders || dlg.Open.Directory != repo {
		t.Fatalf("no Open Folder dialog at %q: %+v", repo, dlg)
	}
	d.Answer(flatte.DialogResult{Paths: []string{repo}})
	d.Settle()
	s := d.State()
	if s.light || s.noFolder || s.root != repo || !treeHas(s, "main.go") {
		t.Fatalf("light %v noFolder %v root %q", s.light, s.noFolder, s.root)
	}
	if want := filepath.Join(loose, "x.txt") + " docs/plan.md"; tabPaths(s) != want || s.currentFile().path != "docs/plan.md" {
		t.Fatalf("tabs %q shown %q, want %q", tabPaths(s), s.currentFile().path, want)
	}
	if calls.agents.Load() != 1 {
		t.Fatalf("the agents' receiver started %d times", calls.agents.Load())
	}
	if frame := frameText(d.Frame()); strings.Contains(frame, "Open Folder as Project") || !strings.Contains(frame, "main.go") {
		t.Fatalf("not a workspace's frame:\n%s", frame)
	}
}

// Unsaved edits are asked about before the light editor becomes a
// workspace, as Open Folder asks.
func TestLightEditorAsksBeforeOpeningAProjectWithUnsavedEdits(t *testing.T) {
	t.Parallel()
	dir := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	other := realPath(restoreRoot(t, map[string]string{"b.txt": "b\n"}))
	d, _ := lightEditor(t, 140, []string{filepath.Join(dir, "a.txt")}, stateOff())
	typeText(d, "Z")
	d.Send(menuEvent(mOpenAsProject))
	d.Answer(flatte.DialogResult{Paths: []string{other}})
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil {
		t.Fatalf("no unsaved-changes alert: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Button: quitCancel})
	d.Settle()
	if s := d.State(); !s.light || !s.files["a.txt"].doc.Dirty() {
		t.Fatalf("cancelling left the light editor: light %v", s.light)
	}
}

// A language server starts, lazily, for a language that works on a lone
// file, rooted at the file's folder; one that needs a project does not.
func TestLightEditorStartsOnlyLoneFileServers(t *testing.T) {
	t.Parallel()
	dir := realPath(restoreRoot(t, map[string]string{"main.go": "package main\n", "lib.rs": "fn main() {}\n"}))
	fake := lsptest.New()
	var mu sync.Mutex
	var roots []string
	servers := func(d *deps) {
		d.lspServer = func(lang string) (lsp.Server, bool) {
			return lsp.Server{Command: "fake-" + lang, NeedsProject: lang == "rust"}, lang == "go" || lang == "rust"
		}
		d.lspFind = func(c string) (string, bool) { return c, true }
		d.lspFactory = func(command string, args []string, root string) (lsp.Process, error) {
			mu.Lock()
			roots = append(roots, command+" "+root)
			mu.Unlock()
			return fake.Start(command, args, root)
		}
	}
	d, _ := lightEditor(t, 140, []string{filepath.Join(dir, "lib.rs"), filepath.Join(dir, "main.go")}, servers)
	waitFor(t, d, "the Go server", func(*State) bool { // started off the loop
		mu.Lock()
		defer mu.Unlock()
		return len(roots) > 0
	})
	d.Settle()
	mu.Lock()
	defer mu.Unlock()
	if len(roots) != 1 || roots[0] != "fake-go "+dir {
		t.Fatalf("servers started %q, want only Go's at %q", roots, dir)
	}
}

// The menu filter drops what the light editor has no use for and the
// separators that leaves doubled or at an end.
func TestItemsHereInTheLightEditor(t *testing.T) {
	t.Parallel()
	s := NewLight(filepath.Join(t.TempDir(), "a.txt"))
	sep := flatte.MenuItem{Separator: true}
	got := s.itemsHere([]flatte.MenuItem{
		{ID: mToggleTerm}, sep, {ID: mSave}, sep, {ID: mAddFolder}, sep,
		{Label: "sub", Items: []flatte.MenuItem{{ID: mCommit}}},
		action(actChanges, "a.txt", "Show Changes"), action(actCloseTab, "a.txt", "Close"), sep,
	})
	var ids []string
	for _, it := range got {
		ids = append(ids, it.ID)
	}
	if want := []string{mSave, "", actCloseTab + actSep + "a.txt"}; !slices.Equal(ids, want) {
		t.Fatalf("items %q, want %q", ids, want)
	}
	if s := testState(t, t.TempDir()); s.commandHere(mOpenAsProject) || !s.commandHere(mToggleTerm) {
		t.Fatal("a workspace's commands are not its own")
	}
}

// firstLine is text up to its first line break.
func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}
