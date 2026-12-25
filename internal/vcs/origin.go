package vcs

import (
	"context"
	"path/filepath"
	"strings"
)

// Origin is the repository a folder belongs to: its name, the working
// tree's top, and, in a linked worktree, the branch that tells it from the
// repository's main one.
type Origin struct {
	Repo, Top, Branch string
	Linked            bool
}

// OriginOf is dir's Origin. ErrNoRepo outside a repository.
func OriginOf(ctx context.Context, dir string) (Origin, error) {
	w, err := workTreeOf(ctx, dir)
	if err != nil {
		return Origin{}, err
	}
	o := Origin{Top: w.top, Repo: filepath.Base(w.top)}
	gitDir, common := filepath.Clean(w.gitDir), filepath.Clean(commonDir(w.gitDir))
	if gitDir == common {
		return o, nil
	}
	o.Linked = true
	if o.Repo = strings.TrimSuffix(filepath.Base(common), ".git"); o.Repo == "" {
		o.Repo = filepath.Base(filepath.Dir(common))
	}
	if b, err := currentBranch(ctx, dir); err == nil {
		o.Branch = b
	} else {
		o.Branch, _ = git(ctx, dir, "rev-parse", "--short", "HEAD")
	}
	return o, nil
}

// Find lists top's files (absolute paths) whose path ends in suffix, at a
// folder boundary: tracked ones and new ones that are not ignored.
func Find(ctx context.Context, top, suffix string) []string {
	glob := strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(suffix)
	out, err := gitRaw(ctx, top, "ls-files", "-z", "-c", "-o", "--exclude-standard", "--", ":(glob)**/"+glob)
	if err != nil {
		return nil
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" {
			files = append(files, filepath.Join(top, filepath.FromSlash(f)))
		}
	}
	return files
}
