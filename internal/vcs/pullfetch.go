package vcs

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A pull request is reviewed from refs of Penne's own, refs/penne/pull/N/head
// and …/base: its head as the remote has it (GitHub keeps one for every pull
// request, a fork's or a deleted branch's too) and the branch it is for. No
// branch, remote branch, HEAD or file of the user's is touched, and only a
// remote the repository already has is asked.

const pullRefs = "refs/penne/pull/"

// PullRef is what the user calls a pull request.
type PullRef struct {
	Number int
	Repo   string // "host/owner/name", from its URL ("": this repository's)
	URL    string // "" when only the number was given
}

func (p PullRef) String() string {
	if p.URL != "" {
		return p.URL
	}
	return strconv.Itoa(p.Number)
}

// HeadRef and BaseRef are where its two sides are kept once fetched.
func (p PullRef) HeadRef() string { return pullRefs + strconv.Itoa(p.Number) + "/head" }
func (p PullRef) BaseRef() string { return pullRefs + strconv.Itoa(p.Number) + "/base" }

// IsPullRef reports a HeadRef or a BaseRef.
func IsPullRef(ref string) bool { return strings.HasPrefix(ref, pullRefs) }

// ParsePull reads a pull request's number (123, #123) or URL, of any of its
// pages.
func ParsePull(text string) (PullRef, bool) {
	text = strings.TrimSpace(text)
	number := func(s string) int {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 || n > 1e9 || strings.HasPrefix(s, "+") {
			return 0
		}
		return n
	}
	if n := number(strings.TrimPrefix(text, "#")); n > 0 {
		return PullRef{Number: n}, true
	}
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return PullRef{}, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 4 || parts[2] != "pull" || number(parts[3]) == 0 || parts[0] == "" || parts[1] == "" {
		return PullRef{}, false
	}
	return PullRef{Number: number(parts[3]), Repo: strings.ToLower(u.Hostname() + "/" + parts[0] + "/" + parts[1]),
		URL: "https://" + u.Host + "/" + strings.Join(parts[:4], "/")}, true
}

// repoOf is a remote's address as "host/owner/name" ("": it is not one of
// a host): https, ssh, or git@host:owner/name.
func repoOf(address string) string {
	address = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(address), "/"), ".git")
	host, path := "", ""
	if strings.Contains(address, "://") {
		u, err := url.Parse(address)
		if err != nil {
			return ""
		}
		host, path = u.Hostname(), u.Path
	} else if before, after, ok := strings.Cut(address, ":"); ok && !strings.Contains(before, "/") {
		host, path = before[strings.LastIndexByte(before, '@')+1:], after
	}
	if path = strings.Trim(path, "/"); host == "" || path == "" {
		return ""
	}
	if host = strings.ToLower(host); host == "ssh.github.com" {
		host = "github.com"
	}
	return host + "/" + strings.ToLower(path)
}

// pullRemote is the remote that has the pull requests of repo; of the
// repository a bare number is of ("") upstream's, as a fork's clone calls the
// repository it is a fork of, else origin's.
func pullRemote(ctx context.Context, top, repo string) (string, error) {
	out, err := git(ctx, top, "remote")
	remotes := strings.Fields(out)
	if err != nil {
		return "", err
	}
	if len(remotes) == 0 {
		return "", ErrNoRemote
	}
	if repo == "" {
		for _, name := range []string{"upstream", "origin"} {
			if slices.Contains(remotes, name) {
				return name, nil
			}
		}
		return remotes[0], nil
	}
	_, path, _ := strings.Cut(repo, "/")
	alike := []string{} // by owner and name: ssh may have another name for the host
	for _, name := range remotes {
		written, _ := git(ctx, top, "config", "--get", "remote."+name+".url")
		used, _ := git(ctx, top, "remote", "get-url", name) // as url.insteadOf has it
		for _, address := range []string{written, used} {
			got := repoOf(address)
			if got == repo {
				return name, nil
			}
			if _, p, _ := strings.Cut(got, "/"); p == path && !slices.Contains(alike, name) {
				alike = append(alike, name)
			}
		}
	}
	if len(alike) == 1 {
		return alike[0], nil
	}
	return "", fmt.Errorf("no remote here is %s: git remote add one first", path)
}

