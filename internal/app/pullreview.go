package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/vcs"
)

// Reviewing a pull request is reviewing a branch (branchreview.go) that is
// not one of the repository's: its two sides are fetched, when the user asks
// for it or presses Refresh and at no other time, into refs of Penne's own
// (vcs.FetchPull), which go when its page does. What GitHub says of it is
// asked with it (deps.pullRequest); without that it is compared with the
// main branch. Nothing is ever sent.

// askedPull is the pull request a branch review is of.
type askedPull struct {
	vcs.PullRef
	base     string // the ref of the branch it is for ("": not known)
	into     string // and that branch's name
	gone     bool   // it is not on the remote any more
	fetching bool
	failed   bool // the last fetch, which cl.err is of
}

// pullName is what the review of pull request n is called, where a branch's
// has the branch: no branch's name has a space.
func pullName(n int) string { return "pull request " + strconv.Itoa(n) }

// heldPulls counts the open pages of each pull request whose refs are in a
// repository, over all windows: the last to close takes the refs away.
type heldPulls struct {
	mu   sync.Mutex // of open alone: the loop takes it
	open map[string]int
	git  sync.Mutex // a fetch and taking refs away are never at work together
}

func (h *heldPulls) held(key string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.open[key] > 0
}

func pullHeldKey(dir string, n int) string { return realPath(dir) + "\x00" + strconv.Itoa(n) }

func (h *heldPulls) hold(key string, by int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.open == nil {
		h.open = map[string]int{}
	}
	if h.open[key] += by; h.open[key] <= 0 {
		delete(h.open, key)
	}
}

// reviewPull opens the review of pull request p of the repository at dir, and
// fetches it. Its tab is the caller's to show.
func (s *State) reviewPull(dir string, p vcs.PullRef, fx flatte.Effects[State]) *changeList {
	dir = s.reviewDir(dir)
	id := s.namedReviewID(dir, pullName(p.Number))
	cl, opened := s.branchPage(dir, id, p.HeadRef())
	br := cl.branch
	if opened {
		br.asked = &askedPull{}
		s.shared().pulls.hold(pullHeldKey(dir, p.Number), 1)
	}
	br.asked.PullRef = p
	s.reviewed[id].Pull = p.String()
	s.fetchPull(cl, fx)
	return cl
}

// fetchPull fetches cl's pull request and asks GitHub about it, keeping what
// was listed on screen until both have answered.
func (s *State) fetchPull(cl *changeList, fx flatte.Effects[State]) {
	br, root, key, dir, held := cl.branch, s.root, cl.key(), cl.dir, &s.shared().pulls
	p, ask := br.asked.PullRef, s.deps.pullRequest
	br.asked.fetching, br.asked.failed, br.pull = true, false, pullState{loading: true}
	cl.err = nil
	type answer struct {
		info    vcs.PullInfo
		infoErr error
		got     vcs.FetchedPull
	}
	flatte.Latest(fx, "review.fetch:"+key,
		func(ctx context.Context) (a answer, err error) {
			a.info, a.infoErr = ask(ctx, dir, p.String())
			if a.infoErr != nil {
				a.info = vcs.PullInfo{}
			}
			held.git.Lock()
			defer held.git.Unlock()
			if !held.held(pullHeldKey(dir, p.Number)) {
				return a, context.Canceled // its page closed
			}
			a.got, err = vcs.FetchPull(ctx, dir, p, a.info)
			return a, err
		},
		func(s *State, a answer, err error) {
			if s.root != root || s.changes[key] != cl {
				return // the workspace changed, or the tab closed
			}
			br.asked.fetching = false
			br.setPull(a.info, a.infoErr)
			if err != nil {
				if br.asked.failed, cl.err = true, err; !cl.loaded {
					cl.brief.at = idBriefPull // the one thing to do about it
				}
				return
			}
			br.asked.base, br.asked.into, br.asked.gone = a.got.Base, a.info.Base, a.got.Gone
			s.loadChanges(cl, fx)
		})
}

// setPull keeps what GitHub said of the branch's pull request.
func (br *branchReview) setPull(got vcs.PullInfo, err error) {
	br.pull = pullState{err: err, got: got, loaded: err == nil}
	short, cut := clipMarkdown(got.Body)
	br.pull.whole, br.pull.short, br.pull.cut = docTextOf(got.Body, true), docTextOf(short, true), cut
}

// closePull lets go of the pull request cl was a review of, its page closed.
func (s *State) closePull(cl *changeList, fx flatte.Effects[State]) {
	if cl == nil || cl.branch == nil || cl.branch.asked == nil {
		return
	}
	n := cl.branch.asked.Number
	s.shared().pulls.hold(pullHeldKey(cl.dir, n), -1)
	s.dropPullRefs(cl.dir, []int{n}, fx)
}

