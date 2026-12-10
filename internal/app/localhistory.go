package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/localhist"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// Local History keeps the versions of files Penne saw, independent of git
// (internal/localhist, a store per workspace under the state folder): each
// save, each change made outside Penne that it notices (an agent, a
// checkout, a formatter), and the text before an edit to several files
// (a rename, Replace in Files, a quick fix, a revert) or a delete. Local
// History ▸ Show History lists a file's versions in a history tab (the
// lines selected: those where they differ); a row opens its diff against
// the file now, whose changes revert like lines stage (stagediff.go). A
// folder's lists the files under it deleted since, to restore.

// Why a version was kept.
const (
	keptOpened  = "Opened"
	keptSaved   = "Saved"
	keptOutside = "Changed outside Penne"
	keptRevert  = "Before Revert"
	keptDelete  = "Before Delete"
	keptRestore = "Restored"
	keptReplace = "Before Replace in Files"
)

// localRevPrefix starts a diff's revision that is a kept version:
// "local:<unix seconds>:<sha-256>".
const localRevPrefix = "local:"

// localHistoryLimit is the most versions a history tab lists.
const localHistoryLimit = 200

// Local History's commands.
const (
	mLocalHistory          = "git.localHistory"
	mLocalSelectionHistory = "git.localHistorySelection"
	actLocalHistory        = "path.localHistory"
)

// localHistory is the workspace's store (nil: no folder open, or no state
// folder).
type localHistory struct {
	root  string
	store *localhist.Store
}

// localStore is the workspace's history store, opened for it at first use
// (nothing is read on the loop).
func (s *State) localStore() *localhist.Store {
	if s.noFolder {
		return nil
	}
	if s.lochist.store == nil || s.lochist.root != s.root {
		dir, err := s.deps.stateDir()
		if err != nil || dir == "" { // no state kept
			return nil
		}
		s.lochist = localHistory{root: s.root, store: localhist.Open(localhist.Dir(dir, s.rootAbs()), localhist.DefaultLimits, nil)}
	}
	return s.lochist.store
}

// fileContent is text as a save writes it.
func fileContent(text buffer.Text, newFinal bool) string {
	content := text.FileString()
	if newFinal {
		content += "\n"
	}
	return content
}

// keepText keeps text as path's version, off the loop.
func (s *State) keepText(path string, text buffer.Text, newFinal bool, label string, fx flatte.Effects[State]) {
	store := s.localStore()
	if store == nil || isPage(path) {
		return
	}
	flatte.Go(fx, "localhist.keep",
		func(context.Context) (bool, error) {
			return keep(store, path, []byte(fileContent(text, newFinal)), label)
		},
		func(*State, bool, error) {})
}

// keepDisk keeps the file at path as it is on disk now, off the loop.
func (s *State) keepDisk(path, label string, fx flatte.Effects[State]) {
	store, disk := s.localStore(), onDisk(s.root, path)
	if store == nil {
		return
	}
	flatte.Go(fx, "localhist.keep",
		func(context.Context) (bool, error) {
			data, err := readKept(disk)
			if err != nil {
				return false, err
			}
			return keep(store, path, data, label)
		},
		func(*State, bool, error) {})
}

// keep keeps data as path's version: a "Before …" one even when the
// newest version has the same text (the edit is worth seeing), any other
// only when it differs.
func keep(store *localhist.Store, path string, data []byte, label string) (bool, error) {
	if strings.HasPrefix(label, "Before ") {
		return true, store.Mark(path, data, label)
	}
	return store.Record(path, data, label)
}

// readKept reads a file the history would keep (a larger one is not read).
func readKept(disk string) ([]byte, error) {
	fi, err := os.Stat(disk)
	switch {
	case err != nil:
		return nil, err
	case !fi.Mode().IsRegular() || fi.Size() > localhist.DefaultLimits.MaxFile:
		return nil, localhist.ErrSkipped
	}
	return os.ReadFile(disk)
}

