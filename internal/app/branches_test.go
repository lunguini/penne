package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/penne/internal/vcs"
)

func appBranchGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var env []string
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, "GIT_CONFIG_GLOBAL=") && !strings.HasPrefix(item, "GIT_CONFIG_SYSTEM=") &&
			!strings.HasPrefix(item, "GIT_AUTHOR_NAME=") && !strings.HasPrefix(item, "GIT_AUTHOR_EMAIL=") &&
			!strings.HasPrefix(item, "GIT_COMMITTER_NAME=") && !strings.HasPrefix(item, "GIT_COMMITTER_EMAIL=") {
			env = append(env, item)
		}
	}
	cmd.Env = append(slices.Clip(env),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=Penne Test", "GIT_AUTHOR_EMAIL=penne@example.test",
		"GIT_COMMITTER_NAME=Penne Test", "GIT_COMMITTER_EMAIL=penne@example.test")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func branchWorkspace(t *testing.T) string {
	t.Helper()
	root := gitWorkspace(t, map[string]string{"a.txt": "base\n"}, nil)
	appBranchGit(t, root, "config", "user.name", "Penne Test")
	appBranchGit(t, root, "config", "user.email", "penne@example.test")
	appBranchGit(t, root, "switch", "-c", "feature")
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	appBranchGit(t, root, "add", "b.txt")
	appBranchGit(t, root, "commit", "-q", "-m", "feature")
	appBranchGit(t, root, "switch", "main")
	return root
}

func branchRowID(t *testing.T, s *State, name string) string {
	t.Helper()
	for i, choice := range s.branchChoices() {
		if choice.branch.Name == name {
			return branchRowPrefix + strconv.Itoa(i)
		}
	}
	t.Fatalf("no branch %q in %+v", name, s.branchChoices())
	return ""
}

