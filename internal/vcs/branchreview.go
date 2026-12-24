package vcs

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/penne/internal/workspace"
)

// maxRangeCommits is how many of a branch's commits are read; Total counts
// the rest.
const maxRangeCommits = 500

var (
	// ErrNoTrunk: there is no main branch to compare a branch with.
	ErrNoTrunk = errors.New("no main branch to compare with")
	// ErrUnrelated: two branches have no commit in common.
	ErrUnrelated = errors.New("no commit in common")
)

// BranchRange is what a branch has that its base does not.
type BranchRange struct {
	Top     string
	Ref     string // the branch, as a full ref
	Tip     string // the commit it is at
	Base    string // the ref compared with
	BaseTip string
	Fork    string // where the branch left the base: what its files are compared with
	Current bool   // it is checked out at Top
	Dirty   int    // Current: how many files have uncommitted changes, untracked ones too
	// Files differ between Fork and Tip, or (work) the working tree.
	Files   []Change
	Commits []RangeCommit // newest first, the first maxRangeCommits
	Total   int           // how many there are
}

// RangeCommit is a commit of a branch: its whole message, and the files it
// changed (none for a merge: what it brought is not its own).
type RangeCommit struct {
	CommitInfo
	Body  string // the message after its first line
	Merge bool
	Files []string // slash-separated, from the repository's top
}

// CompareBranch reads what ref (a full ref) has since it left base (""
// the repository's main branch), in dir's repository. With work, and ref
// checked out there, the files are the working tree's: what is not committed
// counts too.
func CompareBranch(ctx context.Context, dir, ref, base string, work bool) (BranchRange, error) {
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return BranchRange{}, ErrNoRepo
	}
	r := BranchRange{Top: top, Ref: ref, Base: base}
	if r.Tip, err = commitAt(ctx, top, ref); err != nil {
		return r, err
	}
	if base == "" {
		if r.Base, err = defaultBase(ctx, top, ref); err != nil {
			return r, err
		}
	}
	if r.BaseTip, err = commitAt(ctx, top, r.Base); err != nil {
		return r, err
	}
	if r.Fork, err = git(ctx, top, "merge-base", r.BaseTip, r.Tip); err != nil || r.Fork == "" {
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
		return r, ErrUnrelated
	}
	head, _ := git(ctx, top, "symbolic-ref", "--quiet", "HEAD")
	if r.Current = head == ref; r.Current {
		uncommitted, err := FilesFrom(ctx, top, "HEAD")
		if err != nil {
			return r, err
		}
		r.Dirty = len(uncommitted)
	}
	if work && r.Current {
		cs, err := listChanges(ctx, top, ChangeSet{Top: top, Base: r.Fork})
		if err != nil {
			return r, err
		}
		r.Files = cs.Files
	} else if r.Files, err = diffFiles(ctx, top, r.Fork, r.Tip); err != nil {
		return r, err
	}
	r.Commits, r.Total, err = rangeCommits(ctx, top, r.Tip, r.BaseTip)
	return r, err
}

// commitAt is the commit ref names.
func commitAt(ctx context.Context, top, ref string) (string, error) {
	hash, err := git(ctx, top, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("there is no branch %s", strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "refs/remotes/"))
	}
	return hash, nil
}

// defaultBase is the main branch as ref is compared with it: of its local
// ref and its remote's, the one that has the other's commits; never ref.
func defaultBase(ctx context.Context, top, ref string) (string, error) {
	state, err := ListBranches(ctx, top)
	if err != nil {
		return "", err
	}
	trunk := slices.DeleteFunc(state.Trunk, func(r string) bool { return r == ref })
	switch len(trunk) {
	case 0:
		return "", ErrNoTrunk
	case 1:
		return trunk[0], nil
	}
	here, err := commitAt(ctx, top, trunk[0])
	if err != nil {
		return "", err
	}
	there, err := commitAt(ctx, top, trunk[1])
	if err != nil {
		return "", err
	}
	if here != there {
		if _, err := git(ctx, top, "merge-base", "--is-ancestor", here, there); err == nil {
			return trunk[1], nil // the local one is behind
		}
	}
	return trunk[0], ctx.Err()
}