// dropPullRefs takes away the refs of pull requests of the repository at dir,
// but those with an open page.
func (s *State) dropPullRefs(dir string, numbers []int, fx flatte.Effects[State]) {
	held := &s.shared().pulls
	flatte.Go(fx, "review.drop:"+dir,
		func(ctx context.Context) (struct{}, error) {
			held.git.Lock()
			defer held.git.Unlock()
			for _, n := range numbers {
				if !held.held(pullHeldKey(dir, n)) {
					_ = vcs.DropPull(ctx, dir, n) // tried again when the workspace is next opened
				}
			}
			return struct{}{}, nil
		},
		func(*State, struct{}, error) {})
}

// dropOldPulls takes away what is left of the pull requests among those
// reviewed whose pages were open when Penne quit.
func (s *State) dropOldPulls(fx flatte.Effects[State]) {
	in := map[string][]int{}
	for _, rec := range s.reviewed {
		if p, ok := vcs.ParsePull(rec.Pull); ok {
			dir := filepath.Join(s.rootAbs(), branchReviewDir(rec.ID))
			in[dir] = append(in[dir], p.Number)
		}
	}
	for dir, numbers := range in {
		s.dropPullRefs(dir, numbers, fx)
	}
}

// refName is ref, one side of the review, as the user calls it.
func (br *branchReview) refName(ref string) string {
	switch {
	case br.asked == nil || !vcs.IsPullRef(ref):
		return shortRef(ref)
	case ref == br.asked.base:
		return br.asked.into
	}
	return "#" + strconv.Itoa(br.asked.Number)
}

// merged reports a pull request GitHub says is merged already.
func (br *branchReview) merged() bool {
	return br.asked != nil && br.pull.loaded && br.pull.got.State == "MERGED"
}

// openPullPick lists the open pull requests of the project's repository, as
// GitHub has them, to review one; any other is typed.
func (s *State) openPullPick(fx flatte.Effects[State]) {
	info := &s.branches.info
	switch {
	case info.Top == "":
		s.notice = "Not in a git repository"
		return
	case len(info.Remotes) == 0:
		s.notice = "This repository has no remote"
		return
	}
	s.closeOverlay()
	s.refPick = refPicker{open: true, pulls: true, loading: true}
	list, top := s.deps.openPulls, info.Top
	flatte.Latest(fx, "refpick.pulls",
		func(ctx context.Context) ([]vcs.PullInfo, error) { return list(ctx, top) },
		func(s *State, pulls []vcs.PullInfo, err error) {
			p := &s.refPick
			if !p.open || !p.pulls {
				return
			}
			p.loading, p.err, p.found = false, err, pulls
			p.names = nil
			for _, one := range pulls {
				p.names = append(p.names, pullTitle(one))
			}
			p.rank()
		})
}

// openPullTab opens the review of p, of the project's repository.
func (s *State) openPullTab(p vcs.PullRef, fx flatte.Effects[State]) {
	s.openTab(changesTab(s.reviewPull(s.project(), p, fx).key()), true, fx)
}

// noPulls says why the picker lists no pull request.
func (p *refPicker) noPulls() string {
	switch {
	case p.loading:
		return "Asking GitHub…"
	case errors.Is(p.err, vcs.ErrNoGH), errors.Is(p.err, vcs.ErrSignedOut):
		return sentence(p.err.Error()) + ". A number or URL works without it."
	case p.err != nil:
		return sentence(p.err.Error())
	case len(p.found) == 0:
		return "No open pull requests"
	}
	return "No matching pull requests"
}

// rankPulls puts the pull request whose number or URL is typed first: a
// listed one, else one to ask for (Index -1).
func (p *refPicker) rankPulls() {
	var ok bool
	if p.typed, ok = vcs.ParsePull(p.query.Value); !ok {
		return
	}
	i := slices.IndexFunc(p.found, func(one vcs.PullInfo) bool {
		at, _ := vcs.ParsePull(one.URL)
		return one.Number == p.typed.Number && (p.typed.Repo == "" || p.typed.Repo == at.Repo)
	})
	first := []fuzzy.Hit{{Index: i}}
	for _, h := range p.hits {
		if h.Index != i {
			first = append(first, h)
		}
	}
	p.hits = first
}

// pullTitle is a pull request as a list names it.
func pullTitle(p vcs.PullInfo) string {
	return "#" + strconv.Itoa(p.Number) + " " + agent.PlainText(p.Title, 0)
}

// sentence is said as one begins; a command's name stays as it is.
func sentence(said string) string {
	if said = agent.PlainText(said, 200); said == "" || strings.HasPrefix(said, "gh ") {
		return said
	}
	return strings.ToUpper(said[:1]) + said[1:]
}
