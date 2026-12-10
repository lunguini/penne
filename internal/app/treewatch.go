package app

import (
	"context"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/workspace"
)

const treeWatchEvery = 2 * time.Second

type treeWatchState struct {
	running         bool
	checkID         uint64
	retiredCheck    uint64
	cancel          context.CancelFunc
	root            string
	generation      uint64
	revision        uint64
	base            treeWatchBase
	folders         map[*folder]treeWatchBase
	pendingExpanded map[string]bool
	wait            time.Duration
}

type treeWatchBase struct {
	snapshot workspace.DirSnapshot
	dirs     []string
	set      bool
	gone     bool
	ready    bool
}

type treeWatchTarget struct {
	workspace  bool
	root       string
	appRoot    string
	folder     *folder
	generation uint64
	revision   uint64
	dirs       []string
	loaded     []string // ignored folders whose files were listed: listed again
	base       treeWatchBase
	ready      bool
}

type treeWatchResult struct {
	target  treeWatchTarget
	base    treeWatchBase
	tree    workspace.Tree
	err     error
	refresh bool
	missing bool
}

type treeWatchBatch struct {
	appRoot       string
	generation    uint64
	revision      uint64
	results       []treeWatchResult
	rescanned     bool
	scanTime      time.Duration
	symbolChanges []string
	symbolStamps  map[string]workspace.FileStamp
}

func (s *State) watchTree(fx flatte.Effects[State]) {
	if s.treeWatch.root == "" {
		s.treeWatch.root = s.rootAbs()
		s.treeWatch.generation++
	}
	_ = flatte.Every(fx, "tree.watch.tick", treeWatchEvery, func(s *State, now time.Time) {
		s.treeWatchTick(fx, now)
	})
}

func (s *State) resetTreeWatch() {
	s.cancelTreeWatch()
	s.treeWatch.root = s.rootAbs()
	s.treeWatch.generation++
	s.treeWatch.base = treeWatchBase{}
	s.treeWatch.folders = map[*folder]treeWatchBase{}
	s.treeWatch.pendingExpanded = nil
	s.treeWatch.wait = 0
}

func (s *State) cancelTreeWatch() {
	if s.treeWatch.cancel != nil {
		s.treeWatch.cancel()
		s.treeWatch.cancel = nil
		if s.treeWatch.running {
			s.treeWatch.retiredCheck = s.treeWatch.checkID
			s.treeWatch.checkID++
		}
	}
}

func (s *State) treeWatchTick(fx flatte.Effects[State], _ time.Time) {
	if s.treeWatch.running || s.scanning || s.scanRunning || len(s.loading) > 0 || s.fileOp != nil || s.confirmingQuit || s.quitAfterSave {
		return
	}
	for _, f := range s.folders {
		if f.scanning {
			return
		}
	}
	if s.treeWatch.wait > 0 {
		s.treeWatch.wait = max(0, s.treeWatch.wait-treeWatchEvery)
		if s.treeWatch.wait > 0 {
			return
		}
	}
	root := s.rootAbs()
	if s.treeWatch.root != root {
		s.resetTreeWatch()
	}

	active := make(map[*folder]bool, len(s.folders))
	for _, f := range s.folders {
		active[f] = true
	}
	for f := range s.treeWatch.folders {
		if !active[f] {
			delete(s.treeWatch.folders, f)
		}
	}

	revision, generation := s.treeWatch.revision, s.treeWatch.generation
	s.treeWatch.checkID++
	checkID := s.treeWatch.checkID
	checkCtx, cancel := context.WithCancel(fx.Ctx())
	s.treeWatch.cancel = cancel
	if len(s.treeWatch.base.dirs) == 0 {
		s.treeWatch.base.dirs = watchDirs(root, s.entries)
	}
	workspaceDirs := s.treeWatch.base.dirs
	if s.treeWatch.base.gone {
		workspaceDirs = []string{root}
	}
	targets := []treeWatchTarget{{
		workspace: true, root: root, appRoot: s.root, generation: generation, revision: revision, loaded: loadedDirs(s.entries),
		dirs: slices.Clone(workspaceDirs), base: s.treeWatch.base, ready: s.treeWatch.base.ready,
	}}
	var symbolFiles map[string]string
	var symbolStamps map[string]workspace.FileStamp
	if s.projectSymbols.ready && s.projectSymbols.root == s.root {
		symbolFiles = symbolFilePaths(s.projectSymbolCandidates())
		symbolStamps = maps.Clone(s.projectSymbols.stamps)
	}
	for _, f := range s.folders {
		if !f.scanned {
			continue
		}
		base := s.treeWatch.folders[f]
		if len(base.dirs) == 0 {
			base.dirs = watchDirs(f.path, f.entries)
			s.treeWatch.folders[f] = base
		}
		dirs := slices.Clone(base.dirs)
		if base.gone {
			dirs = []string{f.path}
		}
		targets = append(targets, treeWatchTarget{
			root: f.path, appRoot: s.root, folder: f, generation: generation, revision: revision, loaded: loadedDirs(f.entries),
			dirs: dirs, base: base, ready: base.ready,
		})
	}
	s.treeWatch.running = true
	flatte.Go(fx, "tree.watch.check",
		func(context.Context) (treeWatchBatch, error) {
			defer cancel()
			batch, err := checkTreeWatch(checkCtx, generation, revision, targets)
			if err != nil || len(symbolFiles) == 0 {
				return batch, err
			}
			batch.symbolChanges, batch.symbolStamps, err = workspace.WatchFiles(checkCtx, symbolFiles, symbolStamps)
			return batch, err
		},
		func(s *State, batch treeWatchBatch, err error) {
			if s.treeWatch.checkID != checkID {
				if s.treeWatch.retiredCheck == checkID {
					s.treeWatch.retiredCheck = 0
					s.treeWatch.running = false
				}
				return
			}
			s.treeWatch.cancel = nil
			s.applyTreeWatch(batch, err, fx)
		})
}

