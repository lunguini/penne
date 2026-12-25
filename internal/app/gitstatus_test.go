package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/penne/internal/vcs"
)

func TestTheTreeShowsGitStatus(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t,
		map[string]string{"a.txt": "a\n", "src/b.txt": "b\n", "src/c.txt": "c\n", ".gitignore": "out/\n"},
		map[string]string{"a.txt": "A\n", "src/new.txt": "n\n"})
	os.Remove(filepath.Join(root, "src", "c.txt"))
	os.MkdirAll(filepath.Join(root, "out"), 0o755)
	os.WriteFile(filepath.Join(root, "out", "x.txt"), []byte("x"), 0o644)
	d := openWorkspace(t, root, 120)
	d.Settle()
	s := d.State()
	want := map[string]vcs.FileState{"a.txt": vcs.FileModified, "src/new.txt": vcs.FileUntracked, "src/c.txt": vcs.FileDeleted, "src": vcs.FileModified}
	for id, st := range want {
		if s.gitStates[id] != st {
			t.Errorf("%s: %v, want %v (all %v)", id, s.gitStates[id], st, s.gitStates)
		}
	}
	if _, ok := s.gitStates["src/b.txt"]; ok {
		t.Error("an unchanged file has a state")
	}
	if _, ok := s.gitStates["out/x.txt"]; ok {
		t.Error("an ignored file has a state")
	}
	s.expand("src")
	s.rebuildTree()
	text := frameText(d.Frame())
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "a.txt") && !strings.Contains(line, "M") {
			t.Errorf("a.txt has no M: %q", line)
		}
		if strings.Contains(line, "new.txt") && !strings.Contains(line, "U") {
			t.Errorf("new.txt has no U: %q", line)
		}
	}
	for _, row := range s.tree.VisibleRows() {
		n := s.treeRowNode(row, treeRowPrefix, "", true, false).(layout.Row)
		var title layout.Label
		for _, k := range n.Children {
			if l, ok := k.(layout.Label); ok && l.Text == row.Label {
				title = l
			}
		}
		c, changed := gitColor(s.gitStates[row.ID])
		if changed && !row.Expandable && title.Style.Color != c {
			t.Errorf("%s colored %v, want %v", row.ID, title.Style.Color, c)
		}
		if row.Expandable && title.Style.Color == c && changed {
			t.Errorf("folder %s shouts its files' change", row.ID)
		}
	}
}

func TestParentIDs(t *testing.T) {
	t.Parallel()
	for id, want := range map[string]string{"a/b/c.txt": "a/b", "a": rootID, rootID: "", "/x/y": "/x", "/": ""} {
		if got := parentID(id); got != want {
			t.Errorf("parentID(%q) = %q, want %q", id, got, want)
		}
	}
}

// A git status read that takes longer than the tick's interval must land:
// the next tick waits for it instead of cancelling it, as a user's refresh
// does not.
func TestGitStatusTickLetsAReadInFlightLand(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, map[string]string{"a.txt": "b\n"})
	var fx flatte.Effects[State]
	var s *State
	reads := 0
	slower := func(d *deps) {
		d.readStatuses = func(ctx context.Context, path string) (string, map[string]vcs.FileState, error) {
			reads++
			if reads == 2 { // the next tick fires while this read is out
				s.pollGitStatus(fx)
			}
			if reads >= 3 { // a read begun after this one sees a clean tree
				return "", map[string]vcs.FileState{}, nil
			}
			return vcs.Statuses(ctx, path)
		}
	}
	app := App(testState(t, root, slower))
	s = app.State
	capturesFx(&app, &fx)
	d := flatest.Start(app, 120)
	t.Cleanup(d.Close)
	d.Settle()
	if reads != 1 || s.gitStates["a.txt"] != vcs.FileModified {
		t.Fatalf("first read: reads %d states %v", reads, s.gitStates)
	}
	s.pollGitStatus(fx)
	d.Settle()
	if reads != 2 || s.gitStates["a.txt"] != vcs.FileModified {
		t.Fatalf("after a tick during a read: reads %d states %v, want the read's result kept", reads, s.gitStates)
	}
	// A user's refresh supersedes a read that is out, as before.
	s.pollGitStatus(fx)
	s.loadGitStatus(fx)
	d.Settle()
	if reads != 4 || s.gitStates["a.txt"] != 0 {
		t.Fatalf("after a refresh during a read: reads %d states %v, want the refresh's result", reads, s.gitStates)
	}
}

// A read that fails for one working tree keeps what the last read found for
// it until one answers; a tree that is gone keeps nothing.
func TestAFailedStatusReadKeepsItsTreesColors(t *testing.T) {
	t.Parallel()
	root, other := branchy(t), branchy(t)
	var failing atomic.Bool
	failsForOther := func(d *deps) {
		read := d.readStatuses
		d.readStatuses = func(ctx context.Context, path string) (string, map[string]vcs.FileState, error) {
			if path == realPath(other) && failing.Load() {
				return "", nil, errors.New("index.lock: another git process holds it")
			}
			return read(ctx, path)
		}
	}
	app := App(testState(t, root, failsForOther))
	s := app.State
	var fx flatte.Effects[State]
	capturesFx(&app, &fx)
	d := flatest.Start(app, 120)
	t.Cleanup(d.Close)
	d.Settle()
	s.addFolder(other, "", fx)
	s.loadGitStatus(fx)
	d.Settle()
	inOther := func(name string) vcs.FileState {
		return s.gitStates[nameIn(s.root, filepath.Join(realPath(other), name))]
	}
	if s.gitStates["pkg/a.go"] != vcs.FileModified || inOther("pkg/a.go") != vcs.FileModified {
		t.Fatalf("before: %v", s.gitStates)
	}
	failing.Store(true)
	putFile(t, filepath.Join(root, "pkg/b.go"), "package pkg // changed now\n")
	s.loadGitStatus(fx)
	d.Settle()
	if inOther("pkg/a.go") != vcs.FileModified || s.gitStates["pkg/b.go"] != vcs.FileModified {
		t.Errorf("a read that fails for one tree: %v, want the other's kept and this one's read", s.gitStates)
	}
	os.Rename(filepath.Join(other, ".git"), filepath.Join(other, "no-git"))
	s.loadGitStatus(fx)
	d.Settle()
	if inOther("pkg/a.go") != vcs.FileClean {
		t.Errorf("a repository removed keeps its colors: %v", s.gitStates)
	}
	os.Rename(filepath.Join(other, "no-git"), filepath.Join(other, ".git"))
	failing.Store(false)
	s.loadGitStatus(fx)
	d.Settle()
	if inOther("pkg/a.go") != vcs.FileModified {
		t.Fatalf("the repository back: %v", s.gitStates)
	}
	s.removeFolder(realPath(other), fx)
	s.loadGitStatus(fx)
	d.Settle()
	if inOther("pkg/a.go") != vcs.FileClean {
		t.Errorf("a tree out of the workspace keeps its colors: %v", s.gitStates)
	}
}
