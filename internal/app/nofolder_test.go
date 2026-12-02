package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/vcs"
)

// launchWithoutFolder starts Penne as an app launch with no folder to
// reopen, in home (which holds a file it must not list), counting git
// reads.
func launchWithoutFolder(t *testing.T) (*flatest.Driver[State], string, string, *atomic.Int32) {
	t.Helper()
	home, stateDir := restoreRoot(t, map[string]string{"private.txt": "x"}), t.TempDir()
	gitReads := new(atomic.Int32)
	count := func(d *deps) {
		statuses, branches := d.readStatuses, d.listBranches
		d.readStatuses = func(ctx context.Context, path string) (string, map[string]vcs.FileState, error) {
			gitReads.Add(1)
			return statuses(ctx, path)
		}
		d.listBranches = func(ctx context.Context, path string) (vcs.BranchState, error) {
			gitReads.Add(1)
			return branches(ctx, path)
		}
	}
	s := NewWithoutFolder(home)
	applyTestDeps(t, s, stateAt(stateDir), count)
	d := flatest.Start(App(s), 160)
	t.Cleanup(d.Close)
	d.Settle()
	return d, home, stateDir, gitReads
}

func TestLaunchWithoutFolderAsksForOneAndScansNothing(t *testing.T) {
	t.Parallel()
	d, home, stateDir, gitReads := launchWithoutFolder(t)
	dlg, ok := d.Dialog()
	if !ok || dlg.Open == nil || !dlg.Open.Folders {
		t.Fatalf("no Open Folder dialog at launch: %+v", dlg)
	}
	s := d.State()
	if s.scanRunning || len(s.entries.Children) > 0 || gitReads.Load() > 0 {
		t.Fatalf("scanned or read git with no folder: running %v, entries %d, git reads %d", s.scanRunning, len(s.entries.Children), gitReads.Load())
	}
	frame := frameText(d.Frame())
	if strings.Contains(frame, "private.txt") || strings.Contains(frame, "Scanning") || strings.Contains(frame, filepath.Base(home)) {
		t.Fatalf("the frame shows the home folder or a scan:\n%s", frame)
	}
	if !strings.Contains(frame, "No folder open") {
		t.Fatalf("no empty state:\n%s", frame)
	}
	if got := restore.LastRoot(stateDir); got != "" {
		t.Fatalf("Last = %q before a folder opened", got)
	}
}

func TestLaunchWithoutFolderCancelKeepsTheEmptyState(t *testing.T) {
	t.Parallel()
	d, _, stateDir, gitReads := launchWithoutFolder(t)
	d.Answer(flatte.DialogResult{}) // cancelled
	d.Settle()
	s := d.State()
	if !s.noFolder || s.scanRunning || len(s.entries.Children) > 0 || gitReads.Load() > 0 {
		t.Fatalf("cancelling opened or scanned something: noFolder %v, entries %d, git reads %d", s.noFolder, len(s.entries.Children), gitReads.Load())
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "No folder open") {
		t.Fatalf("no empty state after cancel:\n%s", frame)
	}
	if s.title() != "Penne" {
		t.Fatalf("title = %q", s.title())
	}
	d.Send(flatte.QuitRequest{})
	if !d.Quit() {
		t.Fatal("did not quit")
	}
	if _, err := os.Stat(restore.SessionFile(stateDir)); !os.IsNotExist(err) {
		t.Fatalf("quitting with no folder wrote a session: %v", err)
	}
}

func TestLaunchWithoutFolderOpensTheChosenOne(t *testing.T) {
	t.Parallel()
	d, _, stateDir, _ := launchWithoutFolder(t)
	project := realPath(restoreRoot(t, map[string]string{"main.go": "package main\n"}))
	d.Answer(flatte.DialogResult{Paths: []string{project}})
	d.Settle()
	s := d.State()
	if s.noFolder || s.root != project || s.dirs == nil || !treeHas(s, "main.go") {
		t.Fatalf("the chosen folder did not open: noFolder %v, root %q", s.noFolder, s.root)
	}
	if !s.keepState() {
		t.Fatal("the chosen folder's state was not kept")
	}
	if got := restore.LastRoot(stateDir); got != project {
		t.Fatalf("Last = %q, want %q", got, project)
	}
}

func treeHas(s *State, id string) bool {
	for _, row := range s.tree.VisibleRows() {
		if row.ID == id {
			return true
		}
	}
	return false
}
