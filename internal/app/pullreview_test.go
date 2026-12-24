package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/vcs"
)

// pullRepo is a clone of "github.com/o/r" with teamRepo's branch as its pull
// request 12, from a fork: the server has no such branch.
func pullRepo(t *testing.T) (clone, server string) {
	t.Helper()
	server = teamRepo(t)
	gitIn(t, server, "update-ref", "refs/pull/12/head", "topic")
	gitIn(t, server, "branch", "-qD", "topic")
	clone = filepath.Join(realPath(t.TempDir()), "clone")
	gitIn(t, server, "clone", "-q", "file://"+server, clone)
	gitIn(t, clone, "config", "user.name", "Penne Test")
	gitIn(t, clone, "config", "user.email", "penne@example.test")
	gitIn(t, clone, "config", "remote.origin.url", "https://github.com/o/r.git")
	gitIn(t, clone, "config", "url.file://"+server+".insteadOf", "https://github.com/o/r.git")
	return clone, server
}

func pull12() vcs.PullInfo {
	return vcs.PullInfo{Number: 12, Title: "Count from ten", Body: "Nine are taken.", URL: "https://github.com/o/r/pull/12", Author: "ana", State: "OPEN", Base: "main"}
}

func answersPulls(info func() (vcs.PullInfo, error)) testOption {
	return func(d *deps) {
		d.pullRequest = func(context.Context, string, string) (vcs.PullInfo, error) { return info() }
		d.openPulls = func(context.Context, string) ([]vcs.PullInfo, error) {
			got, err := info()
			if err != nil {
				return nil, err
			}
			return []vcs.PullInfo{{Number: 120, Title: "Another", Author: "li", URL: "https://github.com/o/r/pull/120"}, got}, nil
		}
	}
}

func pennesRefs(t *testing.T, dir string) string {
	t.Helper()
	return gitOut(t, dir, "for-each-ref", "--format=%(refname)", "refs/penne")
}

// A pull request picked from the open ones is reviewed as a branch is, from
// refs of Penne's own; the user's stay as they are, and Penne's go with the
// page. What was reviewed is known when it is opened again.
func TestReviewAPullRequest(t *testing.T) {
	t.Parallel()
	root, server := pullRepo(t)
	refs := gitOut(t, root, "for-each-ref")
	d := launchBranch(t, root, answersPulls(func() (vcs.PullInfo, error) { return pull12(), nil }))
	s := d.State()
	waitFor(t, d, "the branches", func(s *State) bool { return s.branches.info.Top != "" && s.branches.tree != nil })
	open := func() *changeList {
		d.Send(flatte.MenuEvent{ID: mReviewPull})
		waitFor(t, d, "the open ones", func(s *State) bool { return s.refPick.open && !s.refPick.loading })
		wantIn(t, d, "#120 Another", "#12 Count from ten", "ana")
		typeText(d, "count")
		d.Send(key(flatte.KeyEnter))
		return branchPageRead(t, d)
	}
	cl := open()
	wantIn(t, d, "Review · pull request 12", "#12 compared with main", "2 commits by", "#12 Count from ten", "Open by ana", "Nine are taken.", "5 files changed")
	if got := pennesRefs(t, root); got != "refs/penne/pull/12/base\nrefs/penne/pull/12/head" {
		t.Fatalf("refs %q", got)
	}
	if got := gitOut(t, root, "for-each-ref", "refs/heads", "refs/remotes", "refs/tags"); got != refs {
		t.Fatalf("the user's refs\n%s\nwere\n%s", got, refs)
	}
	d.Send(nextKey)
	s.acceptChanges(waitReview(t, d, "b.go"), false)

	// A push is not fetched until the user asks.
	gitIn(t, server, "switch", "-q", "--detach", "refs/pull/12/head")
	putFile(t, filepath.Join(server, "d.go"), "package a\n\nvar d = 2\n\nvar more = 1\n")
	gitIn(t, server, "commit", "-qam", "more")
	gitIn(t, server, "update-ref", "refs/pull/12/head", "HEAD")
	gitIn(t, server, "switch", "-q", "main")
	s.openTab(changesTab(cl.key()), true, s.shared().each()[0].fx)
	tick(d)
	if cl.branch.got.Total != 2 {
		t.Fatal("fetched by itself")
	}
	clickText(t, d, "Refresh", 100, 0, flatte.MouseLeft, 1)
	waitFor(t, d, "the push", func(*State) bool { return cl.branch.got.Total == 3 })
	branchPageRead(t, d)
	wantIn(t, d, "1 change since you last looked")

	for len(s.panes[s.pane].tabs) > 0 {
		s.requestCloseTab(0, s.shared().each()[0].fx)
		d.Settle()
	}
	waitFor(t, d, "Penne's refs gone", func(*State) bool { return pennesRefs(t, root) == "" })
	cl = open()
	wantLeft(t, d, cl, "2 changes left + 4 mechanical")
}

