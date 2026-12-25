package app

import (
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/testgit"
	"github.com/lunguini/penne/internal/vcs"
)

// The tests here count the git processes what one does all day starts: each
// costs the window a frame beside it, so they are not to creep back.

// gitRuns are the git processes started in some folders.
type gitRuns struct {
	mu        sync.Mutex
	under     []string
	runs      []vcs.Run
	now, most int // at once
}

// countGit counts the git processes started in the folders under from now on.
func countGit(t *testing.T, under ...string) *gitRuns {
	t.Helper()
	g := &gitRuns{}
	for _, dir := range under {
		g.under = append(g.under, dir, realPath(dir))
	}
	t.Cleanup(vcs.WatchRuns(func(r vcs.Run) func() {
		if !slices.ContainsFunc(g.under, func(dir string) bool { return r.Dir == dir || pathWithin(dir, r.Dir) }) {
			return func() {}
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		g.runs = append(g.runs, r)
		g.now++
		g.most = max(g.most, g.now)
		return func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.now--
		}
	}))
	return g
}

// atMost fails when what was started since the last look (or most of it at
// once) is more than n git processes.
func (g *gitRuns) atMost(t *testing.T, what string, n int) {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.runs) > n {
		var said []string
		for _, r := range g.runs {
			said = append(said, "git "+strings.Join(r.Args, " "))
		}
		t.Errorf("%s: %d git processes, want at most %d:\n%s", what, len(g.runs), n, strings.Join(said, "\n"))
	}
	g.runs = nil
}

// branchy is a repository with branches never pushed, a remote and a linked
// worktree, one file of it changed.
func branchy(t *testing.T) string {
	t.Helper()
	files := map[string]string{"keep.txt": "k\n"}
	for _, name := range []string{"a", "b", "c", "d"} {
		files["pkg/"+name+".go"] = "package pkg\n"
	}
	root := commitRepo(t, files, map[string]string{"pkg/a.go": "package pkg // changed\n"})
	origin := filepath.Join(t.TempDir(), "origin.git")
	testgit.Run(t, root, "init", "-q", "--bare", origin)
	testgit.Run(t, root, "remote", "add", "origin", origin)
	testgit.Run(t, root, "push", "-q", "-u", "origin", "main")
	for _, b := range []string{"one", "two", "three", "four"} {
		testgit.Run(t, root, "branch", b)
	}
	testgit.Run(t, root, "worktree", "add", "-q", filepath.Join(t.TempDir(), "linked"), "four")
	return root
}

// quietAgent is a window at root where all that begins with it has landed,
// and what it starts from here on.
func quietAgent(t *testing.T, root string, more ...string) (*liveAgent, *gitRuns) {
	t.Helper()
	a := followAt(t, root)
	for _, dir := range more {
		a.d.State().addFolder(dir, "", a.fx)
	}
	openAll(t, a.d, "keep.txt") // the window is about root's repository, whatever was added
	minute(a.d)
	return a, countGit(t, append(more, root)...)
}

func TestWhatOneDoesAllDayStartsFewGitProcesses(t *testing.T) {
	t.Parallel()
	a, g := quietAgent(t, branchy(t))
	d := a.d
	looks := int(time.Minute / gitStatusEvery)

	open := func(name string) {
		openAll(t, d, name)
		d.Advance(100 * time.Millisecond) // its marks are asked for once it shows
	}
	open("pkg/a.go")
	g.atMost(t, "opening a file in a new folder", 2) // where it is, HEAD's text
	open("pkg/b.go")
	g.atMost(t, "another beside it", 1)
	d.Send(flatte.MenuEvent{ID: mPrevTab})
	typeText(d, "x")
	g.atMost(t, "switching tabs and typing", 0)
	d.Send(flatte.MenuEvent{ID: mSave})
	d.Settle()
	if f := d.State().currentFile(); f.doc.Dirty() {
		t.Fatal("not saved")
	}
	g.atMost(t, "saving", 1)
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	if !d.State().branches.open || len(d.State().branches.info.Local) != 5 {
		t.Fatalf("the popover: %+v", d.State().branches.info.Local)
	}
	d.State().closeBranches()
	g.atMost(t, "the branch popover", 0)
	minute(d)
	g.atMost(t, "a quiet minute", looks)
	d.Send(flatte.MenuEvent{ID: mCommit})
	d.Settle()
	g.atMost(t, "the Commit pane", 2) // the work tree, the last messages
	minute(d)
	g.atMost(t, "a quiet minute with it open", looks)
	d.State().setTool(toolCommit, false)
	d.Send(flatte.FocusEvent{Focused: false})
	d.Settle()
	minute(d)
	g.atMost(t, "a quiet minute behind", int(time.Minute/behindEvery))
}

