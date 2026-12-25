package app

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/restore"
)

// A review is a list of changes the user works through: each change can be
// accepted, what is left is counted, Next Unreviewed Change steps through
// it, and comments are written on it. Whose changes it is of decides what is
// compared (changeList.reviewRev), what its brief says (briefNode) and what
// everything the user did in it is kept under (reviewID); the rest of a
// review asks only for those. A list that is no review has no ID.

// reviewID names the review cl is, for its accepted marks (acceptedKey),
// its comments and the drafts among them, and in the diffs opened from it
// (diffView.review): an agent session's is the session's ID, a branch's
// restore.BranchReviewID ("": cl is a plain list).
func (cl *changeList) reviewID() string {
	if cl.branch != nil {
		return cl.branch.id
	}
	return cl.agent
}

func (cl *changeList) isReview() bool { return cl.reviewID() != "" }

// onlyReview is a list of the file at path alone in review id, for a walk
// whose page is closed.
func onlyReview(id, path string) *changeList {
	cl := &changeList{rows: []changeRow{{path: path}}}
	if restore.IsBranchReview(id) {
		cl.branch = &branchReview{id: id}
	} else {
		cl.agent = id
	}
	cl.arrange()
	return cl
}

// ofBranch reports a diff in a branch's review: it is marked and commented
// on, and nothing is taken out of the working tree.
func (dv *diffView) ofBranch() bool { return restore.IsBranchReview(dv.review) }

// branchRev is the revision of a diff in the branch review id: from the
// commit fork to the commit tip, or ("") to the working copy.
func branchRev(id, fork, tip string) string {
	if tip == "" {
		return id + "\x00" + fork
	}
	return id + "\x00" + fork + ".." + tip
}

// branchRevOf is a branchRev's review, and its revisions as git has them
// (of any other revision too: a namedRev's without the names).
func branchRevOf(rev string) (id, revs string, ok bool) {
	_, _, rev = namesOf(rev)
	if !restore.IsBranchReview(rev) {
		return "", rev, false
	}
	id, revs, ok = strings.Cut(rev, "\x00")
	return id, revs, ok
}

// markKeys names the changes of ops for a review at rev, in order: by
// hunkKeys where the base stays, else by movedKeys.
func markKeys(rev string) func(base, work []string, ops []diff.Op) []string {
	if restore.IsBranchReview(rev) {
		return movedKeys
	}
	return hunkKeys
}

// markContext is how many lines of the base on each side are part of a
// change's movedKeys.
const markContext = 3

// movedKeys are the changes of ops as hunkKeys names them, but for a base
// that moves (a branch rebased, or its base merged in): by what each
// removes and adds and the base's lines around it, wherever those are now.
// Where the same lines are in the base more than once, which of them it is
// matters, and its line counts too: a change is never taken for its twin.
func movedKeys(base, work []string, ops []diff.Op) []string {
	hs := hunksOf(ops)
	keys := make([]string, len(hs))
	if len(hs) == 0 {
		return keys
	}
	at := map[string][]int{} // where each line is in the base
	for i, l := range base {
		at[l] = append(at[l], i)
	}
	for i, h := range hs {
		as, bs := opLines(ops[h.from:h.to])
		line := ops[h.from].A0
		from, to := max(line-markContext, 0), min(line+len(as)+markContext, len(base))
		around := base[from:to]
		sum := sha256.New()
		// Reaching the file's start or end is part of what is around it.
		fmt.Fprintf(sum, "%d %d %d %t %t\n", line-from, len(as), len(bs), line < markContext, line+len(as)+markContext > len(base))
		for _, l := range around {
			fmt.Fprintf(sum, " %s\n", l)
		}
		for _, j := range bs {
			fmt.Fprintf(sum, "+%s\n", work[j])
		}
		if hasTwin(base, around, from, at) {
			fmt.Fprintf(sum, "@%d\n", line)
		}
		keys[i] = hex.EncodeToString(sum.Sum(nil)[:16])
	}
	return keys
}

// hasTwin reports lines, base's at from, standing in base elsewhere too; at
// is where each line of base is.
func hasTwin(base, lines []string, from int, at map[string][]int) bool {
	if len(lines) == 0 {
		return false
	}
	rare := 0 // the line there is least of
	for i, l := range lines {
		if len(at[l]) < len(at[lines[rare]]) {
			rare = i
		}
	}
	for _, i := range at[lines[rare]] {
		if i -= rare; i != from && i >= 0 && i+len(lines) <= len(base) && slices.Equal(base[i:i+len(lines)], lines) {
			return true
		}
	}
	return false
}