func TestBranchPickerFiltersAndChecksOut(t *testing.T) {
	t.Parallel()
	root := branchWorkspace(t)
	d := openWorkspace(t, root, 140)
	s := d.State()
	if s.branches.info.Branch != "main" || !strings.Contains(frameText(d.Frame()), "main ▾") {
		t.Fatalf("branch title = %q\n%s", s.branches.info.Branch, frameText(d.Frame()))
	}
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	if !s.branches.open || !strings.Contains(frameText(d.Frame()), "feature") || !strings.Contains(frameText(d.Frame()), "LOCAL") {
		t.Fatalf("branch popover did not list branches:\n%s", frameText(d.Frame()))
	}
	d.Send(char('f'))
	if choices := s.branchChoices(); len(choices) != 1 || choices[0].branch.Name != "feature" {
		t.Fatalf("filter choices = %+v", choices)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.branches.info.Branch != "feature" || appBranchGit(t, root, "symbolic-ref", "--short", "HEAD") != "feature" {
		t.Fatalf("checkout branch = %q", s.branches.info.Branch)
	}
	found := false
	for _, row := range s.tree.VisibleRows() {
		found = found || row.ID == "b.txt"
	}
	if !found {
		t.Fatal("file tree did not rescan after checkout")
	}
	if s.branches.open {
		t.Fatal("the popover stayed open after the checkout")
	}
}

func TestBranchPickerEscapeClosesWhileWriteIsBusy(t *testing.T) {
	t.Parallel()
	d := launch(t, t.TempDir())
	s := d.State()
	busy := "Fetching…"
	s.branches.open = true
	s.branches.busy = &busy

	d.Send(key(flatte.KeyEscape))
	if s.activeOverlay() != overlayNone || s.branches.open {
		t.Fatalf("Escape left the busy branch picker open: overlay=%v", s.activeOverlay())
	}
	if s.branches.busy == nil {
		t.Fatal("Escape cancelled the background branch operation")
	}
}

func TestBranchSwitchReloadsOpenCleanFile(t *testing.T) {
	t.Parallel()
	root := branchWorkspace(t)
	appBranchGit(t, root, "switch", "-c", "rewrite", "main")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("rewrite\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	appBranchGit(t, root, "commit", "-qam", "rewrite file")
	appBranchGit(t, root, "switch", "main")
	d := openWorkspace(t, root, 140)
	s := d.State()
	openAll(t, d, "a.txt")
	if got := s.currentFile().doc.Line(0); got != "base" {
		t.Fatalf("initial file = %q", got)
	}
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	typeText(d, "rewrite")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.branches.info.Branch != "rewrite" || s.currentFile().doc.Line(0) != "rewrite" || s.currentFile().doc.Dirty() {
		t.Fatalf("after switch: branch=%q line=%q dirty=%v", s.branches.info.Branch, s.currentFile().doc.Line(0), s.currentFile().doc.Dirty())
	}
}

func TestBranchSwitcherIsAbsentOutsideARepository(t *testing.T) {
	t.Parallel()
	d := openWorkspace(t, t.TempDir(), 120)
	s := d.State()
	if s.branches.info.Top != "" || strings.Contains(frameText(d.Frame()), "main ▾") {
		t.Fatalf("branch switcher outside Git: %+v\n%s", s.branches.info, frameText(d.Frame()))
	}
	for _, menu := range Menus(s) {
		for _, it := range menu.Items {
			if it.ID == mBranches && !it.Disabled {
				t.Fatal("Branches menu is enabled outside a repository")
			}
		}
	}
}

func TestScannedSnapshotIncludesBranchTitle(t *testing.T) {
	t.Parallel()
	root := branchWorkspace(t)
	s := testScannedState(t, root, "")
	if s.branches.info.Branch != "main" {
		t.Fatalf("snapshot branch title = %q", s.branches.info.Branch)
	}
}

func TestBranchContextActionsCreateRenameAndDelete(t *testing.T) {
	t.Parallel()
	root := branchWorkspace(t)
	d := openWorkspace(t, root, 140)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	mainRow := branchRowID(t, s, "main")
	labels := ContextMenu(s, mainRow)
	for _, want := range []string{"Checkout", "New Branch from Here…", "Merge into Current", "Rebase Current onto This", "Compare with Current", "Rename…", "Delete…"} {
		found := false
		for _, it := range labels {
			found = found || it.Label == want
		}
		if !found {
			t.Errorf("branch context menu lacks %q: %+v", want, labels)
		}
	}
	pick(t, d, mainRow, "New Branch from Here…")
	if s.branches.mode != "new" || s.branches.start != "refs/heads/main" {
		t.Fatalf("new branch form = %+v", s.branches)
	}
	typeText(d, "copy")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.branches.info.Branch != "copy" {
		t.Fatalf("new branch current = %q", s.branches.info.Branch)
	}
	if s.branches.open {
		t.Fatal("the popover stayed open after the checkout")
	}

	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	copyRow := branchRowID(t, s, "copy")
	pick(t, d, copyRow, "Rename…")
	typeText(d, "renamed")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.branches.info.Branch != "renamed" {
		t.Fatalf("renamed current = %q", s.branches.info.Branch)
	}
	mainRow = branchRowID(t, s, "main")
	pick(t, d, mainRow, "Delete…")
	d.Settle()
	if strings.Contains(appBranchGit(t, root, "branch", "--list"), "main") {
		t.Fatal("Delete left the merged main branch")
	}
	if labels := ContextMenu(s, branchRowID(t, s, "renamed")); slices.ContainsFunc(labels, func(it flatte.MenuItem) bool { return it.Label == "Delete…" && !it.Disabled }) {
		t.Fatal("current branch can be deleted from its menu")
	}
}

func TestBranchCheckoutConfirmsUnsavedAndDiskChanges(t *testing.T) {
	t.Parallel()
	root := branchWorkspace(t)
	d := openWorkspace(t, root, 140)
	s := d.State()
	openAll(t, d, "a.txt")
	typeText(d, "unsaved")
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	d.Send(char('f'))
	d.Send(key(flatte.KeyEnter))
	if dialog, ok := d.Dialog(); !ok || dialog.Alert == nil || dialog.Alert.Buttons[0] != "Save All and Switch" {
		t.Fatalf("unsaved checkout dialog = %+v, %v", dialog, ok)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	if dialog, ok := d.Dialog(); !ok || dialog.Alert == nil || dialog.Alert.Buttons[0] != "Switch anyway" {
		t.Fatalf("disk checkout dialog = %+v, %v", dialog, ok)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	if s.branches.info.Branch != "feature" {
		t.Fatalf("checkout after confirmations = %q", s.branches.info.Branch)
	}
	if got, err := os.ReadFile(filepath.Join(root, "a.txt")); err != nil || !strings.Contains(string(got), "unsaved") {
		t.Fatalf("saved buffer = %q, %v", got, err)
	}
}

func TestBranchPickerEscapesAndMouseCheckout(t *testing.T) {
	t.Parallel()
	root := branchWorkspace(t)
	d := openWorkspace(t, root, 140)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	row := branchRowID(t, s, "feature")
	x, y := textAt(t, d, "feature")
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Target: row})
	d.Settle()
	if s.branches.info.Branch != "feature" {
		t.Fatalf("mouse checkout = %q", s.branches.info.Branch)
	}
	d.Send(key(flatte.KeyEscape))
	if s.branches.open {
		t.Fatal("Escape did not close the branch popover")
	}
}

func TestBranchDeleteConfirmsBeforeForce(t *testing.T) {
	t.Parallel()
	root := branchWorkspace(t)
	d := openWorkspace(t, root, 140)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	pick(t, d, branchRowID(t, s, "feature"), "Delete…")
	if dialog, ok := d.Dialog(); !ok || dialog.Alert == nil || dialog.Alert.Buttons[0] != "Force Delete" {
		t.Fatalf("unmerged delete dialog = %+v, %v", dialog, ok)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	if strings.Contains(appBranchGit(t, root, "branch", "--list"), "feature") {
		t.Fatal("confirmed force delete left the branch")
	}
}

func TestBranchPushConfirmsRemoteAndSetsUpstream(t *testing.T) {
	t.Parallel()
	root := branchWorkspace(t)
	remote := filepath.Join(t.TempDir(), "origin.git")
	cmd := exec.Command("git", "init", "--bare", "-q", remote)
	cmd.Env = appBranchEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v %s", err, out)
	}
	appBranchGit(t, root, "remote", "add", "origin", remote)
	appBranchGit(t, root, "push", "origin", "main")
	d := openWorkspace(t, root, 140)
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	clickTarget(t, d, "branch.push") // the popover's push icon
	d.Settle()
	dialog, ok := d.Dialog()
	if !ok || dialog.Alert == nil || !strings.Contains(dialog.Alert.Message, "origin/main") {
		t.Fatalf("upstream confirmation = %+v, %v", dialog, ok)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	if got := appBranchGit(t, remote, "rev-parse", "refs/heads/main"); got != appBranchGit(t, root, "rev-parse", "HEAD") {
		t.Fatalf("remote main %s, local main %s", got, appBranchGit(t, root, "rev-parse", "HEAD"))
	}
	if got := appBranchGit(t, root, "rev-parse", "--abbrev-ref", "@{upstream}"); got != "origin/main" {
		t.Fatalf("upstream = %q", got)
	}
}

func appBranchEnv() []string {
	var env []string
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, "GIT_CONFIG_GLOBAL=") && !strings.HasPrefix(item, "GIT_CONFIG_SYSTEM=") {
			env = append(env, item)
		}
	}
	return append(env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
}

func TestBranchMergeConflictOffersAbort(t *testing.T) {
	t.Parallel()
	root := branchWorkspace(t)
	appBranchGit(t, root, "switch", "-c", "topic")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("topic\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	appBranchGit(t, root, "commit", "-qam", "topic change")
	appBranchGit(t, root, "switch", "main")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	appBranchGit(t, root, "commit", "-qam", "main change")
	d := openWorkspace(t, root, 140)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	pick(t, d, branchRowID(t, s, "topic"), "Merge into Current")
	if dialog, ok := d.Dialog(); !ok || dialog.Alert == nil || !strings.Contains(dialog.Alert.Title, "Merge stopped: 1 conflicts") || dialog.Alert.Buttons[0] != "Abort Merge" {
		t.Fatalf("merge conflict dialog = %+v, %v", dialog, ok)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	state, err := vcs.Head(context.Background(), root)
	if err != nil || state.Operation != "" || state.Branch != "main" {
		t.Fatalf("after abort = %+v, %v", state, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "a.txt")); err != nil || string(got) != "main\n" {
		t.Fatalf("main file after abort = %q, %v", got, err)
	}
}

func TestBranchAbortConfirmsBeforeDiscardingResolutions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		run  func(context.Context, string, string) error
	}{{"Merge", vcs.Merge}, {"Rebase", vcs.Rebase}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := gitWorkspace(t, map[string]string{"a.txt": "base\n"}, nil)
			path := filepath.Join(root, "a.txt")
			write := func(text string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			appBranchGit(t, root, "switch", "-c", "topic")
			write("topic\n")
			appBranchGit(t, root, "commit", "-qam", "topic change")
			appBranchGit(t, root, "switch", "main")
			write("main\n")
			appBranchGit(t, root, "commit", "-qam", "main change")
			var conflict *vcs.ConflictError
			if err := tc.run(context.Background(), root, "topic"); !errors.As(err, &conflict) {
				t.Fatalf("expected a conflict, got %v", err)
			}
			write("staged resolution\n")
			appBranchGit(t, root, "add", "a.txt")
			write("unstaged resolution\n")
			d := openWorkspace(t, root, 140)
			d.Send(flatte.MenuEvent{ID: mBranches})
			d.Settle()
			label := "Abort " + tc.name
			x, y := textAt(t, d, label)
			d.Send(click(x, y))
			d.Settle()
			dialog, ok := d.Dialog()
			if !ok || dialog.Alert == nil || dialog.Alert.Buttons[0] != label || !strings.Contains(dialog.Alert.Message, "a.txt") {
				t.Fatalf("abort confirmation = %+v, %v", dialog, ok)
			}
			d.Answer(flatte.DialogResult{Button: 1})
			d.Settle()
			if got, err := os.ReadFile(path); err != nil || string(got) != "unstaged resolution\n" {
				t.Fatalf("file after cancellation = %q, %v", got, err)
			}
			if got := appBranchGit(t, root, "show", ":a.txt"); got != "staged resolution" {
				t.Fatalf("index after cancellation = %q", got)
			}
			if tc.name == "Merge" {
				// Git refuses to abort a merge while the worktree differs from the staged resolution.
				write("staged resolution\n")
			}
			x, y = textAt(t, d, label)
			d.Send(click(x, y))
			d.Settle()
			d.Answer(flatte.DialogResult{Button: 0})
			d.Settle()
			if got, err := os.ReadFile(path); err != nil || string(got) != "main\n" {
				t.Fatalf("file after confirmed abort = %q, %v (branch error %q)", got, err, d.State().branches.err)
			}
		})
	}
}

func TestBranchRebaseConfirmsBeforeRewriting(t *testing.T) {
	t.Parallel()
	root := branchWorkspace(t)
	prev := appBranchGit(t, root, "rev-parse", "HEAD")
	d := openWorkspace(t, root, 140)
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	row := branchRowID(t, d.State(), "feature")
	pick(t, d, row, "Rebase Current onto This")
	d.Settle()
	if dialog, ok := d.Dialog(); !ok || dialog.Alert == nil || dialog.Alert.Buttons[0] != "Rebase" {
		t.Fatalf("rebase confirmation = %+v, %v", dialog, ok)
	}
	d.Answer(flatte.DialogResult{Button: 1})
	d.Settle()
	if got := appBranchGit(t, root, "rev-parse", "HEAD"); got != prev {
		t.Fatalf("HEAD after cancellation = %s, want %s", got, prev)
	}
	pick(t, d, row, "Rebase Current onto This")
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	if got := appBranchGit(t, root, "rev-parse", "HEAD"); got != appBranchGit(t, root, "rev-parse", "refs/heads/feature") {
		t.Fatalf("HEAD after confirmed rebase = %s", got)
	}
}

func TestBranchPreparationReleasesRepositoryAfterItDisappears(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"Checkout", "Push"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			root := branchWorkspace(t)
			d := openWorkspace(t, root, 140)
			s := d.State()
			d.Send(flatte.MenuEvent{ID: mBranches})
			d.Settle()
			if action == "Push" { // one press on the popover's push icon, not settled
				r := frameLayout(d).Rects["branch.push"]
				d.Send(click(r.X, r.Y))
			} else {
				d.Send(flatte.MenuEvent{ID: actBranchCheckout + actSep + "refs/heads/feature"})
			}
			if s.branches.busy == nil {
				t.Fatal("branch preparation was not started")
			}
			s.branches.info = vcs.BranchState{}
			s.branches.open = false
			d.Settle()
			if s.branchesHeld() {
				t.Fatalf("finished action held the repository: busy=%v pending=%+v", s.branches.busy != nil, s.branches.pending)
			}
			if _, ok := d.Dialog(); ok {
				t.Fatal("stale result opened a dialog")
			}
			if got := appBranchGit(t, root, "symbolic-ref", "HEAD"); got != "refs/heads/main" {
				t.Fatalf("stale result changed HEAD to %q", got)
			}
		})
	}
}

