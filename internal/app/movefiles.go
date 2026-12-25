package app

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lang"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/workspace"
)

// A file or folder renamed or moved in Files takes its imports with it: the
// language servers say, before it moves, what they would change (startMove,
// lsp.Service.WillMove), the user agrees to that in the rename preview
// (renamepreview.go), and the changes are made in the files once it is moved
// (mendImports). It is one change with the move, which one Undo takes back
// unasked (changeSet.move): both are made, or neither. While a server is slow
// the wait can be ended, and when one fails the move is offered without the
// imports. A server that follows folders alone is not asked about a file: the
// user is told what stays as it is.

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

	readOnly []string // the read-only files the user said to change, by absolute path
	large    bool     // the user agreed to a change too large for Undo
}

// follower is a language server asked about a move.
type follower struct {
	service *lsp.Service
	shown   lsp.ShownFile
}

// errTaken is a move to a name that is there already: the move itself says it.
var errTaken = errors.New("that name already exists")

// startMove renames or moves the file of op: it asks the servers about its
// imports, and the user about what they answer (renamepreview.go), first.
// Every way to move a file in Files comes through here, but Undo's.
func (s *State) startMove(op *treeOperation, fx flatte.Effects[State]) {
	op.mend, op.inputs = &mending{}, s.inputs
	if p := s.moveAsk; p != nil && p.moving.stateRoot == s.root {
		s.dropMove(op)
		s.notice = "First answer for " + p.oldName + ", which waits to be moved"
		return
	}
	s.moveAsk = nil
	if s.settings.cfg.Files.UpdateImports == config.UpdateImportsNever {
		s.runTreeOperation(op, fx)
		return
	}
	id := s.treePath(op.root, op.from)
	move := op.fileMove(s.dirs[id])
	followers, missed, folders := s.followersOf(id, move, fx)
	if len(followers) == 0 && folders != "" {
		p := s.previewOf(op)
		p.folders = folders
		s.askMove(p)
		return
	}
	if len(followers) == 0 {
		op.mend.missed = missed
		s.runTreeOperation(op, fx)
		return
	}
	given, giveUp := context.WithCancel(context.Background())
	s.fileOp, op.giveUp = op, giveUp
	s.renameWait.start(fx, "files.imports.wait", navigationPatience, "", func(s *State) {
		if s.fileOp != op || op.running {
			return
		}
		op.slow = true
		if s.stillAt(op) {
			s.renamePreview = s.previewOf(op)
			s.renamePreview.waiting = true
		}
	})
	budget, writes, root := s.deps.importsBudget, s.shared().writes, s.root
	flatte.Latest(fx, "files.imports", func(ctx context.Context) (lsp.WorkspaceEdit, error) {
		if to, err := os.Lstat(move.To); err == nil {
			if from, err := os.Lstat(move.From); err == nil && !os.SameFile(from, to) {
				return lsp.WorkspaceEdit{}, errTaken
			}
		}
		ctx, cancel := context.WithTimeout(ctx, budget)
		defer cancel()
		defer context.AfterFunc(given, cancel)()
		return importEdits(ctx, followers, move)
	}, func(s *State, edit lsp.WorkspaceEdit, err error) {
		switch {
		case s.fileOp != op || op.running:
			return // given up, or moved without waiting
		case s.root != root:
			s.waitedForImports()
			s.dropMove(op)
		case errors.Is(err, errTaken), err == nil && len(edit.Files) == 0:
			s.waitedForImports()
			s.runTreeOperation(op, fx)
		case len(edit.Files) == 0:
			s.offerMove(op, missedWords(err))
		default:
			op.mend.missed = missedWords(err)
			s.planMove(op, edit, writes, fx)
		}
	})
}

// waitedForImports ends the wait for them, and the panel that says so.
func (s *State) waitedForImports() {
	s.renameWait.stop()
	if p := s.renamePreview; p != nil && p.waiting {
		s.renamePreview = nil
	}
}

// offerMove says that the imports of op's file could not be looked up, and
// offers to move it anyway.
func (s *State) offerMove(op *treeOperation, reason string) {
	p := s.previewOf(op)
	p.failed = reason
	s.askMove(p)
}