// rangeCommits are the commits of tip that base lacks, and how many there
// are.
func rangeCommits(ctx context.Context, top, tip, base string) ([]RangeCommit, int, error) {
	total, err := CommitsBetween(ctx, top, base, tip)
	if err != nil {
		return nil, 0, err
	}
	log := func(args ...string) ([]string, error) {
		out, err := gitRaw(ctx, top, slices.Concat([]string{"log", "-z", "--no-show-signature", "--no-renames", "--max-count=" + strconv.Itoa(maxRangeCommits)}, args, []string{tip, "^" + base, "--"})...)
		return fields(out), err
	}
	records, err := log("--no-patch", "--format=%H%x1f%P%x1f%ae%x1f%at%x1f%an%x1f%B")
	if err != nil {
		return nil, 0, err
	}
	var commits []RangeCommit
	for _, rec := range records {
		parts := strings.SplitN(rec, "\x1f", 6) // the message last: it may hold anything
		if len(parts) != 6 || !fullHash(parts[0]) {
			return nil, 0, errors.New("git log: a commit that cannot be read")
		}
		c := RangeCommit{CommitInfo: CommitInfo{Hash: parts[0], Email: parts[2], Author: parts[4]}, Merge: strings.Contains(parts[1], " ")}
		if n, err := strconv.ParseInt(parts[3], 10, 64); err == nil {
			c.When = time.Unix(n, 0)
		}
		c.Summary, c.Body, _ = strings.Cut(strings.TrimSpace(parts[5]), "\n")
		c.Summary, c.Body = strings.TrimSpace(c.Summary), strings.TrimSpace(c.Body)
		commits = append(commits, c)
	}
	names, err := log("--name-only", "--format=%H")
	if err != nil {
		return nil, 0, err
	}
	at := -1
	for _, name := range names {
		name = strings.TrimPrefix(name, "\n") // between a commit's line and its files
		if at+1 < len(commits) && name == commits[at+1].Hash {
			at++
		} else if at >= 0 && name != "" {
			commits[at].Files = append(commits[at].Files, name)
		}
	}
	return commits, total, nil
}

// MergeOutcome is what merging would do.
type MergeOutcome uint8

const (
	MergeUnknown MergeOutcome = iota // git could not tell
	MergeClean
	MergeConflicts
)

// BaseStanding is how a branch stands against its base.
type BaseStanding struct {
	Behind    int // commits of the base the branch lacks
	Merge     MergeOutcome
	Conflicts []string // the files that would conflict
}

// StandingOf is how the commit tip stands against base, both commits of the
// repository at top. The merge is tried in objects kept apart and thrown
// away: the repository is not written to.
func StandingOf(ctx context.Context, top, tip, base string) (BaseStanding, error) {
	var st BaseStanding
	var err error
	if st.Behind, err = CommitsBetween(ctx, top, tip, base); err != nil {
		return st, err
	}
	if st.Behind == 0 {
		st.Merge = MergeClean
		return st, nil
	}
	objects, err := git(ctx, top, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return st, ctx.Err() // an older git: unknown
	}
	scratch, err := os.MkdirTemp("", "penne-merge-")
	if err != nil {
		return st, err
	}
	defer os.RemoveAll(scratch)
	cmd := exec.CommandContext(ctx, "git", slices.Concat(Quiet, []string{"--no-optional-locks", "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", base, tip})...)
	cmd.Dir = top
	cmd.Env = append(branchEnv(), "GIT_OBJECT_DIRECTORY="+scratch, "GIT_ALTERNATE_OBJECT_DIRECTORIES="+alternates(objects))
	out, err := cmd.Output()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return st, ctx.Err()
	case err == nil:
		st.Merge = MergeClean
	case errors.As(err, &exit) && exit.ExitCode() == 1: // any other: git before 2.38, or it failed
		if names := fields(out); len(names) > 1 { // after the tree's name
			st.Merge, st.Conflicts = MergeConflicts, slices.Compact(slices.Sorted(slices.Values(names[1:])))
		}
	}
	return st, nil
}

