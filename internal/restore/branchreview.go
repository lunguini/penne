package restore

import (
	"strings"
	"time"
)

// branchReviewPrefix starts the ID of a branch's review, where a session's
// has the session's ID (Workspace.Reviewed, Comment.Session).
const branchReviewPrefix = "branch:"

// BranchReviewID is the ID of the review of the branch called name.
func BranchReviewID(name string) string { return branchReviewPrefix + name }

// IsBranchReview reports the ID of a branch's review, not a session's.
func IsBranchReview(id string) bool { return strings.HasPrefix(id, branchReviewPrefix) }

// BranchReview is a branch the user reviewed.
type BranchReview struct {
	ID   string    `json:"id"`
	Ref  string    `json:"ref"`            // the full ref last reviewed: a local one, or its remote's
	Pull string    `json:"pull,omitempty"` // the pull request it is of, its number or URL ("": it is a branch)
	Base string    `json:"base,omitempty"` // the ref the user compared it with ("": the main branch)
	Tip  string    `json:"tip,omitempty"`  // the commit it was at when last looked at
	Last time.Time `json:"last,omitzero"`  // and when that was
	// Seen is what it changed then: by file (from the repository's top), the
	// beginnings of its changes' marks, one after another.
	Seen map[string]string `json:"seen,omitempty"`
}
