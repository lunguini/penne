package workspace

import (
	"context"
	"errors"
	"io/fs"
	"maps"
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
	rootStamp FileStamp
}

type dirSnapshotEntry struct {
	path   string
	dir    FileStamp
	ignore FileStamp
}

// FileStamp is what a stat says of a path: two stamps that differ mean it
// changed. Err is a failed stat other than "not there".
type FileStamp struct {
	Exists  bool
	Dir     bool
	ModTime int64
	Size    int64
	Err     string
}

// File reports a stamp of something there that is not a directory.
func (f FileStamp) File() bool { return f.Exists && !f.Dir && f.Err == "" }

// WatchFiles stats files, by the caller's key for each (its absolute path
// the value), and reports the keys whose stamp differs from prev's, or that
// prev has and files lost, sorted, with the new stamps. It is cancellable
// between files.
func WatchFiles(ctx context.Context, files map[string]string, prev map[string]FileStamp) (changed []string, now map[string]FileStamp, err error) {
	return WatchFilesBy(ctx, StatFile, nil, files, prev)
}

// WatchFilesBy is WatchFiles with stat for the stamps (one kept by several
// looks at once is taken once), leaving alone the files rest reports (nil:
// none): one prev has keeps its stamp. While nothing changed, now is prev.
func WatchFilesBy(ctx context.Context, stat func(path string) FileStamp, rest func(path string) bool, files map[string]string, prev map[string]FileStamp) (changed []string, now map[string]FileStamp, err error) {
	known := 0
	for key, path := range files {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		old, ok := prev[key]
		if ok {
			known++
			if rest != nil && rest(path) {
				continue
			}
		}
		if stamp := stat(path); !ok || old != stamp {
			if changed == nil {
				now = maps.Clone(prev)
				if now == nil {
					now = make(map[string]FileStamp, len(files))
				}
			}
			now[key] = stamp
			changed = append(changed, key)
		}
	}
	if known < len(prev) {
		if changed == nil {
			now = maps.Clone(prev)
		}
		for key := range prev {
			if _, ok := files[key]; !ok {
				delete(now, key)
				changed = append(changed, key)
			}
		}
	}
	if changed == nil {
		return nil, prev, nil
	}
	slices.Sort(changed)
	return changed, now, nil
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
	return watchSnapshot(ctx, root, dirs, prev, StatFile)
}

func watchSnapshot(ctx context.Context, root string, dirs []string, prev DirSnapshot, stat func(string) FileStamp) (DirSnapshot, error) {
	root = filepath.Clean(root)
	snapshot := DirSnapshot{entries: make([]dirSnapshotEntry, 0, len(dirs)+1), root: root}
	seen := make(map[string]bool, len(dirs)+1)
	add := func(dir string) {
		entry := dirSnapshotEntry{path: dir, dir: stat(dir)}
		old := dirSnapshotEntry{}
		if i := len(snapshot.entries); i < len(prev.entries) && prev.entries[i].path == dir {
			old = prev.entries[i]
		}
		if old.path != dir || old.dir != entry.dir || old.ignore != (FileStamp{}) {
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
		case !ok && max(entry.dir.ModTime, entry.ignore.ModTime) >= started.UnixNano():
			after.entries[i].dir.Err = "changed during the scan"
		}
	}
	return after
}

// WatchRootExists reports whether the root currently names a directory.
func WatchRootExists(snapshot DirSnapshot) bool {
	return snapshot.rootStamp.Err == "" && snapshot.rootStamp.Exists && snapshot.rootStamp.Dir
}

// WatchRootMissing distinguishes a missing root from one stat could not read.
func WatchRootMissing(snapshot DirSnapshot) bool {
	return snapshot.rootStamp.Err == "" && (!snapshot.rootStamp.Exists || !snapshot.rootStamp.Dir)
}

// StatFile is path's stamp now.
func StatFile(path string) FileStamp {
	info, err := os.Stat(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return FileStamp{Err: err.Error()}
		}
		return FileStamp{}
	}
	return StampOf(info)
}

// StampOf is the stamp of what info describes (a stat of an open file).
func StampOf(info fs.FileInfo) FileStamp {
	return FileStamp{Exists: true, Dir: info.IsDir(), ModTime: info.ModTime().UnixNano(), Size: info.Size()}
}

func vcsDir(name string) bool { return name == ".git" || name == ".hg" || name == ".svn" }

func withinRoot(root, path string) bool {
	rel, ok := Within(root, path)
	if !ok {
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