// keepBefore is what editOnDisk calls with each file's text before it
// writes it, keeping it with label; nil without a store. It runs off the
// loop.
func (s *State) keepBefore(label string) func(disk string, text buffer.Text) {
	store, root := s.localStore(), s.root
	if store == nil {
		return nil
	}
	return func(disk string, text buffer.Text) {
		_, _ = keep(store, nameIn(root, disk), []byte(text.FileString()), label)
	}
}

// keepTrashed keeps the files at disk (a file, or a folder's) before they
// go to the Trash. It runs off the loop.
func keepTrashed(store *localhist.Store, root, disk string) {
	if store == nil {
		return
	}
	const most = 2000 // a large folder keeps its first files only
	n := 0
	_ = filepath.WalkDir(disk, func(path string, d fs.DirEntry, err error) error {
		if err != nil || n >= most {
			return filepath.SkipAll
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if data, err := readKept(path); err == nil {
			n++
			_, _ = keep(store, nameIn(root, path), data, keptDelete)
		}
		return nil
	})
}

// keepAgentFiles keeps the files an agent's tool call changes: before
// it (PreToolUse: the receiver read them before answering the hook, as
// "Before Agent: <title>") and after (PostToolUse: read now, as
// "Agent: <title>"), each at the report's time. Off the loop.
func (s *State) keepAgentFiles(e agent.Event, sess *agent.Session, fx flatte.Effects[State]) {
	store := s.localStore()
	var after []string
	switch {
	case store == nil:
		return
	case e.Name == "PostToolUse":
		after = e.Files()
	case e.Name != "PreToolUse" || len(e.Prior) == 0:
		return
	}
	root, title, prior, at := s.root, sess.Title(), e.Prior, e.At
	flatte.Go(fx, "localhist.agent",
		func(context.Context) (struct{}, error) {
			for path, data := range prior {
				_ = store.MarkAt(at, nameIn(root, path), data, "Before Agent: "+title)
			}
			for _, path := range after {
				if !filepath.IsAbs(path) {
					continue
				}
				if data, err := readKept(path); err == nil {
					_, _ = store.RecordAt(at, nameIn(root, path), data, "Agent: "+title)
				}
			}
			return struct{}{}, nil
		},
		func(*State, struct{}, error) {})
}

// maxKeptChanges is the most changed files one look of the tree watch
// keeps (a checkout changing many: the first ones).
const maxKeptChanges = 50

// keepChangedFiles keeps the new text of files the tree watch saw change
// (the indexed source files it stats) that no tab has: an open one is
// the disk check's. Off the loop.
func (s *State) keepChangedFiles(paths []string, fx flatte.Effects[State]) {
	store := s.localStore()
	if store == nil || len(paths) == 0 {
		return
	}
	type change struct{ path, disk, label string }
	var changes []change
	for _, p := range paths {
		if _, open := s.files[p]; !open && len(changes) < maxKeptChanges {
			changes = append(changes, change{p, onDisk(s.root, p), s.outsideLabel(p)})
		}
	}
	if len(changes) == 0 {
		return
	}
	flatte.Go(fx, "localhist.changed",
		func(context.Context) (struct{}, error) {
			for _, c := range changes {
				if data, err := readKept(c.disk); err == nil {
					_, _ = keep(store, c.path, data, c.label)
				}
			}
			return struct{}{}, nil
		},
		func(*State, struct{}, error) {})
}

// outsideLabel is why a change on disk to path is kept: the agent session
// whose tools last changed it, when one did.
func (s *State) outsideLabel(path string) string {
	abs := filepath.Clean(onDisk(s.rootAbs(), path))
	var by *string
	var last time.Time
	for _, sess := range s.agents.sessions {
		if sess.Last.After(last) && slices.ContainsFunc(sess.Files, func(f string) bool { return filepath.Clean(f) == abs }) {
			title := sess.Title()
			by, last = &title, sess.Last
		}
	}
	if by != nil {
		return "Agent: " + *by
	}
	return keptOutside
}

// localRev names a kept version as a diff's revision.
func localRev(e localhist.Entry) string {
	return localRevPrefix + strconv.FormatInt(e.Time.Unix(), 10) + ":" + e.Hash
}

// localOf is a kept version's time and hash, from its revision.
func localOf(rev string) (time.Time, string, bool) {
	rest, ok := strings.CutPrefix(rev, localRevPrefix)
	secs, hash, ok2 := strings.Cut(rest, ":")
	n, err := strconv.ParseInt(secs, 10, 64)
	if !ok || !ok2 || err != nil || hash == "" {
		return time.Time{}, "", false
	}
	return time.Unix(n, 0), hash, true
}

// localDiffTab reports a tab showing a diff against a kept version.
func localDiffTab(tab string) bool {
	key, ok := diffOf(tab)
	_, rev := splitDiffKey(key)
	return ok && strings.HasPrefix(rev, localRevPrefix)
}

// local reports a diff against a kept version.
func (dv *diffView) local() bool { return strings.HasPrefix(dv.rev, localRevPrefix) }

// keptWhen is a version's time as the history shows it: its day and
// time (the history keeps two weeks; no clock is read to draw it).
func keptWhen(t time.Time) string { return t.Local().Format("Jan 2 15:04:05") }

// localBase is a kept version as a diff's left side.
func localBase(store *localhist.Store, path, rev string) (vcs.Base, error) {
	_, hash, ok := localOf(rev)
	if store == nil || !ok {
		return vcs.Base{}, errors.New("no local history")
	}
	data, err := store.Content(localhist.Entry{Hash: hash})
	if err != nil {
		return vcs.Base{}, err
	}
	f, err := workspace.Parse(path, data)
	if err != nil {
		return vcs.Base{}, err
	}
	return vcs.Base{Lines: f.Lines, Rev: rev, Endings: f.Endings}, nil
}

// keptVersion is a history tab's row: a version, how it changed from the
// one before it (the file's) or, in a folder's, a deleted file's last.
type keptVersion struct {
	entry          localhist.Entry
	added, removed int
	first          bool // the oldest version kept: nothing to count against
}

// showLocalHistory opens the current file's local history; with lines,
// the versions where the selected lines (the caret's) differ.
func (s *State) showLocalHistory(lines bool, fx flatte.Effects[State]) {
	f := s.currentFile()
	path := f.path
	if key, ok := diffOf(path); ok {
		path, _ = splitDiffKey(key)
	}
	if path == "" || isPage(path) {
		s.notice = "Open a file to see its local history"
		return
	}
	from, to := 0, 0
	if lines && f.ready() {
		from, to = selectedLineSpan(f.doc)
	}
	s.openLocalHistory(path, from, to, false, fx)
}

// selectedLineSpan is the lines of the selection (the caret's line
// without one), from 1; a selection ending at a line's start leaves that
// line out.
func selectedLineSpan(doc interface {
	Selection() (buffer.Pos, buffer.Pos, bool)
	Cursor() buffer.Pos
}) (from, to int) {
	a, b, ok := doc.Selection()
	if !ok {
		a, b = doc.Cursor(), doc.Cursor()
	}
	from, to = a.Line+1, b.Line+1
	if b.Col == 0 && b.Line > a.Line {
		to--
	}
	return from, to
}

// localKey names a local history tab: "\x01" and the file's history key,
// or for a folder's, its path and "\x00/".
func localKey(path string, from, to int, folder bool) string {
	if folder {
		return "\x01" + path + "\x00/"
	}
	return "\x01" + historyKey(path, from, to)
}

// openLocalHistory shows path's kept versions (a folder: its deleted
// files), read afresh off the loop.
func (s *State) openLocalHistory(path string, from, to int, folder bool, fx flatte.Effects[State]) {
	store := s.localStore()
	if store == nil {
		s.notice = "Open a folder to keep a local history"
		return
	}
	key := localKey(path, from, to, folder)
	if s.histories == nil {
		s.histories = map[string]*historyList{}
	}
	hl := &historyList{path: path, from: from, to: to, local: true, folder: folder, loading: true}
	s.histories[key] = hl
	root := s.root
	var cur *buffer.Text
	if f := s.files[path]; f != nil && f.ready() {
		t := f.doc.Text()
		cur = &t
	}
	flatte.Latest(fx, "localhist:"+key,
		func(ctx context.Context) ([]keptVersion, error) {
			if folder {
				return deletedUnder(store, root, path)
			}
			return readVersions(ctx, store, root, path, cur, from, to)
		},
		func(s *State, versions []keptVersion, err error) {
			if s.root != root || s.histories[key] != hl {
				return
			}
			hl.loading, hl.err, hl.versions = false, err, versions
		})
	s.openTab(historyPrefix+key, true, fx)
}

// readVersions lists path's versions, newest first, each with what
// changed from the one before; with lines (from..to, 1-based), only those
// where the lines differ from the version after them (cur, or the disk,
// first).
func readVersions(ctx context.Context, store *localhist.Store, root, path string, cur *buffer.Text, from, to int) ([]keptVersion, error) {
	entries, err := store.History(path)
	if err != nil {
		return nil, err
	}
	if len(entries) > localHistoryLimit {
		entries = entries[:localHistoryLimit]
	}
	texts := make([][]string, len(entries))
	for i, e := range entries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		data, err := store.Content(e)
		if err != nil {
			return nil, err
		}
		f, err := workspace.Parse(path, data)
		if err != nil {
			return nil, err
		}
		texts[i] = f.Lines
	}
	out := make([]keptVersion, len(entries))
	for i, e := range entries {
		out[i] = keptVersion{entry: e, first: i == len(entries)-1}
		if i+1 < len(entries) {
			out[i].removed, out[i].added = diffStats(diff.LinesContext(ctx, texts[i+1], texts[i]))
		}
	}
	if to == 0 {
		return out, nil
	}
	var now []string
	if cur != nil {
		now = cur.LinesRange(nil, 0, cur.Lines())
	} else if f, err := readIn(root, path); err == nil {
		now = f.Lines
	}
	touched := localhist.Touching(now, from-1, to, texts)
	kept := out[:0]
	for i, v := range out {
		if touched[i] {
			kept = append(kept, v)
		}
	}
	return kept, nil
}

