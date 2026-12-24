package app

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/vcs"
)

// A session works, and a list compares, in a worktree someone may remove.
// Its diffs, its Changes page and the agent's card then say so, with the
// branch's review, which is what is left of the work, and nothing to accept
// or reject.

// removedReviewPrefix starts Review Branch's ID, before the worktree's top.
const removedReviewPrefix = "removed.review:"

// removedTree is a worktree whose folder is gone.
type removedTree struct {
	branch string // what it had checked out
	ours   bool   // it was of the workspace's repository
}

// missingDir reports that nothing is at dir.
func missingDir(dir string) bool {
	_, err := os.Stat(dir)
	return errors.Is(err, fs.ErrNotExist)
}

// lookAtTrees looks, off the loop, whether the worktrees sessions and lists
// are in are still there.
func (s *State) lookAtTrees(fx flatte.Effects[State]) {
	type tree struct{ branch, repo string }
	trees := map[string]tree{}
	for _, cl := range s.changes {
		if cl.branch == nil && cl.repo != "" {
			trees[cl.set.Top] = tree{cl.set.Branch, cl.repo}
		}
	}
	for _, sess := range s.agents.sessions {
		for _, p := range sess.Places {
			if p.Repo != "" {
				trees[p.Top] = tree{p.Branch, p.Repo}
			}
		}
	}
	if len(trees) == 0 && len(s.removed) == 0 {
		return
	}
	gitDir := s.branches.info.GitDir
	flatte.Latest(fx, "trees.look",
		func(ctx context.Context) (map[string]removedTree, error) {
			gone := map[string]removedTree{}
			for top, t := range trees {
				if missingDir(top) {
					gone[top] = removedTree{branch: t.branch, ours: vcs.SharesRepo(gitDir, t.repo)}
				}
			}
			return gone, ctx.Err()
		},
		func(s *State, gone map[string]removedTree, err error) {
			if err != nil || maps.Equal(s.removed, gone) {
				return
			}
			was := s.removed
			s.removed = gone
			for _, dv := range s.diffs {
				if dv.treeGone = s.removedUnder(dv.path) != ""; dv.treeGone {
					dv.clearPicks()
					dv.chosen = nil
				}
			}
			for top := range was {
				if _, still := gone[top]; !still { // it is back
					s.refreshChanges(top, fx)
				}
			}
		})
}

// removedUnder is the removed worktree that path (a tab's name of a file) is
// in ("": none).
func (s *State) removedUnder(path string) string {
	if len(s.removed) == 0 {
		return ""
	}
	at := onDisk(realPath(s.rootAbs()), path)
	for top := range s.removed {
		if at == top || pathWithin(top, at) {
			return top
		}
	}
	return ""
}

// removedTop is the removed worktree cl lists ("": it is there, or cl is a
// branch's, which reads commits).
func (s *State) removedTop(cl *changeList) string {
	if len(s.removed) == 0 || cl.branch != nil {
		return ""
	}
	for _, top := range []string{cl.set.Top, cl.dir} {
		if _, gone := s.removed[top]; gone {
			return top
		}
	}
	return ""
}

// removedBranch is the branch the removed worktree at top had, and whether
// it can still be reviewed here.
func (s *State) removedBranch(top string) (string, bool) {
	t := s.removed[top]
	ok := t.ours && slices.ContainsFunc(s.branches.info.Local, func(b vcs.Branch) bool { return b.Name == t.branch })
	return t.branch, ok
}

func removedTitle(top string) string { return "The worktree " + filepath.Base(top) + " was removed" }

// removedPage stands for the diff or the list of a removed worktree:
// centred, or in wrapped lines where the pane is too narrow for that.
func (s *State) removedPage(v paneView, top string, g bool) layout.Node {
	title, hint := removedTitle(top), ""
	var actions []layout.Node
	if branch, ok := s.removedBranch(top); ok {
		h := layout.Fixed(1)
		if g {
			h = layout.ControlSize()
		}
		hint = branch + " has what was committed there."
		actions = []layout.Node{layout.Button{NodeBase: layout.NodeBase{ID: v.id(removedReviewPrefix) + top, H: h, PadLeft: 1, PadRight: 1}, Label: "Review Branch", Default: true}}
	}
	heading := layout.TextStyle{Role: layout.TextTitle}
	narrow := []layout.Node{layout.Label{Text: title, Style: heading, Wrap: true}}
	if hint != "" {
		narrow = append(narrow, layout.Label{Text: hint, Style: layout.TextStyle{Role: layout.TextMeta}, Wrap: true}, layout.Row{Children: actions})
	}
	return layout.Fit{
		Preferred: emptyState(title, hint, false, actions...),
		Measure:   layout.Col{Children: []layout.Node{layout.Label{Text: title, Style: heading}, layout.Label{Text: hint}}},
		Fallback:  inset(layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Children: narrow}),
	}
}

// removedLines is what an agent's card says of a removed worktree.
func (s *State) removedLines(top string) []layout.Node {
	out := []layout.Node{layout.Label{Text: removedTitle(top), Style: layout.TextStyle{Color: layout.ColorWarning}, Wrap: true}}
	if branch, ok := s.removedBranch(top); ok {
		out = append(out, linkRow(removedReviewPrefix+top, "Review Branch", "Review what "+branch+" has"))
	}
	return out
}

func (s *State) removedClick(target string, fx flatte.Effects[State]) bool {
	_, top, ok := strings.Cut(target, removedReviewPrefix) // a split pane's ID comes before
	if ok {
		s.reviewRemoved(top, fx)
	}
	return ok
}

func (s *State) reviewRemoved(top string, fx flatte.Effects[State]) {
	if branch, ok := s.removedBranch(top); ok {
		s.focus.Select(int(PaneEditor))
		s.reviewRef(refsLocal+branch, fx)
	}
}

// removedKey is Review Branch by ↩ on a page of a removed worktree.
func (s *State) removedKey(top string, k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	if k.Key != flatte.KeyEnter || k.Mod != 0 {
		return false
	}
	s.reviewRemoved(top, fx)
	return true
}