func TestAnAgentsWriteStartsFewGitProcesses(t *testing.T) {
	t.Parallel()
	other := branchy(t)
	a, g := quietAgent(t, branchy(t), other)
	a.start()
	g.atMost(t, "a session that starts", 1) // its snapshot
	a.edit("pkg/c.go", "package pkg // theirs\n")
	g.atMost(t, "a write in a new folder", 2) // where it is, the status
	a.d.Send(flatte.MenuEvent{ID: mChangedFiles})
	a.d.Settle()
	g.atMost(t, "Changed Files", 4)
	a.edit("pkg/c.go", "package pkg // theirs again\n")
	a.edit("pkg/d.go", "package pkg // theirs\n")
	g.atMost(t, "two writes, listed", 2*3+1) // the status, what differs, what is new; HEAD's text of the file not listed before
	s := a.d.State()
	if s.gitStates["pkg/d.go"] != vcs.FileModified || s.gitStates[realPath(other)+"/pkg/a.go"] != vcs.FileModified && s.gitStates[other+"/pkg/a.go"] != vcs.FileModified {
		t.Errorf("states %v", s.gitStates)
	}
	if cl := s.shownChanges(); cl == nil || !slices.ContainsFunc(cl.rows, func(r changeRow) bool { return r.path == "pkg/d.go" }) {
		t.Error("Changed Files does not list the last write")
	}

	// With the Commit pane open one status is for both, also while the pane
	// reads for itself.
	a.d.Send(flatte.MenuEvent{ID: mCommit})
	s.followReport(a.fx, a.root)
	a.d.Settle()
	g.atMost(t, "opening the Commit pane as a report comes", 2+3+1)
	s.followReport(a.fx, a.root)
	a.d.Settle()
	g.atMost(t, "a report with the Commit pane open", 3)
	s.setTool(toolCommit, false)

	// Reports that come faster than git answers make one more read, not one each.
	a.write("pkg/b.go", "package pkg // fast\n")
	for range 5 {
		s.followReport(a.fx, a.root)
	}
	a.d.Settle()
	g.atMost(t, "five reports at once", 2*3+1)
	if s.gitStates["pkg/b.go"] != vcs.FileModified {
		t.Error("the last of them is not shown")
	}
}