// deletedUnder is the latest version of each file under dir (the
// workspace's: rootID) that is no longer on disk, newest first.
func deletedUnder(store *localhist.Store, root, dir string) ([]keptVersion, error) {
	entries, err := store.Latest(func(p string) bool {
		if dir == rootID {
			return !filepath.IsAbs(p)
		}
		return pathWithin(dir, p)
	})
	if err != nil {
		return nil, err
	}
	var out []keptVersion
	for _, e := range entries {
		if _, err := os.Lstat(onDisk(root, e.Path)); errors.Is(err, fs.ErrNotExist) {
			out = append(out, keptVersion{entry: e, first: true})
		}
	}
	return out, nil
}

// openLocalRow opens row i: a version's diff against the file now, or a
// deleted file restored.
func (s *State) openLocalRow(hl *historyList, i int, fx flatte.Effects[State]) {
	if i < 0 || i >= len(hl.versions) {
		return
	}
	hl.sel = i
	e := hl.versions[i].entry
	if hl.folder {
		s.restoreDeleted(hl, e, fx)
		return
	}
	s.openDiff(hl.path, localRev(e), false, fx)
}

// restoreDeleted writes a deleted file's last version back and opens it;
// a file there again since is left alone.
func (s *State) restoreDeleted(hl *historyList, e localhist.Entry, fx flatte.Effects[State]) {
	store, root, path := s.localStore(), s.root, e.Path
	disk := onDisk(root, path)
	flatte.Go(fx, "localhist.restore",
		func(context.Context) (struct{}, error) {
			data, err := store.Content(e)
			if err != nil {
				return struct{}{}, err
			}
			f, err := workspace.Parse(path, data)
			if err != nil {
				return struct{}{}, err
			}
			return withFileSystemLock(func() (struct{}, error) {
				if _, err := os.Lstat(disk); !errors.Is(err, fs.ErrNotExist) {
					return struct{}{}, errors.New("a file is there again")
				}
				if err := os.MkdirAll(filepath.Dir(disk), 0o755); err != nil {
					return struct{}{}, err
				}
				if _, err := workspace.WritePath(disk, f.Lines, f.CRLF, f.FinalNewline); err != nil {
					return struct{}{}, err
				}
				_ = store.Mark(path, data, keptRestore)
				return struct{}{}, nil
			})
		},
		func(s *State, _ struct{}, err error) {
			if s.root != root {
				return
			}
			if err != nil {
				s.notice = "Could not restore " + baseName(path) + ": " + err.Error()
				return
			}
			hl.versions = slices.DeleteFunc(hl.versions, func(v keptVersion) bool { return v.entry.Path == path })
			hl.sel = min(hl.sel, max(len(hl.versions)-1, 0))
			s.notice = "Restored " + path
			s.open(path, fx)
		})
}

