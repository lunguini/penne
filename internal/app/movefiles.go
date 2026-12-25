package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/workspace"
)

// A file or folder renamed or moved in Files takes its imports with it: the
// language servers say, before it moves, what they would change (startMove,
// lsp.Service.WillMove), the user looks at that first when other files
// change (renamepreview.go), and the changes are made in the files once it
// is moved (mendImports). It is one change with the move, which one Undo
// takes back (changeSet.move). A server that fails, or is late, or is not
// there, keeps no file from moving: what was not updated is said.

// importsBudget is how long the servers have (deps.importsBudget): time for
// one that is started for the question to read the project.
const importsBudget = 10 * time.Second

// sampleEntries is how many entries of a folder that moves are looked at for
// files with imports.
const sampleEntries = 5000

// verb is what the user did to the file: gave it another name or folder.
func (op *treeOperation) verb() string {
	if pathParent(op.from) == pathParent(op.to) {
		return "Rename"
	}
	return "Move"
}

// target is where the file goes, as the user would say it: its new name, or
// its folder, with its name when that changes too.
func (op *treeOperation) target() string {
	parent := pathParent(op.to)
	switch {
	case op.verb() == "Rename":
		return pathBase(op.to)
	case pathBase(op.from) != pathBase(op.to):
		return op.to
	case parent == "":
		return filepath.Base(op.root)
	}
	return parent
}

// label names the change, for its Undo.
func (op *treeOperation) label() string {
	return op.verb() + " " + pathBase(op.from) + " → " + op.target()
}

// fileMove is op as the language servers are told of it.
func (op *treeOperation) fileMove(dir bool) lsp.FileMove {
	return lsp.FileMove{From: op.path(op.from), To: op.path(op.to), Dir: dir}
}

// mending is what is known of the imports of a file that moves.
type mending struct {
	edit    lsp.WorkspaceEdit // under the names from before the move
	targets map[string]editExpectation
	missed  string // why imports were not updated, or not all ("": they were)
}

// follower is a language server asked about a move.
type follower struct {
	service *lsp.Service
	shown   lsp.ShownFile
}

// startMove renames or moves the file of op, asking the servers about its
// imports first.
func (s *State) startMove(op *treeOperation, fx flatte.Effects[State]) {
	op.mend = &mending{}
	if s.settings.cfg.Files.UpdateImports == config.UpdateImportsNever {
		s.runTreeOperation(op, fx)
		return
	}
	id := s.treePath(op.root, op.from)
	move := op.fileMove(s.dirs[id])
	followers, missed := s.followersOf(id, move, fx)
	if len(followers) == 0 {
		op.mend.missed = missed
		s.runTreeOperation(op, fx)
		return
	}
	s.fileOp = op
	says := "Looking for the imports of " + pathBase(op.from) + "…"
	s.renameWait.start(fx, "files.imports.wait", navigationPatience, "", func(s *State) { s.notice = says })
	budget, writes := s.deps.importsBudget, s.shared().writes
	root := s.root
	flatte.Latest(fx, "files.imports", func(ctx context.Context) (lsp.WorkspaceEdit, error) {
		ctx, cancel := context.WithTimeout(ctx, budget)
		defer cancel()
		return importEdits(ctx, followers, move)
	}, func(s *State, edit lsp.WorkspaceEdit, err error) {
		if s.fileOp != op || errors.Is(err, context.Canceled) {
			return // given up (stopMove), or another workspace
		}
		s.importsWaited(says)
		if s.root != root {
			s.dropMove(op)
			return
		}
		op.mend.missed = missedWords(err)
		if len(edit.Files) == 0 {
			s.runTreeOperation(op, fx)
			return
		}
		s.planMove(op, move, edit, writes, fx)
	})
}

// importsWaited ends the wait that says so.
func (s *State) importsWaited(says string) {
	s.renameWait.stop()
	if s.notice == says {
		s.notice = ""
	}
}

