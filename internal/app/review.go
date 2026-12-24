package app

// A review is a list of changes the user works through: each change can be
// accepted, what is left is counted, Next Unreviewed Change steps through
// it, and comments are written on it. Whose changes it is of decides what is
// compared (changeList.reviewRev), what its brief says (briefNode) and what
// everything the user did in it is kept under (reviewID); the rest of a
// review asks only for those. A list that is no review has no ID.

// reviewID names the review cl is, for its accepted marks (acceptedKey),
// its comments and the drafts among them, and in the diffs opened from it
// (diffView.review): an agent session's is the session's ID ("": cl is a
// plain list).
func (cl *changeList) reviewID() string { return cl.agent }

func (cl *changeList) isReview() bool { return cl.reviewID() != "" }