// revertLocal makes the file what the kept version had: the picked
// changes, or all of them. An open file changes as one undo step; else
// the disk does.
func (s *State) revertLocal(dv *diffView, all bool, fx flatte.Effects[State]) {
	if !dv.computed || !all && dv.pickCount() == 0 {
		return
	}
	lines := dv.base.Lines
	if !all {
		lines = diff.Pick(dv.base.Lines, dv.work, dv.ops, func(i int) bool { return !dv.pickA[i] }, func(j int) bool { return !dv.pickB[j] })
	}
	dv.clearPicks()
	if f := dv.from; f != nil && s.files[dv.path] == f && f.ready() {
		if f.doc.Version() != dv.ver {
			s.notice = baseName(dv.path) + " changed meanwhile: choose again"
			return
		}
		before := f.doc.Text()
		if rep, ok := linesReplacement(before, lines); ok {
			s.keepText(f.path, before, f.newFinal, keptRevert, fx)
			s.replaceInFile(f, []editor.Replacement{rep}, fx)
			s.notice = "Reverted " + baseName(dv.path) + " (undo takes it back)"
		}
		return
	}
	if dv.gone {
		s.notice = baseName(dv.path) + " is deleted: restore it from its folder's Local History"
		return
	}
	disk, keep, savePath, root := onDisk(s.root, dv.path), s.keepBefore(keptRevert), s.deps.savePath, s.root
	flatte.Go(fx, "localhist.revert",
		func(context.Context) ([]diskWritten, error) {
			return editOnDisk([]diskEdit{{disk: disk, change: func(was buffer.Text) (buffer.Text, error) {
				return buffer.NewFile(lines, was.CRLF(), was.Final(), nil), nil
			}}}, savePath, keep)
		},
		func(s *State, _ []diskWritten, err error) {
			if s.root != root {
				return
			}
			if err != nil {
				s.notice = "Could not revert " + baseName(dv.path) + ": " + err.Error()
				return
			}
			s.notice = "Reverted " + baseName(dv.path)
			s.openDiff(dv.path, dv.rev, true, fx)
		})
}