// watchedSince is what to compare with after root was listed as entries,
// beginning at started: what changed meanwhile counts as changed.
func watchedSince(ctx context.Context, root string, entries workspace.Entry, started time.Time) (treeWatchBase, error) {
	dirs := watchDirs(root, entries)
	snapshot, err := workspace.WatchSnapshot(ctx, root, dirs, workspace.DirSnapshot{})
	if err != nil {
		return treeWatchBase{}, err
	}
	return treeWatchBase{snapshot: workspace.WatchAfterScan(workspace.DirSnapshot{}, snapshot, started), dirs: dirs, set: true, ready: true}, nil
}

// loadedDirs is the ignored folders whose files were listed, outer first.
func loadedDirs(e workspace.Entry) []string {
	var out []string
	for _, k := range e.Children {
		if !k.Dir {
			continue
		}
		if k.Ignored && !k.Pending {
			out = append(out, k.Path)
		}
		out = append(out, loadedDirs(k)...)
	}
	return out
}

// relist lists the target's loaded ignored folders again, in root.
func relist(target treeWatchTarget, root *workspace.Entry) {
	for _, path := range target.loaded {
		e := findEntry(root, path)
		if e == nil || !e.Dir || !e.Pending {
			continue
		}
		rel := path
		if target.folder != nil {
			rel = strings.TrimPrefix(path, target.root+"/")
		}
		kids, _, err := workspace.ScanDir(target.root, rel, 0)
		if err != nil {
			continue
		}
		if target.folder != nil {
			prefixPaths(kids, target.root)
		}
		e.Children, e.Pending = kids, false
	}
}

func watchDirs(root string, entries workspace.Entry) []string {
	return workspace.WatchDirs(root, entries)
}

func appendWatchDirs(known, added []string) []string {
	if len(added) == 0 {
		return known
	}
	seen := make(map[string]bool, len(known)+len(added))
	for _, dir := range known {
		seen[dir] = true
	}
	for _, dir := range added {
		if !seen[dir] {
			known = append(known, dir)
			seen[dir] = true
		}
	}
	return known
}

