package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// DirSnapshot records the known directories and their .gitignore files.
type DirSnapshot struct {
	entries   []dirSnapshotEntry
	root      string
	rootStamp fileStamp
}

type dirSnapshotEntry struct {
	path   string
	dir    fileStamp
	ignore fileStamp
}

type fileStamp struct {
	exists  bool
	dir     bool
	modTime int64
	size    int64
	err     string
}

// WatchDirs lists the directories represented by tree, rooted at root.
// Pending and truncated portions stay unknown until a scan lists them.
func WatchDirs(root string, tree Entry) []string {
	root = filepath.Clean(root)
	dirs := []string{root}
	var walk func([]Entry)
	walk = func(entries []Entry) {
		for _, e := range entries {
			if !e.Dir || vcsDir(e.Name) {
				continue
			}
			path := e.Path
			if !filepath.IsAbs(path) {
				path = filepath.Join(root, filepath.FromSlash(path))
			}
			path = filepath.Clean(path)
			if !withinRoot(root, path) {
				continue
			}
			dirs = append(dirs, path)
			walk(e.Children)
		}
	}
	walk(tree.Children)
	sort.Strings(dirs[1:])
	return dirs
}

// WatchSnapshot stats dirs and the .gitignore files in them. It does no
// directory reads, so each check is bounded by the current tree and
// cancellable. A directory unchanged since prev that had no .gitignore then
// has none now.
func WatchSnapshot(ctx context.Context, root string, dirs []string, prev DirSnapshot) (DirSnapshot, error) {
	return watchSnapshot(ctx, root, dirs, prev, statStamp)
}

func watchSnapshot(ctx context.Context, root string, dirs []string, prev DirSnapshot, stat func(string) fileStamp) (DirSnapshot, error) {
	root = filepath.Clean(root)
	snapshot := DirSnapshot{entries: make([]dirSnapshotEntry, 0, len(dirs)+1), root: root}
	seen := make(map[string]bool, len(dirs)+1)
	add := func(dir string) {
		entry := dirSnapshotEntry{path: dir, dir: stat(dir)}
		old := dirSnapshotEntry{}
		if i := len(snapshot.entries); i < len(prev.entries) && prev.entries[i].path == dir {
			old = prev.entries[i]
		}
		if old.path != dir || old.dir != entry.dir || old.ignore != (fileStamp{}) {
			entry.ignore = stat(filepath.Join(dir, ".gitignore"))
		}
		if dir == root {
			snapshot.rootStamp = entry.dir
		}
		snapshot.entries = append(snapshot.entries, entry)
		seen[dir] = true
	}
	for i, dir := range append([]string{root}, dirs...) {
		if err := ctx.Err(); err != nil {
			return DirSnapshot{}, err
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, filepath.FromSlash(dir))
		}
		dir = filepath.Clean(dir)
		if !seen[dir] && (i == 0 || withinRoot(root, dir)) {
			add(dir)
		}
	}
	if err := ctx.Err(); err != nil {
		return DirSnapshot{}, err
	}
	return snapshot, nil
}

// WatchChanged reports a directory or .gitignore addition, removal, or edit.
func WatchChanged(a, b DirSnapshot) bool {
	return a.root != b.root || !slices.Equal(a.entries, b.entries)
}

// WatchAfterScan is after, taken when a scan begun at started was over, with
// what changed while it ran still to be noticed: directories also in before
// (taken first) keep how they were, others changed since count as changed.
func WatchAfterScan(before, after DirSnapshot, started time.Time) DirSnapshot {
	previous := make(map[string]dirSnapshotEntry, len(before.entries))
	for _, entry := range before.entries {
		previous[entry.path] = entry
	}
	for i, entry := range after.entries {
		old, ok := previous[entry.path]
		switch {
		case ok && old != entry:
			after.entries[i] = old
			if entry.path == after.root {
				after.rootStamp = old.dir
			}
		case !ok && max(entry.dir.modTime, entry.ignore.modTime) >= started.UnixNano():
			after.entries[i].dir.err = "changed during the scan"
		}
	}
	return after
}

// WatchRootExists reports whether the root currently names a directory.
func WatchRootExists(snapshot DirSnapshot) bool {
	return snapshot.rootStamp.err == "" && snapshot.rootStamp.exists && snapshot.rootStamp.dir
}

// WatchRootMissing distinguishes a missing root from one stat could not read.
func WatchRootMissing(snapshot DirSnapshot) bool {
	return snapshot.rootStamp.err == "" && (!snapshot.rootStamp.exists || !snapshot.rootStamp.dir)
}

func statStamp(path string) fileStamp {
	info, err := os.Stat(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fileStamp{err: err.Error()}
		}
		return fileStamp{}
	}
	return fileStamp{exists: true, dir: info.IsDir(), modTime: info.ModTime().UnixNano(), size: info.Size()}
}

func vcsDir(name string) bool { return name == ".git" || name == ".hg" || name == ".svn" }

func withinRoot(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	if rel == "." {
		return true
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if vcsDir(part) {
			return false
		}
	}
	return true
}
