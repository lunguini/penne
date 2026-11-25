package app

import (
	"context"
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
	cmd.Env = append(env,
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
	realBranches(t)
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
		d.Send(key(flatte.KeyEscape))
	}
}

func TestBranchSwitchReloadsOpenCleanFile(t *testing.T) {
	realBranches(t)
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
	if got := s.file.doc.Line(0); got != "base" {
		t.Fatalf("initial file = %q", got)
	}
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	typeText(d, "rewrite")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.branches.info.Branch != "rewrite" || s.file.doc.Line(0) != "rewrite" || s.file.doc.Dirty() {
		t.Fatalf("after switch: branch=%q line=%q dirty=%v", s.branches.info.Branch, s.file.doc.Line(0), s.file.doc.Dirty())
	}
}

func TestBranchSwitcherIsAbsentOutsideARepository(t *testing.T) {
	realBranches(t)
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
	realBranches(t)
	root := branchWorkspace(t)
	s := NewScanned(root, "")
	if s.branches.info.Branch != "main" {
		t.Fatalf("snapshot branch title = %q", s.branches.info.Branch)
	}
}

func TestBranchContextActionsCreateRenameAndDelete(t *testing.T) {
	realBranches(t)
	root := branchWorkspace(t)
	d := openWorkspace(t, root, 140)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	mainRow := branchRowID(t, s, "main")
	labels := ContextMenu(s, mainRow)
	for _, want := range []string{"Checkout", "New Branch from Here…", "Merge into Current", "Rebase Current onto This", "Rename…", "Delete"} {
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

	copyRow := branchRowID(t, s, "copy")
	pick(t, d, copyRow, "Rename…")
	typeText(d, "renamed")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.branches.info.Branch != "renamed" {
		t.Fatalf("renamed current = %q", s.branches.info.Branch)
	}
	mainRow = branchRowID(t, s, "main")
	pick(t, d, mainRow, "Delete")
	d.Settle()
	if strings.Contains(appBranchGit(t, root, "branch", "--list"), "main") {
		t.Fatal("Delete left the merged main branch")
	}
	if labels := ContextMenu(s, branchRowID(t, s, "renamed")); slices.ContainsFunc(labels, func(it flatte.MenuItem) bool { return it.Label == "Delete" && !it.Disabled }) {
		t.Fatal("current branch can be deleted from its menu")
	}
}

func TestBranchCheckoutConfirmsUnsavedAndDiskChanges(t *testing.T) {
	realBranches(t)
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
	realBranches(t)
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
	realBranches(t)
	root := branchWorkspace(t)
	d := openWorkspace(t, root, 140)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	pick(t, d, branchRowID(t, s, "feature"), "Delete")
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
	realBranches(t)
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
	x, y := textAt(t, d, "Push")
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Target: "branch.push"})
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
	realBranches(t)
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

// realBranches lets the test see its repository's branches.
func realBranches(t *testing.T) {
	t.Helper()
	old := listBranches
	listBranches = vcs.ListBranches
	t.Cleanup(func() { listBranches = old })
}