// previewOf is an empty preview of op.
func (s *State) previewOf(op *treeOperation) *renamePreviewState {
	return &renamePreviewState{open: true, moving: op, root: s.rootAbs(), pane: s.pane, oldName: pathBase(op.from), newName: op.target()}
}

// countInput counts what the user does, but for scrolling and pointing.
func (s *State) countInput(ev flatte.Event) {
	switch e := ev.(type) {
	case flatte.KeyEvent, flatte.PasteEvent, flatte.MenuEvent:
		s.inputs++
	case flatte.MouseEvent:
		if e.Action == flatte.MousePress && !isWheel(e.Button) {
			s.inputs++
		}
	}
}

// stillAt reports that the user did nothing since they asked for op: what it
// has to say may take the keyboard.
func (s *State) stillAt(op *treeOperation) bool {
	return s.inputs == op.inputs && s.activeOverlay() == overlayNone
}

// lookingForImports reports a move whose servers have not answered.
func (s *State) lookingForImports() bool {
	return s.fileOp != nil && s.fileOp.mend != nil && !s.fileOp.running
}

// askMove shows p, a move's question, to a user who waits for it: they did
// nothing else since, or have its panel open. To another it is a line in the
// status bar (moveNews), and takes no key meant for something else.
func (s *State) askMove(p *renamePreviewState) {
	op := p.moving
	waited := s.stillAt(op) || s.renamePreview != nil && s.renamePreview.open && s.renamePreview.moving == op
	s.waitedForImports()
	s.dropMove(op) // nothing waits while the user looks
	if waited {
		s.renamePreview = p
	} else {
		s.moveAsk = p
	}
}

const idMoveShow = "move.show"

// moveNews is what the status bar says of a move that waits, for its servers
// or for the user ("": of none, or its panel shows).
func (s *State) moveNews() string {
	if p := s.moveAsk; p != nil && p.moving.stateRoot == s.root {
		name := p.moving.label()
		switch {
		case p.failed != "":
			return name + ": imports could not be looked up"
		case p.folders != "":
			return name + ": imports stay as they are"
		}
		return name + ": " + p.changes()
	}
	if p := s.renamePreview; s.lookingForImports() && s.fileOp.slow && (p == nil || !p.waiting) {
		return "Looking for the imports of " + pathBase(s.fileOp.from) + "…"
	}
	return ""
}

// showMove shows the move that waits, with the keyboard.
func (s *State) showMove() {
	if s.moveNews() == "" {
		s.notice = "No move waits for an answer"
		return
	}
	s.closeOverlay()
	if p := s.moveAsk; p != nil {
		s.moveAsk, p.pane = nil, s.pane
		s.renamePreview = p
		return
	}
	s.renamePreview = s.previewOf(s.fileOp)
	s.renamePreview.waiting = true
}

func (s *State) showMoveItem() flatte.MenuItem {
	item := s.commandItem(mShowMove)
	item.Disabled = s.moveNews() == ""
	return item
}

// stopMove gives up a move whose imports are being looked for.
func (s *State) stopMove() {
	op := s.fileOp
	if op == nil || op.mend == nil || op.running {
		return
	}
	if op.giveUp != nil {
		op.giveUp()
	}
	s.waitedForImports()
	s.dropMove(op)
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
	case errors.Is(err, fs.ErrNotExist):
		var at *fs.PathError
		if errors.As(err, &at) {
			return filepath.Base(at.Path) + " is not on disk any more"
		}
	}
	return sayLine(err.Error())
}

// movesFiles is what must move for the server of a language to change its imports
// ("": nothing does).
func (s *State) movesFiles(name string) lang.Moves {
	server, _ := s.languageServerFor(name)
	if own := described(name).Server; own != nil {
		return cmp.Or(server.MovesFiles, own.MovesFiles) // the user's own in place of it does the same
	}
	return server.MovesFiles
}