// Typed, by number or URL, it needs no GitHub CLI: git fetches it, and it is
// compared with the main branch.
func TestReviewAPullRequestWithoutGH(t *testing.T) {
	t.Parallel()
	root, _ := pullRepo(t)
	d := launchBranch(t, root, answersPulls(func() (vcs.PullInfo, error) { return vcs.PullInfo{}, vcs.ErrNoGH }))
	s := d.State()
	waitFor(t, d, "the branches", func(s *State) bool { return s.branches.info.Top != "" && s.branches.tree != nil })
	d.Send(flatte.MenuEvent{ID: mReviewPull})
	waitFor(t, d, "the refusal", func(s *State) bool { return !s.refPick.loading })
	wantIn(t, d, "The GitHub CLI (gh) is not installed. A number or URL works without it.")
	typeText(d, "https://github.com/o/r/pull/12/files")
	wantIn(t, d, "Review pull request 12")
	d.Send(key(flatte.KeyEnter))
	cl := branchPageRead(t, d)
	wantIn(t, d, "#12 compared with main", "The GitHub CLI (gh) is not installed (only its title, checks and base need it)")
	if len(cl.rows) != 5 {
		t.Fatalf("%d files", len(cl.rows))
	}

	// One that is not there is said not to be, and can be asked for again.
	s.openPullTab(vcs.PullRef{Number: 13}, s.shared().each()[0].fx)
	waitFor(t, d, "the refusal", func(s *State) bool { cl := s.shownChanges(); return cl != nil && cl.err != nil })
	wantIn(t, d, "Could not open pull request 13", "Origin has no pull request 13.")
	d.Send(key(flatte.KeyEnter))
	if !s.shownChanges().branch.asked.fetching {
		t.Fatal("Enter does not try again")
	}
}

func TestReviewAMergedPullRequest(t *testing.T) {
	t.Parallel()
	root, server := pullRepo(t)
	info := pull12()
	info.State, info.BaseTip = "MERGED", gitOut(t, server, "rev-parse", "main")
	gitIn(t, server, "merge", "-q", "--no-ff", "--no-edit", "refs/pull/12/head")
	d := launchBranch(t, root, answersPulls(func() (vcs.PullInfo, error) { return info, nil }))
	s := d.State()
	waitFor(t, d, "the branches", func(s *State) bool { return s.branches.info.Top != "" && s.branches.tree != nil })
	s.openPullTab(vcs.PullRef{Number: 12}, s.shared().each()[0].fx)
	if cl := branchPageRead(t, d); len(cl.rows) != 5 {
		t.Fatalf("%d files", len(cl.rows))
	}
	wantIn(t, d, "Merged already: compared with main as it was before", "Merged, opened by ana")
}

// The penne command takes a number or a URL, but a branch of that name is
// the branch.
func TestCommandReviewsAPullRequest(t *testing.T) {
	t.Parallel()
	root, _ := pullRepo(t)
	d, sh := launchShell(t, root)
	answersPulls(func() (vcs.PullInfo, error) { return pull12(), nil })(&sh.keyWindow().s.deps)
	req := asking("review", false, askedFile(root))
	req.Session = "12"
	if _, r := ask(t, d, req); r.What != "Reviewing pull request 12" || r.Error != "" {
		t.Fatalf("%+v", r)
	}
	if cl := sh.keyWindow().s.shownChanges(); cl == nil || cl.branch == nil || cl.branch.asked == nil || cl.branch.asked.Number != 12 {
		t.Fatalf("shows %+v", cl)
	}
	gitIn(t, root, "branch", "12")
	if _, r := ask(t, d, req); r.What != "Reviewing 12" {
		t.Fatalf("a branch's: %+v", r)
	}
}

// What was left when Penne quit with a pull request open goes at the next
// start.
func TestPullRequestRefsGoAfterARestart(t *testing.T) {
	t.Parallel()
	root, _ := pullRepo(t)
	state := t.TempDir()
	d := launchBranch(t, root, stateAt(state), answersPulls(func() (vcs.PullInfo, error) { return pull12(), nil }))
	s := d.State()
	waitFor(t, d, "the branches", func(s *State) bool { return s.branches.info.Top != "" && s.branches.tree != nil })
	s.openPullTab(vcs.PullRef{Number: 12}, s.shared().each()[0].fx)
	branchPageRead(t, d)
	s.writeState(s.shared().each()[0].fx)
	d.Settle()
	d.Close()
	if pennesRefs(t, root) == "" {
		t.Fatal("no refs to leave")
	}
	d = launchBranch(t, root, stateAt(state))
	waitFor(t, d, "the refs gone", func(s *State) bool { return s.restore.loaded && pennesRefs(t, root) == "" })
}