// FetchedPull is what FetchPull brought.
type FetchedPull struct {
	Remote string
	Base   string // BaseRef, or "" when the branch it is for is not known (info says nothing)
	// Gone: the branch it is for is not on the remote any more, and Base is
	// where that was.
	Gone bool
}

// FetchPull fetches p's head, and the branch it is for as info has it (zero:
// not known), into p's own refs. Merged, its base is where that branch was
// before: it has nothing its branch lacks now.
func FetchPull(ctx context.Context, dir string, p PullRef, info PullInfo) (FetchedPull, error) {
	var got FetchedPull
	top, err := branchTop(ctx, dir)
	if err != nil {
		return got, err
	}
	repo := p.Repo
	if named, ok := ParsePull(info.URL); ok && repo == "" {
		repo = named.Repo
	}
	if got.Remote, err = pullRemote(ctx, top, repo); err != nil {
		return got, err
	}
	fetch := func(specs ...string) error {
		// An empty refmap: the remote's branches here stay where they are.
		_, err := branchGitNetwork(ctx, top, slices.Concat([]string{"fetch", "--quiet", "--no-tags", "--no-prune", "--no-write-fetch-head",
			"--no-recurse-submodules", "--refmap=", "--", got.Remote}, specs)...)
		return err
	}
	head := "+refs/pull/" + strconv.Itoa(p.Number) + "/head:" + p.HeadRef()
	base := info.Base
	if strings.ContainsAny(base, ":*? \t\n") {
		base = ""
	}
	if base == "" {
		_, _ = branchGitWrite(ctx, top, "update-ref", "-d", p.BaseRef()) // an earlier one says nothing now
		return got, p.fetchError(got.Remote, fetch(head))
	}
	if err = fetch(head, "+refs/heads/"+base+":"+p.BaseRef()); err != nil && noSuchRef(err) {
		if err := fetch(head); err != nil {
			return got, p.fetchError(got.Remote, err)
		}
		if got.Gone = true; !fullHash(info.BaseTip) || fetch("+"+info.BaseTip+":"+p.BaseRef()) != nil {
			return got, fmt.Errorf("the branch it is for, %s, is not on %s any more", base, got.Remote)
		}
	} else if err != nil {
		return got, p.fetchError(got.Remote, err)
	}
	got.Base = p.BaseRef()
	if info.State == "MERGED" && fullHash(info.BaseTip) {
		if _, err := commitAt(ctx, top, info.BaseTip); err == nil {
			if _, err := branchGitWrite(ctx, top, "update-ref", p.BaseRef(), info.BaseTip); err != nil {
				return got, err
			}
		}
	}
	return got, ctx.Err()
}

func noSuchRef(err error) bool { return strings.Contains(err.Error(), "couldn't find remote ref") }

// secret is a name and password in an address.
var secret = regexp.MustCompile(`://[^/@\s]*@`)

func (p PullRef) fetchError(remote string, err error) error {
	switch {
	case err == nil, errors.Is(err, context.Canceled):
		return err
	case noSuchRef(err):
		return fmt.Errorf("%s has no pull request %d", remote, p.Number)
	}
	said, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	return fmt.Errorf("could not fetch from %s: %s", remote, secret.ReplaceAllString(strings.TrimPrefix(said, "fatal: "), "://"))
}

// DropPull forgets the refs FetchPull made for pull request number.
func DropPull(ctx context.Context, dir string, number int) error {
	top, err := branchTop(ctx, dir)
	if err != nil {
		return err
	}
	p := PullRef{Number: number}
	for _, ref := range []string{p.HeadRef(), p.BaseRef()} {
		if _, gone := branchGitWrite(ctx, top, "update-ref", "-d", ref); gone != nil {
			err = gone
		}
	}
	return err
}