// followersOf are the servers to ask about move, of the row id in Files:
// those that run and follow such files, and the moved files' own, started if
// it does not run. missed says that there is none, the first time for a
// language; folders is the server that would have followed the file's folder,
// but not the file.
func (s *State) followersOf(id string, move lsp.FileMove, fx flatte.Effects[State]) (out []follower, missed, folders string) {
	sample, none := s.importSample(id, move.Dir), ""
	root := s.languageRoot(id)
	if len(sample) > 0 {
		s.syncLanguage(fx) // so that what is open is served by its own first
	}
	for _, name := range slices.Sorted(maps.Keys(sample)) {
		what := s.movesFiles(name)
		alone := what == lang.MovesFolders && !move.Dir
		if what == "" || alone && filepath.Dir(move.From) == filepath.Dir(move.To) {
			continue
		}
		svc := s.languageServiceFor(serviceKey{root: root, lang: name}, filepath.Dir(onDisk(s.root, sample[name])), fx)
		switch {
		case svc == nil || svc.absent:
			none = name
		case alone:
			folders = cmp.Or(svc.server, syntax.DisplayName(name))
		}
	}
	for key, svc := range s.servers.services {
		if svc.absent || !pathWithin(key.root, move.From) || !s.wantsService(key) {
			continue
		}
		shown, own := s.shownFor(svc, sample)
		own = own && s.movesFiles(key.lang) != ""
		if follows, known := svc.service.Follows(move); known && !follows || !known && (!own || folders != "") {
			continue
		}
		out = append(out, follower{service: svc.service, shown: shown})
	}
	if h := s.shared(); none != "" && len(out) == 0 && !h.importsUnserved[none] { // said once
		if h.importsUnserved == nil {
			h.importsUnserved = map[string]bool{}
		}
		h.importsUnserved[none] = true
		missed = "there is no language server for " + syntax.DisplayName(none)
	}
	return out, missed, folders
}

// shownFor is the file of sample to open on svc for the question; own is
// false for a server of none of them.
func (s *State) shownFor(svc *languageService, sample map[string]string) (shown lsp.ShownFile, own bool) {
	path, own := sample[svc.key.lang]
	for _, name := range slices.Sorted(maps.Keys(sample)) {
		if !own && svc.service.AnswersFor(sample[name]) {
			path, own = sample[name], true
		}
	}
	if !own {
		return lsp.ShownFile{}, false
	}
	name, _ := s.languageFor(path)
	return lsp.ShownFile{Path: onDisk(s.root, path), Language: name}, true
}