// stopMove gives up a move whose imports are being looked for; it reports
// whether there was one.
func (s *State) stopMove(fx flatte.Effects[State]) bool {
	op := s.fileOp
	if op == nil || op.mend == nil || op.running {
		return false
	}
	flatte.Cancel(fx, "files.imports")
	s.renameWait.stop()
	s.notice = ""
	s.dropMove(op)
	return true
}

func (s *State) dropMove(op *treeOperation) {
	if s.fileOp == op {
		s.fileOp = nil
	}
	if op.edit != nil && s.treeEdit == op.edit {
		s.treeEdit = nil
	}
}

// importEdits asks each of followers what it would change, as one edit. It
// runs off the loop.
func importEdits(ctx context.Context, followers []follower, move lsp.FileMove) (lsp.WorkspaceEdit, error) {
	edits, errs := make([]lsp.WorkspaceEdit, len(followers)), make([]error, len(followers))
	var wg sync.WaitGroup
	for i, f := range followers {
		wg.Go(func() { edits[i], errs[i] = f.service.WillMove(ctx, move, f.shown) })
	}
	wg.Wait()
	i := slices.IndexFunc(errs, func(err error) bool { return err != nil && !errors.Is(err, lsp.ErrMovesUnsupported) })
	if i < 0 {
		return lsp.MergeEdits(edits), nil
	}
	return lsp.MergeEdits(edits), errs[i]
}

// missedWords is why imports were not updated.
func missedWords(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return "the language server did not answer in time"
	}
	return sayLine(err.Error())
}

// importLanguages are the languages that name files or folders in their
// imports and have a server that keeps them right, by serverLang.
var importLanguages = []string{langTypeScript, langVue, "go"}

// followersOf are the servers to ask about move, of the row id in Files:
// those that run and follow such files, and the moved files' own, started if
// it does not run. missed says what is not updated for want of one.
func (s *State) followersOf(id string, move lsp.FileMove, fx flatte.Effects[State]) (out []follower, missed string) {
	sample := s.importSample(id, move.Dir)
	root := s.languageRoot(id)
	if len(sample) > 0 {
		s.syncLanguage(fx) // so that what is open is served by its own first
	}
	for _, lang := range importLanguages {
		path, ok := sample[lang]
		if !ok || lang == "go" && !move.Dir && filepath.Dir(move.From) == filepath.Dir(move.To) {
			continue
		}
		if s.languageServiceFor(serviceKey{root: root, lang: lang}, filepath.Dir(onDisk(s.root, path)), fx) == nil {
			missed = "there is no language server for them"
		}
	}
	for key, svc := range s.servers.services {
		if !pathWithin(key.root, move.From) || !s.wantsService(key) {
			continue
		}
		shown, own := s.shownFor(svc, sample)
		if follows, known := svc.service.Follows(move); known && !follows || !known && !own {
			continue
		}
		out = append(out, follower{service: svc.service, shown: shown})
		missed = ""
	}
	return out, missed
}

// shownFor is the file of sample to open on svc for the question; own is
// false for a server of none of them.
func (s *State) shownFor(svc *languageService, sample map[string]string) (shown lsp.ShownFile, own bool) {
	path, own := sample[svc.key.lang]
	if !own && svc.plugin != "" {
		path, own = sample[langVue]
	}
	if !own {
		return lsp.ShownFile{}, false
	}
	lang, _ := s.languageFor(path)
	return lsp.ShownFile{Path: onDisk(s.root, path), Language: lang}, true
}

// importSample is a file of each of importLanguages in what moves, by its
// name here: the file itself, or one the folder lists.
func (s *State) importSample(id string, dir bool) map[string]string {
	out := map[string]string{}
	take := func(path string) {
		lang, _ := s.languageFor(path)
		lang = s.serverLang(lang)
		if _, ok := out[lang]; !ok && slices.Contains(importLanguages, lang) {
			out[lang] = path
		}
	}
	if !dir {
		take(id)
		return out
	}
	left := sampleEntries
	var walk func(entries []workspace.Entry)
	walk = func(entries []workspace.Entry) {
		for _, e := range entries {
			if left--; left <= 0 || len(out) == len(importLanguages) {
				return
			}
			switch {
			case e.Dir && !e.Ignored:
				walk(e.Children)
			case !e.Dir:
				take(e.Path)
			}
		}
	}
	entries := s.entries
	if f := s.folderOf(id); f != nil {
		entries = f.entries
	}
	if e := entryAt(entries, id); e != nil {
		walk(e.Children)
	}
	return out
}