// alternates is objects, and those the user's environment names, as git
// reads a list of folders.
func alternates(objects string) string {
	if strings.ContainsAny(objects, `"`+string(filepath.ListSeparator)) {
		objects = strconv.Quote(objects)
	}
	if more := os.Getenv("GIT_ALTERNATE_OBJECT_DIRECTORIES"); more != "" {
		objects += string(filepath.ListSeparator) + more
	}
	return objects
}

// Blobs reads files as they are in commits, one after another through one
// git process, which starts with the first: Show starts several for each.
type Blobs struct {
	ctx context.Context
	top string
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
	err error // the process is of no more use
}

// NewBlobs reads from the repository at top until ctx ends. Close it.
func NewBlobs(ctx context.Context, top string) *Blobs { return &Blobs{ctx: ctx, top: top} }

func (b *Blobs) start() error {
	cmd := exec.CommandContext(b.ctx, "git", slices.Concat(Quiet, []string{"--no-optional-locks", "cat-file", "--batch"})...)
	cmd.Dir, cmd.Env = b.top, branchEnv()
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	b.cmd, b.in, b.out = cmd, in, bufio.NewReaderSize(out, 64*1024)
	return nil
}

// Show is the file at path (from the top) in the commit rev, as Show reads
// it. One that is no file there (a submodule) is an error.
func (b *Blobs) Show(rev, path string) (Base, error) {
	if strings.ContainsAny(path, "\n") { // it would be two requests
		return Show(b.ctx, filepath.Join(b.top, filepath.FromSlash(path)), rev)
	}
	if b.cmd == nil && b.err == nil {
		b.err = b.start()
	}
	if b.err != nil {
		return Base{}, b.err
	}
	data, ok, err := b.read(rev + ":" + path)
	if err != nil {
		b.err = err
		if b.ctx.Err() != nil {
			b.err = b.ctx.Err()
		}
		return Base{}, b.err
	}
	if !ok {
		if _, err := ModeAt(b.ctx, filepath.Join(b.top, filepath.FromSlash(path)), rev); err != nil {
			return Base{}, err
		}
		return Base{New: true, Rev: rev}, nil
	}
	f, err := workspace.Parse(filepath.Base(path), data)
	if err != nil {
		return Base{}, err
	}
	return Base{Lines: f.Lines, Rev: rev, Endings: f.Endings}, nil
}

func (b *Blobs) read(object string) (data []byte, ok bool, err error) {
	if _, err := io.WriteString(b.in, object+"\n"); err != nil {
		return nil, false, err
	}
	head, err := b.out.ReadString('\n')
	if err != nil {
		return nil, false, err
	}
	head = strings.TrimSuffix(head, "\n")
	if head == object+" missing" || strings.HasSuffix(head, " submodule") {
		return nil, false, nil
	}
	parts := strings.Fields(head) // hash, type, size
	if len(parts) != 3 {
		return nil, false, fmt.Errorf("git cat-file: %s", head)
	}
	size, err := strconv.Atoi(parts[2])
	if err != nil {
		return nil, false, fmt.Errorf("git cat-file: %s", head)
	}
	data = make([]byte, size+1) // and a line break after it
	if _, err := io.ReadFull(b.out, data); err != nil {
		return nil, false, err
	}
	return bytes.Clone(data[:size]), parts[1] == "blob", nil
}

// Close ends the process.
func (b *Blobs) Close() {
	if b.cmd == nil {
		return
	}
	_ = b.in.Close()
	_, _ = io.Copy(io.Discard, b.out)
	_ = b.cmd.Wait()
}