// Looking less is not seeing less: what others did shows as soon as it did.
func TestWhatOthersDidToTheRepositoryShows(t *testing.T) {
	t.Parallel()
	root, other := branchy(t), branchy(t)
	a, _ := quietAgent(t, root, other)
	d, s := a.d, a.d.State()
	pass := func(wait time.Duration) {
		for range wait / time.Second {
			d.Advance(time.Second)
		}
	}
	popover := func() (names []string) {
		d.Send(flatte.MenuEvent{ID: mBranches})
		d.Settle()
		for _, b := range s.branches.info.Local {
			names = append(names, b.Name)
		}
		s.closeBranches()
		return names
	}
	testgit.Run(t, root, "branch", "fresh")
	if names := popover(); !slices.Contains(names, "fresh") {
		t.Errorf("a branch made just now is not in the popover: %q", names)
	}
	testgit.Run(t, root, "switch", "-q", "one")
	pass(2 * time.Second)
	if names := popover(); names[0] != "one" || !s.branches.info.Local[0].Current {
		t.Errorf("switched outside, the popover has %q", names)
	}
	testgit.Run(t, root, "remote", "add", "second", "https://example.test/x")
	popover()
	if !slices.Contains(s.branches.info.Remotes, "second") {
		t.Errorf("remotes %q", s.branches.info.Remotes)
	}

	// A save is seen at once, and does not hold back the other folder's look.
	openAll(t, d, "pkg/b.go")
	typeText(d, "x")
	putFile(t, filepath.Join(other, "pkg/b.go"), "package pkg // outside\n")
	d.Send(flatte.MenuEvent{ID: mSave})
	d.Settle()
	if s.gitStates["pkg/b.go"] != vcs.FileModified {
		t.Error("a saved file has no color yet")
	}
	pass(gitStatusEvery)
	in := func(name string) vcs.FileState {
		return s.gitStates[nameIn(s.root, filepath.Join(realPath(other), name))]
	}
	if in("pkg/b.go") != vcs.FileModified || in("pkg/a.go") != vcs.FileModified {
		t.Errorf("the other folder's files: %v", s.gitStates)
	}

	// The Commit pane follows an index, a stash and a commit made elsewhere.
	openCommitPane(t, d)
	staged := func(path string) bool { return commitRowIndex(s, vcs.Staged, path) >= 0 }
	testgit.Run(t, root, "add", "pkg/a.go")
	pass(gitStatusEvery)
	if !staged("pkg/a.go") {
		t.Error("staged outside, not listed so")
	}
	testgit.Run(t, root, "reset", "-q")
	pass(gitStatusEvery)
	if staged("pkg/a.go") {
		t.Error("unstaged outside, still listed as staged")
	}
	testgit.Run(t, root, "stash")
	pass(gitStatusEvery)
	if len(s.commit.stashes) != 1 || len(s.commit.work.Entries) != 0 {
		t.Errorf("stashed outside: %d stashes, %v", len(s.commit.stashes), s.commit.work.Entries)
	}
	testgit.Run(t, root, "stash", "drop", "-q")
	pass(gitStatusEvery)
	if len(s.commit.stashes) != 0 {
		t.Error("a stash dropped outside is still listed")
	}
}

// A read for one folder that takes the place of another's reads both.
func TestASaveKeepsTheReadItReplaces(t *testing.T) {
	t.Parallel()
	root, other := branchy(t), branchy(t)
	a, _ := quietAgent(t, root, other)
	s := a.d.State()
	putFile(t, filepath.Join(root, "pkg/c.go"), "package pkg // one\n")
	putFile(t, filepath.Join(other, "pkg/c.go"), "package pkg // two\n")
	for _, first := range [][]string{{filepath.Join(root, "pkg/c.go")}, nil} {
		s.loadGitStatus(a.fx, first...)
		s.loadGitStatus(a.fx, filepath.Join(other, "pkg/c.go"))
		a.d.Settle()
		if s.gitStates["pkg/c.go"] != vcs.FileModified || s.gitStates[nameIn(s.root, filepath.Join(realPath(other), "pkg/c.go"))] != vcs.FileModified {
			t.Errorf("after %q: %v", first, s.gitStates)
		}
	}
}

func TestTheLogsAuthorsAreReadWhenAskedFor(t *testing.T) {
	t.Parallel()
	root := branchy(t)
	a, g := quietAgent(t, root)
	d, s := a.d, a.d.State()
	toggleGitLog(s, a.fx)
	d.Settle()
	waitFor(t, d, "the log", func(s *State) bool { return len(s.gitLog.commits) > 0 && !s.gitLog.detail.loading })
	g.atMost(t, "the Git Log", 3) // the log, the commit's message and its files
	s.gitLog.author.Open()
	if !slices.Contains(s.gitLog.author.Options(), "Any author") {
		t.Fatalf("options %q", s.gitLog.author.Options())
	}
	s.readLogAuthors(a.fx)
	if len(s.gitLog.authorList) != 1 {
		t.Errorf("before git answers: %q", s.gitLog.authorList)
	}
	d.Settle()
	g.atMost(t, "its authors", 1)
}