// entryAt is the entry at path below entry, looking into the folders on the
// way to it alone (nil: none).
func entryAt(entry workspace.Entry, path string) *workspace.Entry {
	at := &entry
	for at.Path != path {
		i := slices.IndexFunc(at.Children, func(e workspace.Entry) bool { return e.Path == path || strings.HasPrefix(path, e.Path+"/") })
		if i < 0 {
			return nil
		}
		at = &at.Children[i]
	}
	return at
}

// planMove reads the files that change with op, and then moves it, or shows
// the changes first.
func (s *State) planMove(op *treeOperation, move lsp.FileMove, edit lsp.WorkspaceEdit, writes uint64, fx flatte.Effects[State]) {
	stale := func(s *State, reason string) { // without the imports
		op.mend.missed = reason
		s.runTreeOperation(op, fx)
	}
	inputs, unread := s.editInputs(edit, s.treePath(op.root, op.from))
	if unread != "" {
		stale(s, unread+" is not loaded")
		return
	}
	flatte.Latest(fx, "files.imports", func(ctx context.Context) ([]renamePreviewRead, error) { return readEdits(ctx, inputs) },
		func(s *State, reads []renamePreviewRead, err error) {
			if s.fileOp != op || errors.Is(err, context.Canceled) {
				return
			}
			if err != nil {
				stale(s, err.Error())
				return
			}
			files, changed := s.editsRead(reads)
			for _, f := range files {
				if changed == "" && f.open == nil && s.shared().wroteAt[s.diskPath(f.path)] > writes {
					changed = s.tabName(f.path) + " changed"
				}
			}
			if changed != "" {
				stale(s, changed+" meanwhile")
				return
			}
			p := &renamePreviewState{open: true, moving: op, root: s.rootAbs(), pane: s.pane, writes: writes,
				oldName: pathBase(op.from), newName: op.target(), files: files, rows: previewRows(files, false)}
			outside := slices.ContainsFunc(files, func(f renamePreviewFile) bool {
				disk := s.diskPath(f.path)
				return disk != move.From && !pathWithin(move.From, disk)
			})
			if !outside || s.settings.cfg.Files.UpdateImports == config.UpdateImportsAlways {
				s.applyMove(p, fx)
				return
			}
			s.dropMove(op) // nothing waits while the user looks
			s.closeOverlay()
			s.renamePreview = p
		})
}

// leaveImports moves the file and changes no import.
func (s *State) leaveImports(fx flatte.Effects[State]) {
	op := s.renamePreview.moving
	s.closeRenamePreview()
	op.mend = &mending{}
	s.runPreviewed(op, fx)
}

// applyMove moves the file of p's preview, with the changes ticked in it.
func (s *State) applyMove(p *renamePreviewState, fx flatte.Effects[State]) {
	p.moving.mend.edit, p.moving.mend.targets = p.chosen()
	s.runPreviewed(p.moving, fx)
}

func (s *State) runPreviewed(op *treeOperation, fx flatte.Effects[State]) {
	if s.root != op.stateRoot || !s.treeRootLive(op.root) || s.fileOp != nil && s.fileOp != op {
		s.notice = "Files changed meanwhile: " + pathBase(op.from) + " was not moved"
		return
	}
	s.runTreeOperation(op, fx)
}