func TestPullPickerRanksWhatIsTyped(t *testing.T) {
	t.Parallel()
	p := refPicker{pulls: true, found: []vcs.PullInfo{{Number: 120, URL: "https://github.com/o/r/pull/120"}, {Number: 12, URL: "https://github.com/o/r/pull/12"}}, names: []string{"#120 a", "#12 b"}}
	for query, want := range map[string][]int{"": {0, 1}, "12": {1, 0}, "3": {-1}, "https://github.com/x/y/pull/12": {-1}, "https://github.com/O/r/pull/12": {1}} {
		p.query.Value = query
		p.rank()
		var got []int
		for _, h := range p.hits {
			got = append(got, h.Index)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", query, got, want)
		}
	}
	for err, want := range map[error]string{
		vcs.ErrSignedOut: "gh is not signed in: run gh auth login. A number or URL works without it.", errors.New("x"): "X", nil: "No matching pull requests",
	} {
		p.err = err
		if got := p.noPulls(); got != want {
			t.Errorf("%v: %q", err, got)
		}
	}
}

// pullReviewSnapshot is the design snapshot of a second look at a pull
// request that renames files, with a push since the first.
func pullReviewSnapshot(t *testing.T) *State { return secondLook(t).State() }

func secondLook(t *testing.T) *flatest.Driver[State] {
	t.Helper()
	root, server := pullRepo(t)
	gitIn(t, server, "switch", "-q", "--detach", "refs/pull/12/head")
	importer := func(from string) string {
		return "package a\n\n// first is where new numbers start.\nconst first = " + from + "\n\n// taken reports a number the old importer gave out.\nfunc taken(n int) bool {\n\treturn n < first\n}\n\nfunc next(last int) int {\n\tif taken(last) {\n\t\treturn first\n\t}\n\treturn last + 1\n}\n"
	}
	gitIn(t, server, "switch", "-q", "main")
	putFile(t, filepath.Join(server, "importer.go"), importer("1"))
	gitIn(t, server, "add", ".")
	gitIn(t, server, "commit", "-qm", "Importer")
	gitIn(t, server, "switch", "-q", "--detach", "refs/pull/12/head")
	gitIn(t, server, "merge", "-q", "--no-edit", "main")
	gitIn(t, server, "mv", "importer.go", "numbers.go")
	putFile(t, filepath.Join(server, "numbers.go"), importer("10"))
	gitIn(t, server, "commit", "-qam", "Name the file for what it has")
	gitIn(t, server, "update-ref", "refs/pull/12/head", "HEAD")
	d := launchBranch(t, root, answersPulls(func() (vcs.PullInfo, error) { return pull12(), nil }))
	s := d.State()
	waitFor(t, d, "the branches", func(s *State) bool { return s.branches.info.Top != "" && s.branches.tree != nil })
	s.openPullTab(vcs.PullRef{Number: 12}, s.shared().each()[0].fx)
	cl := branchPageRead(t, d)
	d.Send(key(flatte.KeyDown))
	putFile(t, filepath.Join(server, "numbers.go"), strings.Replace(importer("10"), "return last + 1", "return max(last+1, first)", 1))
	gitIn(t, server, "commit", "-qam", "Say it")
	gitIn(t, server, "update-ref", "refs/pull/12/head", "HEAD")
	s.fetchPull(cl, s.shared().each()[0].fx)
	waitFor(t, d, "the push", func(*State) bool { return cl.branch.got.Total == 5 })
	branchPageRead(t, d)
	return d
}

func pullDiffSnapshot(t *testing.T) *State {
	t.Helper()
	d := secondLook(t)
	s := d.State()
	cl := s.shownChanges()
	s.openChange(cl, cl.rowOf("numbers.go"), s.shared().each()[0].fx)
	waitReview(t, d, "numbers.go")
	return s
}

// In a narrow terminal the picker, the page and the diff still say which
// file, and what is new.
func TestPullRequestNarrow(t *testing.T) {
	t.Parallel()
	d := secondLook(t)
	s := d.State()
	d.Resize(56, 40)
	cl := s.shownChanges()
	if row := frameText(d.Frame()); !strings.Contains(row, "numbers.go") {
		t.Fatalf("the row lost its name:\n%s", row)
	}
	s.openChange(cl, cl.rowOf("numbers.go"), s.shared().each()[0].fx)
	waitReview(t, d, "numbers.go")
	wantIn(t, d, "◆ 1 new")
	wantMarked(t, d, " 15 ")
	d.Send(flatte.MenuEvent{ID: mReviewPull})
	waitFor(t, d, "the open ones", func(s *State) bool { return s.refPick.open && !s.refPick.loading })
	wantIn(t, d, "#12 Count from ten")
}
