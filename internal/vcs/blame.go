package vcs

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// CommitInfo is a commit as blame and history name it.
type CommitInfo struct {
	Hash    string
	Author  string
	Email   string
	When    time.Time
	Summary string // the message's first line
	// Lines is, in a history of some lines, where those were before the
	// commit and in it (zero: not known).
	Lines [2]LineSpan
}

// LineSpan is N lines from From on (1-based).
type LineSpan struct{ From, N int }

// Uncommitted reports the working copy's own lines: no commit has them.
func (c CommitInfo) Uncommitted() bool { return strings.Trim(c.Hash, "0") == "" }

// Short is the commit's abbreviated hash.
func (c CommitInfo) Short() string {
	if len(c.Hash) > 7 {
		return c.Hash[:7]
	}
	return c.Hash
}

// Blame is who last changed each line of a text: Lines[i] indexes
// Commits for line i.
type Blame struct {
	Commits []CommitInfo
	Lines   []int
}

// BlameText blames text as the content of file (an absolute path): lines
// the repository has are its commits', the rest are Uncommitted. A file
// git does not track, or one on a branch with no commit yet, is all
// uncommitted.
func BlameText(ctx context.Context, file string, text []byte) (Blame, error) {
	dir, name := filepath.Split(file)
	dir, prefix, err := showPrefix(ctx, dir)
	if err != nil {
		return Blame{}, ErrNoRepo
	}
	rel := filepath.ToSlash(filepath.Join(prefix, name))
	top, err := branchTop(ctx, dir)
	if err != nil {
		return Blame{}, err
	}
	out, err := runBranchGitIn(ctx, readTimeout, top, text, "--literal-pathspecs", "blame", "--porcelain", "--contents", "-", "--", rel)
	if err != nil {
		if strings.Contains(err.Error(), "no such path") || strings.Contains(err.Error(), "does not have any commits") {
			return uncommitted(text), nil
		}
		if _, headErr := headCommit(ctx, top); headErr != nil {
			return uncommitted(text), nil //nolint:nilerr // no commit yet: every line is the working copy's
		}
		return Blame{}, err
	}
	return parseBlame(out)
}

// uncommitted is the blame of a text no commit has.
func uncommitted(text []byte) Blame {
	n := bytes.Count(text, []byte{'\n'})
	if len(text) > 0 && text[len(text)-1] != '\n' {
		n++
	}
	b := Blame{Commits: []CommitInfo{{Hash: strings.Repeat("0", 40)}}, Lines: make([]int, n)}
	return b
}

// parseBlame reads `git blame --porcelain`.
func parseBlame(out []byte) (Blame, error) {
	var b Blame
	index := map[string]int{}
	cur := -1
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "\t") { // the line's text ends its entry
			if cur < 0 {
				return Blame{}, fmt.Errorf("git blame: a line before its commit")
			}
			b.Lines = append(b.Lines, cur)
			continue
		}
		key, value, _ := strings.Cut(line, " ")
		if len(key) == 40 && isHex(key) {
			i, ok := index[key]
			if !ok {
				i = len(b.Commits)
				index[key] = i
				b.Commits = append(b.Commits, CommitInfo{Hash: key})
			}
			cur = i
			continue
		}
		if cur < 0 {
			continue
		}
		c := &b.Commits[cur]
		switch key {
		case "author":
			c.Author = value
		case "author-mail":
			c.Email = strings.Trim(value, "<>")
		case "author-time":
			if n, err := strconv.ParseInt(value, 10, 64); err == nil {
				c.When = time.Unix(n, 0)
			}
		case "summary":
			c.Summary = value
		}
	}
	return b, sc.Err()
}

func isHex(s string) bool {
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Message is a commit's whole message.
func Message(ctx context.Context, dir, hash string) (string, error) {
	if !isHex(hash) {
		return "", fmt.Errorf("invalid commit %q", hash)
	}
	top, err := branchTop(ctx, dir)
	if err != nil {
		return "", err
	}
	out, err := branchGit(ctx, top, "show", "-s", "--format=%B", hash)
	return strings.TrimSpace(string(out)), err
}

// History is the commits that changed file (an absolute path), newest
// first, following it across renames; with to > 0, only those that
// changed its lines from..to (1-based, inclusive) that HEAD has.
func History(ctx context.Context, file string, from, to, limit int) ([]CommitInfo, error) {
	dir, name := filepath.Split(file)
	dir, prefix, err := showPrefix(ctx, dir)
	if err != nil {
		return nil, ErrNoRepo
	}
	rel := filepath.ToSlash(filepath.Join(prefix, name))
	top, err := branchTop(ctx, dir)
	if err != nil {
		return nil, err
	}
	if _, err := headCommit(ctx, top); err != nil {
		return nil, nil //nolint:nilerr // no commits yet: no history
	}
	if to > 0 {
		// Lines HEAD's file lacks (a file never committed, lines added
		// past its end) have no history; git would refuse the range.
		if base, err := Show(ctx, file, "HEAD"); err == nil {
			n := len(base.Lines)
			if n == 1 && base.Lines[0] == "" && !base.FinalNewline {
				n = 0
			}
			if base.New || from > n {
				return nil, nil
			}
			to = min(to, n)
		}
	}
	args := []string{"log", "--no-color", "--no-ext-diff", "--format=%x1e%H%x1f%an%x1f%ae%x1f%at%x1f%s", fmt.Sprintf("-n%d", limit)}
	if to > 0 { // its patches say where the lines were
		args = append(args, fmt.Sprintf("-L%d,%d:%s", from, to, rel))
	} else {
		args = append(args, "--follow", "--", rel)
	}
	out, err := branchGit(ctx, top, args...)
	if err != nil {
		return nil, err
	}
	var commits []CommitInfo
	for rec := range strings.SplitSeq("\n"+string(out), "\n\x1e") { // a patch's own lines have a sign before them
		head, patch, _ := strings.Cut(rec, "\n")
		parts := strings.Split(head, "\x1f")
		if len(parts) != 5 {
			continue
		}
		c := CommitInfo{Hash: parts[0], Author: parts[1], Email: parts[2], Summary: parts[4], Lines: hunkSpans(patch)}
		if n, err := strconv.ParseInt(parts[3], 10, 64); err == nil {
			c.When = time.Unix(n, 0)
		}
		commits = append(commits, c)
	}
	return commits, nil
}

// hunkSpans are the lines patch's first hunk is about, on each side.
func hunkSpans(patch string) (at [2]LineSpan) {
	for line := range strings.Lines(patch) {
		if !strings.HasPrefix(line, "@@ -") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 3 {
			return at
		}
		for i := range at {
			from, n, counted := strings.Cut(f[i+1][1:], ",")
			at[i].From, _ = strconv.Atoi(from)
			at[i].N = 1
			if counted {
				at[i].N, _ = strconv.Atoi(n)
			}
		}
		return at
	}
	return at
}