// mendImports makes the changes of the move op, which m tells of, in the
// files, and keeps both as one change for Undo.
func (s *State) mendImports(op *treeOperation, m *fileMove, fx flatte.Effects[State]) {
	mend := op.mend
	if mend == nil {
		return // Undo's own move
	}
	set := &changeSet{name: op.label(), move: &movedPath{from: m.from, to: m.to}}
	done := func(s *State, steps []changeStep, missed string) {
		s.shared().keepChange(set, s.deps.undoLimit)
		if len(steps) > 0 {
			s.notice = changeNotice(set.name, steps, nil)
		}
		switch {
		case missed == "":
		case len(steps) > 0:
			s.notice += "; some imports were not updated: " + missed
		default:
			s.notice = strings.TrimSuffix(op.verb(), "e") + "ed " + pathBase(op.from) + "; imports were not updated: " + missed
		}
	}
	if len(mend.edit.Files) == 0 {
		done(s, nil, mend.missed)
		return
	}
	base := editBase{writes: s.shared().writes, targets: map[string]editExpectation{}, label: set.name}
	names := s.moveIn(m, fx).names
	for path, expected := range mend.targets {
		if next := names(path); next != path {
			expected.diskTarget = expected.diskTarget.Renamed(m.realFrom, m.realTo)
			path = next
		}
		base.targets[path] = expected
	}
	steps := make([]changeStep, 0, len(mend.edit.Files))
	for _, fe := range mend.edit.Files {
		fe.URI, fe.Version = s.fileURI(names(s.uriPath(fe.URI))), nil // targets has the versions
		st, file, reason := s.planFileEdit(fe, base, fx)
		if reason != "" {
			done(s, nil, reason)
			return
		}
		steps, set.files = append(steps, st), append(set.files, file)
	}
	s.runSteps(set.name, steps, fx, func(s *State, err error) {
		if err != nil {
			set.files = nil
			done(s, nil, err.Error())
			return
		}
		for i, c := range set.files {
			c.landed(steps[i])
		}
		done(s, steps, mend.missed)
	})
}

// movedPath is a file or folder a change moved, by absolute paths.
type movedPath struct {
	from, to string
	undone   bool
}

// now is where it is, and other where Undo (or Redo, once undone) puts it.
func (m *movedPath) now() string {
	if m.undone {
		return m.from
	}
	return m.to
}

func (m *movedPath) other() string {
	if m.undone {
		return m.to
	}
	return m.from
}

// follow takes m along with another move.
func (m *movedPath) follow(move *fileMove) {
	if m.undone {
		m.from = move.disk(m.from)
	} else {
		m.to = move.disk(m.to)
	}
}

// moveBack puts what set moved where it was (Redo: where it went); done
// hears why it could not ("": it did).
func (s *State) moveBack(set *changeSet, fx flatte.Effects[State], done func(s *State, reason string)) {
	from, to, undoing := set.move.now(), set.move.other(), !set.move.undone
	op := &treeOperation{kind: treeRename, stateRoot: s.root, root: s.rootAbs()}
	rel, ok := within(op.root, from)
	if f := s.folderOf(from); !ok && f != nil {
		op.root = f.path
		rel, ok = within(op.root, from)
	}
	next, inside := within(op.root, to)
	switch {
	case !ok || !inside:
		done(s, filepath.Base(from)+" is in another workspace")
		return
	case s.fileOp != nil || s.scanning:
		done(s, "Files is busy")
		return
	}
	op.from, op.to = filepath.ToSlash(rel), filepath.ToSlash(next)
	op.done = func(s *State, err error) {
		if err != nil {
			done(s, fileOperationNotice(treeRename, err))
			return
		}
		if undoing { // by the names from before: this very move was followed too
			set.move = &movedPath{from: to, to: from, undone: true}
		} else {
			set.move = &movedPath{from: from, to: to}
		}
		done(s, "")
	}
	s.runTreeOperation(op, fx)
}

// lastMove is the change that Undo (redo: Redo) takes back in Files: the
// last file moved there (nil: none).
func (s *State) lastMove(redo bool) *changeSet {
	var found *changeSet
	for _, set := range slices.Backward(s.shared().changes) {
		if set.move == nil || !s.showsDisk(set.move.now()) {
			continue
		}
		switch {
		case set.move.undone == redo:
			found = set
			if !redo {
				return found
			}
		case redo:
			return found
		}
	}
	return found
}

// showsDisk reports whether path is in a folder of Files.
func (s *State) showsDisk(path string) bool {
	_, ok := within(s.rootAbs(), path)
	return ok && !s.noFolder || s.folderOf(path) != nil
}