// linesReplacement is the one replacement that makes text's lines lines:
// the lines between their common start and end.
func linesReplacement(text buffer.Text, lines []string) (editor.Replacement, bool) {
	cur := text.LinesRange(nil, 0, text.Lines())
	if slices.Equal(cur, lines) {
		return editor.Replacement{}, false
	}
	pre := 0
	for pre < len(cur) && pre < len(lines) && cur[pre] == lines[pre] {
		pre++
	}
	suf := 0
	for suf < len(cur)-pre && suf < len(lines)-pre && cur[len(cur)-1-suf] == lines[len(lines)-1-suf] {
		suf++
	}
	mid, end := lines[pre:len(lines)-suf], len(cur)-suf
	last := buffer.Pos{Line: len(cur) - 1, Col: len(cur[len(cur)-1])}
	switch {
	case suf > 0: // whole lines up to the start of the first kept line
		text := strings.Join(mid, "\n")
		if len(mid) > 0 {
			text += "\n"
		}
		return editor.Replacement{From: buffer.Pos{Line: pre}, To: buffer.Pos{Line: end}, Text: text}, true
	case pre > 0: // to the end: from the end of the line before
		text := ""
		for _, l := range mid {
			text += "\n" + l
		}
		return editor.Replacement{From: buffer.Pos{Line: pre - 1, Col: len(cur[pre-1])}, To: last, Text: text}, true
	}
	return editor.Replacement{To: last, Text: strings.Join(mid, "\n")}, true
}