func TestBranchSaveDoesNotSwitchAReplacementRepository(t *testing.T) {
	t.Parallel()
	root, replacement := branchWorkspace(t), branchWorkspace(t)
	d := openWorkspace(t, root, 140)
	openAll(t, d, "a.txt")
	typeText(d, "unsaved")
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	pick(t, d, branchRowID(t, d.State(), "feature"), "Checkout")
	if dialog, ok := d.Dialog(); !ok || dialog.Alert == nil || dialog.Alert.Buttons[0] != "Save All and Switch" {
		t.Fatalf("unsaved checkout dialog = %+v, %v", dialog, ok)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	state, err := vcs.Head(context.Background(), replacement)
	if err != nil {
		t.Fatal(err)
	}
	d.State().branches.info = state
	d.Settle()
	if got := appBranchGit(t, replacement, "symbolic-ref", "HEAD"); got != "refs/heads/main" {
		t.Fatalf("late save switched the replacement repository to %q", got)
	}
	if b := d.State().branches; b.pending != nil || b.saving || b.busy != nil {
		t.Fatalf("finished save left a pending checkout: %+v", b.pending)
	}
}

// A branch's actions are a submenu behind its ›, as its context menu's:
// → opens it beside the row, ↑/↓ skip what is disabled, Enter runs one, ←
// closes it; a click on the › opens it and on an action runs it. Enter on
// the row still checks it out.
func TestBranchSubmenu(t *testing.T) {
	t.Parallel()
	root := branchWorkspace(t)
	d := openWorkspace(t, root, 140)
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	s := d.State()
	for s.branchChoices()[s.branches.cursor].branch.Name != "main" {
		d.Send(key(flatte.KeyDown))
	}
	d.Send(key(flatte.KeyRight))
	if s.branches.sub != s.branches.cursor || !strings.Contains(frameText(d.Frame()), "Compare with Current") {
		t.Fatalf("→ did not open the submenu (sub %d):\n%s", s.branches.sub, frameText(d.Frame()))
	}
	if s.branches.subCursor != 0 {
		t.Fatalf("first action %d, want Checkout", s.branches.subCursor)
	}
	for range 3 { // New Branch, Review Branch; main is current: Merge, Rebase, Compare are skipped
		d.Send(key(flatte.KeyDown))
	}
	if items := s.branchActions(s.branchChoices()[s.branches.sub]); items[s.branches.subCursor].kind != actBranchRename {
		t.Fatalf("↓↓↓ landed on %q, want Rename… past the disabled ones", items[s.branches.subCursor].label)
	}
	d.Send(key(flatte.KeyLeft))
	if s.branches.sub != -1 || !s.branches.open {
		t.Fatalf("← left sub %d open %v", s.branches.sub, s.branches.open)
	}
	// The feature branch: its › by click, then Compare with Current.
	row := branchRowID(t, s, "feature")
	i := strings.TrimPrefix(row, branchRowPrefix)
	clickTarget(t, d, branchSubPrefix+i)
	if s.branches.sub < 0 {
		t.Fatal("a click on › did not open the submenu")
	}
	clickTarget(t, d, branchSubActPrefix+"5") // Compare with Current
	d.Settle()
	if s.branches.open || !strings.HasPrefix(s.currentFile().path, changesPrefix) || !strings.Contains(s.currentFile().path, againstSep+"feature") {
		t.Fatalf("compare opened %q (open %v)", s.currentFile().path, s.branches.open)
	}
	if cl := s.shownChanges(); cl == nil || cl.against != "feature" || len(cl.rows) != 1 || cl.rows[0].path != "b.txt" {
		t.Fatalf("compare list: %+v", cl)
	}
}

// A branch write waits while a commit run is under way, as a commit run waits
// for a branch write: git takes one write at a time.
func TestBranchWriteWaitsForCommitRun(t *testing.T) {
	s := testState(t, t.TempDir())
	s.branches.info.Top = s.root
	if !s.branchAvailable() {
		t.Fatal("branches unavailable with no git work under way")
	}
	s.commit.busy = "Committing…"
	if s.branchAvailable() {
		t.Fatal("a branch write could start while a commit run is busy")
	}
	s.commit.busy = ""
	s.branchWriteActive = true
	if !s.gitBusy() {
		t.Fatal("gitBusy misses a branch write")
	}
}
