package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestWatchDirsUsesOnlyKnownDirectories(t *testing.T) {
	root := t.TempDir()
	tree := Entry{Children: []Entry{
		{Path: "known", Dir: true, Children: []Entry{{Path: "known/nested", Dir: true}}},
		{Path: "ignored", Dir: true, Pending: true},
		{Path: ".git", Dir: true, Children: []Entry{{Path: ".git/objects", Dir: true}}},
	}}
	got := WatchDirs(root, tree)
	want := []string{root, filepath.Join(root, "ignored"), filepath.Join(root, "known"), filepath.Join(root, "known/nested")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("WatchDirs = %v, want %v", got, want)
	}
}

func TestWatchDirsStaysWithinATruncatedScan(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "z"), 0o755); err != nil {
		t.Fatal(err)
	}
	tree, err := Scan(root, 2)
	if err != nil || !tree.Truncated {
		t.Fatalf("truncated=%v err=%v", tree.Truncated, err)
	}
	got := WatchDirs(root, tree.Root)
	want := []string{root, filepath.Join(root, "a"), filepath.Join(root, "a/deep")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("WatchDirs = %v, want %v", got, want)
	}
}

func TestWatchSnapshotDetectsDirectoryAndGitignoreChanges(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	dirs := []string{root, sub}
	before, err := WatchSnapshot(context.Background(), root, dirs, DirSnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "added.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := WatchSnapshot(context.Background(), root, dirs, DirSnapshot{})
	if err != nil || !WatchChanged(before, after) {
		t.Fatalf("directory change: err=%v changed=%v", err, WatchChanged(before, after))
	}
	before = after
	ignore := filepath.Join(sub, ".gitignore")
	if err := os.WriteFile(ignore, []byte("*.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(ignore, future, future); err != nil {
		t.Fatal(err)
	}
	after, err = WatchSnapshot(context.Background(), root, dirs, DirSnapshot{})
	if err != nil || !WatchChanged(before, after) {
		t.Fatalf("gitignore change: err=%v changed=%v", err, WatchChanged(before, after))
	}
	if WatchChanged(after, after) {
		t.Fatal("same snapshot reported a change")
	}
}

func TestWatchSnapshotIgnoresChangesInsideGit(t *testing.T) {
	root := t.TempDir()
	gitDir := filepath.Join(root, ".git")
	if err := os.MkdirAll(filepath.Join(gitDir, "objects"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirs := []string{root}
	before, err := WatchSnapshot(context.Background(), root, dirs, DirSnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := WatchSnapshot(context.Background(), root, dirs, DirSnapshot{})
	if err != nil || WatchChanged(before, after) {
		t.Fatalf(".git change: err=%v changed=%v", err, WatchChanged(before, after))
	}
}

func TestWatchSnapshotCanBeCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := WatchSnapshot(ctx, t.TempDir(), []string{"unused"}, DirSnapshot{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("WatchSnapshot error = %v, want context.Canceled", err)
	}
}

func TestWatchSnapshotChecksManyDirectoriesWithBoundedStatWork(t *testing.T) {
	root := filepath.Join(t.TempDir(), "workspace")
	dirs := make([]string, 20_000)
	for i := range dirs {
		dirs[i] = filepath.Join(root, fmt.Sprintf("d%05d", i))
	}
	calls := 0
	snapshot, err := watchSnapshot(context.Background(), root, dirs, DirSnapshot{}, func(path string) fileStamp {
		calls++
		return fileStamp{exists: true, dir: !strings.HasSuffix(path, ".gitignore"), modTime: 1}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.entries) != len(dirs)+1 || calls != 2*(len(dirs)+1) {
		t.Fatalf("entries=%d stat calls=%d", len(snapshot.entries), calls)
	}
	if !WatchRootExists(snapshot) {
		t.Fatal("synthetic root was not found")
	}
}

func TestWatchSnapshotStopsDuringDirectoryChecks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	calls := 0
	_, err := watchSnapshot(ctx, filepath.Join(t.TempDir(), "workspace"), []string{"a", "b"}, DirSnapshot{}, func(string) fileStamp {
		calls++
		if calls == 3 {
			cancel()
		}
		return fileStamp{}
	})
	if !errors.Is(err, context.Canceled) || calls > 4 {
		t.Fatalf("err=%v stat calls=%d", err, calls)
	}
}

func TestScanContextCanBeCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := ScanContext(ctx, t.TempDir(), 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ScanContext error = %v, want context.Canceled", err)
	}
}