// importSample is a file of each language with a server (serverLang) in what
// moves, by its name here: the file itself, or one the folder lists.
func (s *State) importSample(id string, dir bool) map[string]string {
	out := map[string]string{}
	take := func(path string) {
		name, _ := s.languageFor(path)
		name = s.serverLang(name)
		if _, ok := out[name]; !ok && (described(name).Server != nil || s.userLanguageServer(name)) {
			out[name] = path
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
			if left--; left <= 0 {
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

// planMove reads the files that change with op, and shows the changes; with
// the setting Always, and all of them known, it moves at once.
func (s *State) planMove(op *treeOperation, edit lsp.WorkspaceEdit, writes uint64, fx flatte.Effects[State]) {
	inputs, unread := s.editInputs(edit, s.treePath(op.root, op.from))
	if unread != "" {
		s.offerMove(op, unread+" is not loaded")
		return
	}
	flatte.Latest(fx, "files.imports", func(ctx context.Context) ([]renamePreviewRead, error) { return readEdits(ctx, inputs) },
		func(s *State, reads []renamePreviewRead, err error) {
			if s.fileOp != op || op.running {
				return
			}
			if err != nil {
				s.offerMove(op, missedWords(err))
				return
			}
			files, changed := s.editsRead(reads)
			for _, f := range files {
				if changed == "" && f.open == nil && s.shared().wroteAt[s.diskPath(f.path)] > writes {
					changed = s.tabName(f.path) + " changed"
				}
			}
			if changed != "" {
				s.offerMove(op, changed+" meanwhile")
				return
			}
			for i := range files {
				files[i].moves = s.operationPathMatches(op, files[i].path)
			}
			if len(files) == 0 { // the edits change nothing
				if op.mend.missed != "" {
					s.offerMove(op, op.mend.missed)
					return
				}
				s.waitedForImports()
				s.runTreeOperation(op, fx)
				return
			}
			p := s.previewOf(op)
			p.writes, p.files, p.rows = writes, files, previewRows(files, false)
			if s.settings.cfg.Files.UpdateImports == config.UpdateImportsAlways && op.mend.missed == "" {
				s.waitedForImports()
				p.unasked = true
				s.applyMove(p, fx)
				return
			}
			s.askMove(p)
		})
}

// leaveImports moves the file and changes no import.
func (s *State) leaveImports(fx flatte.Effects[State]) {
	op := s.renamePreview.moving
	if op.giveUp != nil {
		op.giveUp()
	}
	s.renameWait.stop()
	s.renamePreview = nil
	op.mend = &mending{}
	if s.canMoveNow(op) {
		s.runTreeOperation(op, fx)
	}
}

// canMoveNow reports whether op can still be done, and says when not.
func (s *State) canMoveNow(op *treeOperation) bool {
	if s.fileOp != op && s.fileOpBusy() {
		s.notice += ": " + pathBase(op.from) + " was not moved"
		return false
	}
	if s.root != op.stateRoot || !s.treeRootLive(op.root) {
		s.notice = "Files changed meanwhile: " + pathBase(op.from) + " was not moved"
		return false
	}
	return true
}

// applyMove moves the file of p's preview with the changes ticked in it. A
// file that is not as it was shown stops all of it.
func (s *State) applyMove(p *renamePreviewState, fx flatte.Effects[State]) {
	op := p.moving
	if !s.canMoveNow(op) {
		return
	}
	edit, targets := p.chosen()
	plan := func(s *State) (steps []changeStep, reason string) {
		for _, file := range p.files {
			if stale := s.editStaleSince(file); stale != "" {
				return nil, stale + " meanwhile"
			}
		}
		for _, fe := range edit.Files {
			fe.Version = nil // targets has the versions
			st, _, reason := s.planFileEdit(fe, editBase{writes: p.writes, targets: targets, label: op.label()}, fx)
			if reason != "" {
				return nil, reason
			}
			steps = append(steps, st)
		}
		return steps, ""
	}
	refuse := func(s *State, reason string) {
		s.dropMove(op)
		s.notice = pathBase(op.from) + " was not moved: " + reason
	}
	steps, reason := plan(s)
	if reason != "" {
		refuse(s, reason)
		return
	}
	op.mend.edit, op.mend.targets = edit, targets
	s.fileOp = op
	look := changeWrite{limit: s.deps.undoLimit, large: op.mend.large, allowed: s.readOnlyAllowed(steps)}
	type looked struct {
		stale []string
		ask   errAskFirst
	}
	flatte.Latest(fx, "files.imports", func(context.Context) (looked, error) {
		stale, staged := stagedSteps(steps)
		return looked{stale, look.askFirst(staged)}, nil
	}, func(s *State, now looked, _ error) {
		if s.fileOp != op || op.running {
			return
		}
		// Whatever can refuse the changes does so here, before the file moves.
		_, reason := plan(s)
		switch h := s.shared(); {
		case reason != "":
		case len(now.stale) > 0:
			reason = filepath.Base(now.stale[0]) + " changed on disk meanwhile"
		case h.writing != "":
			reason = h.writing + " is still being written; try again"
		case !s.canMoveNow(op):
			s.dropMove(op)
			return
		case p.unasked && !s.stillAt(op) && (now.ask.size > 0 || len(now.ask.readOnly) > 0):
			p.unasked = false
			s.askMove(p)
			return
		case now.ask.size > 0 || len(now.ask.readOnly) > 0:
			s.askToMove(p, now.ask, fx)
			return
		default:
			s.runTreeOperation(op, fx)
			return
		}
		refuse(s, reason)
	})
}

// askToMove asks about changes that need the user's word (errAskFirst), and
// looks at the files again after it.
func (s *State) askToMove(p *renamePreviewState, ask errAskFirst, fx flatte.Effects[State]) {
	op := p.moving
	s.dropMove(op)
	s.alert(fx, "change.askFirst", ask.dialog(op.label()), func(s *State, button int, err error) {
		if err != nil || button != 0 {
			s.notice = pathBase(op.from) + " was not moved: " + ask.Error()
			return
		}
		for _, disk := range ask.readOnly {
			s.shared().allowReadOnly(disk)
		}
		op.mend.readOnly = append(op.mend.readOnly, ask.readOnly...)
		op.mend.large = op.mend.large || ask.size > 0
		s.applyMove(p, fx)
	})
}

// mendImports makes the changes of the move op, which m tells of, in the
// files, and keeps both as one change for Undo.
func (s *State) mendImports(op *treeOperation, m *fileMove, fx flatte.Effects[State]) {
	mend := op.mend
	if mend == nil {
		return // Undo's own move
	}
	set := &changeSet{name: op.label(), move: &movedPath{from: m.from, to: m.to, made: op.made}}
	done := func(s *State, steps []changeStep, missed string) {
		s.shared().keepChange(set, s.deps.undoLimit)
		if len(steps) > 0 {
			s.notice = changeNotice(set.name, steps, nil)
		}
		switch {
		case missed == "":
			if len(steps) == 0 && op.verb() == "Move" { // a drag may have been a slip
				s.notice = "Moved " + pathBase(op.from) + " → " + op.target()
			}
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
	back := func(s *State, reason string) { // the user agreed to both or none
		set.files = nil
		s.moveBack(set, fx, func(s *State, why string) {
			if why != "" {
				done(s, nil, reason)
				return
			}
			s.notice = pathBase(op.from) + " was not moved: " + reason
		})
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
			back(s, reason)
			return
		}
		steps, set.files = append(steps, st), append(set.files, file)
	}
	for _, disk := range mend.readOnly {
		s.shared().allowReadOnly(m.disk(disk)) // under its name now
	}
	s.runStepsOf(set.name, steps, mend.large, fx, func(s *State, err error) {
		if err != nil {
			back(s, err.Error())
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
	made     []string // the folders made for where it is, by absolute path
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
	for i, dir := range m.made {
		m.made[i] = move.disk(dir)
	}
}

// movedBack is the operation that puts what set moved where it was (Redo:
// where it went), and why there is none.
func (s *State) movedBack(set *changeSet) (op *treeOperation, reason string) {
	from, to := set.move.now(), set.move.other()
	op = &treeOperation{kind: treeRename, stateRoot: s.root, root: s.rootAbs()}
	rel, ok := within(op.root, from)
	if f := s.folderOf(from); !ok && f != nil {
		op.root = f.path
		rel, ok = within(op.root, from)
	}
	next, inside := within(op.root, to)
	switch {
	case !ok || !inside:
		return nil, filepath.Base(from) + " is in another workspace"
	case s.fileOp != nil:
		return nil, s.fileOpWords()
	case s.scanning:
		return nil, "Files are still scanning"
	}
	op.from, op.to = filepath.ToSlash(rel), filepath.ToSlash(next)
	op.folder, op.clear = pathParent(op.to), set.move.made
	return op, ""
}

// blocked is why op, of movedBack, cannot be done on disk ("": it can). It
// runs off the loop.
func (op *treeOperation) blocked() string {
	from, to := op.path(op.from), op.path(op.to)
	at, err := os.Lstat(from)
	if err != nil {
		return filepath.Base(from) + " is gone"
	}
	if there, err := os.Lstat(to); err == nil && !os.SameFile(at, there) {
		return filepath.Base(to) + " is there again"
	}
	return ""
}

// moveBack puts what set moved where it was (Redo: where it went); done
// hears why it could not ("": it did).
func (s *State) moveBack(set *changeSet, fx flatte.Effects[State], done func(s *State, reason string)) {
	from, to, undoing := set.move.now(), set.move.other(), !set.move.undone
	op, reason := s.movedBack(set)
	if reason != "" {
		done(s, reason)
		return
	}
	op.done = func(s *State, err error) {
		if err != nil {
			done(s, fileOperationNotice(treeRename, err))
			return
		}
		if undoing { // by the names from before: this very move was followed too
			set.move = &movedPath{from: to, to: from, undone: true, made: op.made}
		} else {
			set.move = &movedPath{from: from, to: to, made: op.made}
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
