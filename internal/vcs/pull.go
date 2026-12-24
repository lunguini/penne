package vcs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

var (
	// ErrNoGH: the GitHub CLI is not installed.
	ErrNoGH = errors.New("the GitHub CLI (gh) is not installed")
	// ErrSignedOut: gh has no login for the repository's host.
	ErrSignedOut = errors.New("gh is not signed in: run gh auth login")
	// ErrNoPull: the branch has no pull request.
	ErrNoPull = errors.New("no pull request for this branch")
)

// pullTimeout is how long GitHub may take to answer.
const pullTimeout = 30 * time.Second

// PullInfo is a branch's pull request on GitHub.
type PullInfo struct {
	Number   int
	Title    string
	Body     string
	URL      string
	Author   string
	State    string // "OPEN", "CLOSED" or "MERGED"
	Draft    bool
	Base     string // the branch it is to be merged into
	Head     string // the commit it is at
	Comments int    // in its conversation
	Reviews  int    // submitted
	Checks   []PullCheck
}

// PullCheck is one of its checks.
type PullCheck struct {
	Name    string
	Outcome CheckOutcome
}

// CheckOutcome is how a check went.
type CheckOutcome uint8

const (
	CheckPending CheckOutcome = iota // not done, or not said
	CheckPassed
	CheckFailed
	CheckSkipped
)

// PullRequest asks GitHub, through the gh the user has, about branch's pull
// request (its name there) in dir's repository. It is the only thing here
// that reaches the network without git: call it when the user asks.
func PullRequest(ctx context.Context, dir, branch string) (PullInfo, error) {
	gh, err := exec.LookPath("gh")
	if err != nil {
		return PullInfo{}, ErrNoGH
	}
	if branch == "" || strings.HasPrefix(branch, "-") {
		return PullInfo{}, fmt.Errorf("invalid branch %q", branch)
	}
	ctx, cancel := context.WithTimeout(ctx, pullTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, gh, "pr", "view", branch, "--json",
		"number,title,body,url,author,state,isDraft,baseRefName,headRefOid,comments,reviews,statusCheckRollup")
	cmd.Dir = dir
	cmd.Env = append(branchEnv(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return PullInfo{}, pullError(ctx, err, stderr.String())
	}
	return parsePull(out)
}

func pullError(ctx context.Context, err error, said string) error {
	said = strings.TrimSpace(said)
	var exit *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return errors.New("GitHub did not answer")
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &exit) && exit.ExitCode() == 4, strings.Contains(said, "gh auth login"):
		return ErrSignedOut
	case strings.Contains(said, "no pull requests found"):
		return ErrNoPull
	case said != "":
		first, _, _ := strings.Cut(said, "\n")
		return errors.New(first)
	}
	return fmt.Errorf("gh: %w", err)
}

func parsePull(out []byte) (PullInfo, error) {
	var got struct {
		Number            int
		Title             string
		Body              string
		URL               string
		State             string
		IsDraft           bool
		BaseRefName       string
		HeadRefOid        string
		Author            struct{ Login string }
		Comments          []json.RawMessage
		Reviews           []json.RawMessage
		StatusCheckRollup []struct {
			Name       string // a check run
			Status     string
			Conclusion string
			Context    string // a commit status
			State      string
		}
	}
	if err := json.Unmarshal(out, &got); err != nil {
		return PullInfo{}, fmt.Errorf("gh: %w", err)
	}
	p := PullInfo{Number: got.Number, Title: got.Title, Body: got.Body, URL: got.URL, Author: got.Author.Login, State: got.State,
		Draft: got.IsDraft, Base: got.BaseRefName, Head: got.HeadRefOid, Comments: len(got.Comments), Reviews: len(got.Reviews)}
	for _, c := range got.StatusCheckRollup {
		check := PullCheck{Name: c.Name}
		if c.Name == "" {
			check.Name = c.Context
		}
		said := c.Conclusion
		if said == "" {
			said = c.State
		}
		switch said {
		case "SUCCESS":
			check.Outcome = CheckPassed
		case "FAILURE", "ERROR", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE":
			check.Outcome = CheckFailed
		case "SKIPPED", "NEUTRAL", "STALE":
			check.Outcome = CheckSkipped
		}
		p.Checks = append(p.Checks, check)
	}
	return p, nil
}