// localHistoryRows are a local history tab's rows: a version's reason,
// its changes and time; a deleted file's path and when it was last kept.
func (s *State) localHistoryRows(v paneView, hl *historyList) []layout.Node {
	focused := v.focused()
	rows := make([]layout.Node, 0, len(hl.versions))
	for i, kv := range hl.versions {
		e := kv.entry
		row := kit.ListRow{
			ID: v.id(historyRowPrefix) + strconv.Itoa(i), Title: e.Label, Selected: i == hl.sel, Active: focused,
			Tooltip:  e.Time.Local().Format(time.DateTime) + " · " + byteSize(e.Size) + "\nClick to compare it with the file now",
			Trailing: []layout.Node{layout.Label{Text: keptWhen(e.Time), Style: subtle}},
		}
		switch {
		case hl.folder:
			row.Title, row.Meta = e.Path, e.Label
			row.Tooltip = "Deleted · last kept " + e.Time.Local().Format(time.DateTime) + "\nClick to restore it"
		case !kv.first && kv.added+kv.removed > 0:
			row.Meta = "+" + strconv.Itoa(kv.added) + " −" + strconv.Itoa(kv.removed)
		}
		rows = append(rows, row.Layout())
	}
	return rows
}

// byteSize is n bytes for a person.
func byteSize(n int64) string {
	switch {
	case n >= 1<<20:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
	case n >= 1<<10:
		return strconv.FormatFloat(float64(n)/(1<<10), 'f', 1, 64) + " KB"
	}
	return strconv.FormatInt(n, 10) + " " + pluralWord(int(n), "byte", "bytes")
}

// localHistoryState is what a local history tab says when it lists
// nothing (nil: it lists).
func localHistoryState(hl *historyList) layout.Node {
	switch {
	case hl.loading:
		return note("Reading local history…")
	case hl.err != nil:
		return emptyState("Could not read the local history", hl.err.Error(), false)
	case len(hl.versions) > 0:
		return nil
	case hl.folder:
		return emptyState("No deleted files", "Penne has kept no file under "+hl.path+" that is gone now.", false)
	case hl.to > 0:
		return emptyState("No local history for these lines", "No kept version of "+baseName(hl.path)+" has them otherwise.", false)
	}
	return emptyState("No local history", "Penne keeps "+baseName(hl.path)+"'s versions as you save it and as it changes on disk.", false)
}

// localHistoryWhat is a local history tab's heading.
func localHistoryWhat(hl *historyList) string {
	n := len(hl.versions)
	if hl.folder {
		where := hl.path
		if where == rootID {
			where = "the workspace"
		}
		return strconv.Itoa(n) + " deleted " + pluralWord(n, "file", "files") + " under " + where + " · click one to restore it"
	}
	what := strconv.Itoa(n) + " local " + pluralWord(n, "version", "versions") + " of " + hl.path
	if hl.to > 0 {
		what += ", lines " + strconv.Itoa(hl.from) + "–" + strconv.Itoa(hl.to)
	}
	return what
}

// localHistoryItems are the Local History submenu's items for the
// current file.
func (s *State) localHistoryItems() flatte.MenuItem {
	file := s.currentFile().ready() && s.localStore() != nil
	history, lines := s.commandItem(mLocalHistory), s.commandItem(mLocalSelectionHistory)
	history.Label, lines.Label = "Show History", "Show History for Selection"
	history.Disabled, lines.Disabled = !file, !file
	return flatte.MenuItem{Label: "Local History", Items: []flatte.MenuItem{history, lines}}
}

// localHistoryPathItem is the Files tree's Local History submenu for id.
func localHistoryPathItem(id string) flatte.MenuItem {
	return flatte.MenuItem{Label: "Local History", Items: []flatte.MenuItem{action(actLocalHistory, id, "Show History")}}
}

// localHistoryOfPath opens a tree row's local history: a file's versions,
// or a folder's deleted files.
func (s *State) localHistoryOfPath(id string, fx flatte.Effects[State]) {
	s.openLocalHistory(id, 0, 0, id == rootID || s.dirs[id], fx)
}