func checkTreeWatch(ctx context.Context, generation, revision uint64, targets []treeWatchTarget) (treeWatchBatch, error) {
	appRoot := ""
	if len(targets) > 0 {
		appRoot = targets[0].appRoot
	}
	batch := treeWatchBatch{appRoot: appRoot, generation: generation, revision: revision, results: make([]treeWatchResult, 0, len(targets))}
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return treeWatchBatch{}, err
		}
		snapshot, err := workspace.WatchSnapshot(ctx, target.root, target.dirs, target.base.snapshot)
		if err != nil {
			return treeWatchBatch{}, err
		}
		result := treeWatchResult{target: target, base: target.base}
		changed := target.base.set && workspace.WatchChanged(target.base.snapshot, snapshot)
		if !target.base.set {
			result.base.set = true
			result.base.snapshot = snapshot
			result.base.dirs = target.dirs
			result.base.ready = target.ready
			result.missing = workspace.WatchRootMissing(snapshot)
			result.base.gone = result.missing
			if result.missing && target.ready {
				result.refresh = true
				result.err = os.ErrNotExist
			}
			if result.missing {
				result.base.dirs = []string{target.root}
			}
			batch.results = append(batch.results, result)
			continue
		}
		if !changed {
			batch.results = append(batch.results, result)
			continue
		}
		result.refresh = true
		batch.rescanned = true
		if workspace.WatchRootMissing(snapshot) {
			result.missing = true
			result.err = os.ErrNotExist
			result.base.set, result.base.gone = true, true
			result.base.snapshot, err = workspace.WatchSnapshot(ctx, target.root, []string{target.root}, workspace.DirSnapshot{})
			result.base.dirs = []string{target.root}
			if err != nil {
				return treeWatchBatch{}, err
			}
			batch.results = append(batch.results, result)
			continue
		}

		result.base.snapshot = snapshot
		started := time.Now()
		tree, scanErr := workspace.ScanContext(ctx, target.root, 0)
		if err := ctx.Err(); err != nil {
			return treeWatchBatch{}, err
		}
		result.err = scanErr
		if scanErr == nil {
			if target.folder != nil {
				prefixPaths(tree.Root.Children, target.root)
				tree.Root.Path = target.root
			}
			relist(target, &tree.Root)
			freshDirs := watchDirs(target.root, tree.Root)
			fresh, err := workspace.WatchSnapshot(ctx, target.root, freshDirs, workspace.DirSnapshot{})
			if err != nil {
				return treeWatchBatch{}, err
			}
			result.base.snapshot = workspace.WatchAfterScan(snapshot, fresh, started)
			result.base.dirs = freshDirs
			result.base.gone = false
			result.base.ready = true
			result.tree = tree
		} else if errors.Is(scanErr, os.ErrNotExist) {
			result.missing = true
			result.base.gone = true
			result.base.snapshot, err = workspace.WatchSnapshot(ctx, target.root, []string{target.root}, workspace.DirSnapshot{})
			result.base.dirs = []string{target.root}
			if err != nil {
				return treeWatchBatch{}, err
			}
		}
		batch.scanTime += time.Since(started)
		result.base.set = true
		batch.results = append(batch.results, result)
	}
	return batch, nil
}

func (s *State) applyTreeWatch(batch treeWatchBatch, err error, fx flatte.Effects[State]) {
	s.treeWatch.running = false
	if err != nil || s.scanning || s.scanRunning || len(s.loading) > 0 || s.fileOp != nil || s.confirmingQuit || s.quitAfterSave || s.root != batch.appRoot || s.treeWatch.generation != batch.generation || s.treeWatch.revision != batch.revision {
		return
	}
	if s.projectSymbols.ready && s.projectSymbols.root == s.root && batch.symbolStamps != nil {
		s.projectSymbols.stamps = batch.symbolStamps
	}
	changed := false
	for _, result := range batch.results {
		target := result.target
		if target.workspace {
			if s.root != target.appRoot {
				continue
			}
			wasGone := s.treeWatch.base.gone
			s.treeWatch.base = result.base
			notice := s.tildePath(target.root) + " is gone"
			if result.missing && !wasGone && target.ready {
				s.notice = notice
			}
			if result.err != nil {
				continue
			}
			if !result.refresh {
				continue
			}
			if result.refresh && !result.missing && wasGone && s.notice == notice {
				s.notice = ""
			}
			s.scanErr = nil
			if result.refresh && (!reflect.DeepEqual(s.entries, result.tree.Root) || s.fileCount != result.tree.Count || s.truncated != result.tree.Truncated) {
				s.entries, s.fileCount, s.truncated = result.tree.Root, result.tree.Count, result.tree.Truncated
				changed = true
			}
			continue
		}
		if target.folder == nil || !slices.Contains(s.folders, target.folder) || target.folder.scanning {
			continue
		}
		if s.treeWatch.folders == nil {
			s.treeWatch.folders = map[*folder]treeWatchBase{}
		}
		wasGone := s.treeWatch.folders[target.folder].gone
		s.treeWatch.folders[target.folder] = result.base
		notice := s.tildePath(target.root) + " is gone"
		if result.missing && !wasGone && target.ready {
			s.notice = notice
		}
		if result.err != nil {
			continue
		}
		if !result.refresh {
			continue
		}
		if result.refresh && !result.missing && wasGone && s.notice == notice {
			s.notice = ""
		}
		f := target.folder
		if !f.scanned || f.err != nil || !reflect.DeepEqual(f.entries, result.tree.Root) {
			f.scanned, f.err, f.entries = true, nil, result.tree.Root
			changed = true
		}
	}
	if changed {
		s.rebuildTree()
		s.refreshQuickTree(fx)
	}
	if changed || len(batch.symbolChanges) > 0 {
		s.syncProjectSymbolIndex(batch.symbolChanges, fx)
	}
	s.keepChangedFiles(batch.symbolChanges, fx)
	if batch.rescanned && batch.scanTime > 0 {
		s.treeWatch.wait = treeWatchDelay(batch.scanTime)
	}
}

func treeWatchDelay(scanTime time.Duration) time.Duration {
	return max(treeWatchEvery, scanTime*10)
}
