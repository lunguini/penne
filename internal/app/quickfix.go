package app

import (
	"cmp"
	"context"
	"errors"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/workspace"
)

// Quick fixes: Edit ▸ Show Quick Fixes (⌥↩) asks the file's language
// server for its code actions at the caret or selection, with the
// problems there, and lists them at the caret with Penne's own
// (penneFixes) after them; choosing one applies its edit (each open file
// one undo step, files no tab has written on disk) and runs its command.

const (
	idQuickFix        = "quickfix"
	idQuickFixCaret   = "quickfix.caret" // the caret's cell, the list's anchor
	idQuickFixBulb    = "quickfix.bulb"  // the gutter's light bulb on the caret's line
	quickFixRowPrefix = "quickfix.row:"
	quickFixRows      = 10 // the most rows shown; more scroll
)

// quickFixTimeout bounds asking the server for actions, resolving one,
// and the chords' requests (Reformat, Rename, Parameter Info).
const quickFixTimeout = 5 * time.Second

// quickFix is the list's state, its one write site this file: the file,
// pane and text it was asked for, and the actions.
type quickFix struct {
	open       bool
	pending    bool // asked; the list shows once the answer lands
	seq        uint64
	path       string
	pane       int
	version    uint64 // the document's version when asked: an edit closes the list
	writes     uint64 // hub.writes then
	caret      buffer.Pos
	sels       []editor.Sel // a selection's anchor matters as well as the caret
	actions    []fixAction
	ask        actionAsk // what was asked for: quick fixes, or refactors (refactor.go)
	listScroll           // the selected action, the first row shown

	forSnapshot bool // the offscreen snapshot shows the list (QuickFixesForSnapshot)
}

// fixAction is one entry of the list: a server's action, or one of
// Penne's own, which runs on the loop.
type fixAction struct {
	title    string
	icon     layout.IconName
	disabled string // why it cannot be applied now ("": it can)
	code     bool   // the title is code
	more     bool   // a source action, listed under moreActions after the fixes
	after    bool   // Penne's, listed after the server's fixes: they may know better
	server   *lsp.CodeAction
	run      func(*State, flatte.Effects[State])
}

// penneFixes are Penne's own actions for a file, asked each time the list
// opens; their entries follow the server's. Add a source here.
// (A function, not a variable: a fix's run reaches back here through
// the commands, an initialization cycle for a variable.)
func penneFixes() []func(*State, *openFile) []fixAction {
	return []func(*State, *openFile) []fixAction{
		(*State).serverInstallFixes,
		(*State).unusedImportFixes,
	}
}

// askQuickFixes asks for the actions at the current file's caret or
// selection: the server's off the loop, Penne's at once.
func (s *State) askQuickFixes(fx flatte.Effects[State]) {
	s.askActions(quickFixAsk, fx)
}

// askActions asks for the actions ask wants at the current file's caret
// or selection: the server's off the loop, Penne's (when it wants them)
// at once.
func (s *State) askActions(ask actionAsk, fx flatte.Effects[State]) {
	f := s.currentFile()
	if !f.ready() || s.focused() != PaneEditor {
		return
	}
	s.closeCompletion()
	seq, own := s.openQuickFix(f, ask)
	svc := s.servingService(f.openFile)
	if svc == nil && !ask.generate {
		s.quickFixesAnswered(seq, nil, own, nil, fx)
		return
	}
	var service *lsp.Service
	var query lsp.CodeActionQuery
	if svc != nil {
		s.syncLanguageText(svc, f.openFile)
		query, service = s.codeActionQuery(f.openFile, f.doc), svc.service
		query.Only = ask.only
	}
	missing := func() []fixAction { return nil }
	if ask.penne || ask.generate {
		missing = s.missingFixes(f.openFile)
	}
	untested := func() []fixAction { return nil }
	if ask.generate {
		untested = s.untested(f)
	}
	flatte.Latest(fx, "quickfix", func(ctx context.Context) ([]lsp.CodeAction, error) {
		ctx, cancel := context.WithTimeout(ctx, quickFixTimeout)
		defer cancel()
		own = append(append(own, missing()...), untested()...)
		if service == nil {
			return nil, nil
		}
		return service.CodeActions(ctx, query)
	}, func(s *State, actions []lsp.CodeAction, err error) {
		s.quickFixesAnswered(seq, actions, own, err, fx)
	})
}

// openQuickFix opens the list, waiting, for f's caret, and asks Penne's
// own sources when ask wants them; it returns the request's number and
// their actions.
func (s *State) openQuickFix(f *paneFileView, ask actionAsk) (uint64, []fixAction) {
	q := &s.quickFix
	sels, _ := f.doc.Sels()
	*q = quickFix{seq: q.seq + 1, open: true, pending: true, path: f.path, pane: s.pane, version: f.doc.Version(), writes: s.shared().writes, caret: f.doc.Cursor(), sels: sels, ask: ask, forSnapshot: q.forSnapshot}
	var own []fixAction
	if ask.penne {
		for _, source := range penneFixes() {
			own = append(own, source(s, f.openFile)...)
		}
	}
	return q.seq, own
}

// QuickFixesForSnapshot makes the offscreen snapshot show the quick fixes
// at the caret: LanguageSnapshot asks for them before it stops the server.
func (s *State) QuickFixesForSnapshot() { s.quickFix.forSnapshot = true }

// quickFixesNow is askQuickFixes without the loop's async, for the
// snapshot.
func (s *State) quickFixesNow(ctx context.Context) {
	f := s.currentFile()
	if !s.quickFix.forSnapshot || !f.ready() {
		return
	}
	seq, own := s.openQuickFix(f, quickFixAsk)
	var actions []lsp.CodeAction
	var err error
	if svc := s.servingService(f.openFile); svc != nil {
		own = append(own, s.missingFixes(f.openFile)()...)
		actions, err = svc.service.CodeActions(ctx, s.codeActionQuery(f.openFile, f.doc))
	}
	s.quickFixesAnswered(seq, actions, own, err, flatte.Effects[State]{})
}

// servingService is f's language service when it has f open, with the text
// shown (a stale tab's service has the disk's).
func (s *State) servingService(f *openFile) *languageService {
	if f == nil || f.lang == "" || f.stale() {
		return nil
	}
	if doc, open := s.servers.docs[f.path]; open && doc.file == f {
		return s.servers.services[doc.key]
	}
	return nil
}

// codeActionQuery asks about the selection, else the problem at the caret
// (or the first on its line, as Alt+Enter finds it anywhere on the line),
// else the caret; with the problems the range meets, where they are now.
func (s *State) codeActionQuery(f *openFile, v *editor.View) lsp.CodeActionQuery {
	text := v.Text()
	from, to, sel := v.Selection()
	cur := v.Cursor()
	if !sel {
		from, to = cur, cur
		if d, ok := f.diagnostics.at(cur.Line, cur.Col); ok && !f.diagnostics.covers(cur.Line, cur.Col) {
			from, to = buffer.Pos{Line: d.line, Col: d.from}, buffer.Pos{Line: d.line, Col: d.to}
		}
	}
	q := lsp.CodeActionQuery{URI: s.fileURI(f.path), Version: f.lspVersion, Range: lsp.Range{Start: lsp.TextPosition(text, from), End: lsp.TextPosition(text, to)}}
	for line := from.Line; line <= to.Line; line++ {
		for _, d := range f.diagnostics.line(line) {
			start, end := buffer.Pos{Line: d.line, Col: d.from}, buffer.Pos{Line: d.line, Col: d.to}
			if end.Less(from) || to.Less(start) {
				continue
			}
			item := d.src
			item.Range = lsp.Range{Start: lsp.TextPosition(text, start), End: lsp.TextPosition(text, end)}
			q.Diagnostics = append(q.Diagnostics, item)
		}
	}
	return q
}

// covers reports a problem covering byte column col of line i.
func (d *diagnostics) covers(i, col int) bool {
	_, ok := d.covering(i, col)
	return ok
}

// quickFixesAnswered folds request seq's answer: Penne's own fixes, then
// the server's of the kinds asked by fixTier (fixes, then Penne's that come
// after them, then refactors), then
// the rest under More Actions; disabled ones, listed for a refactoring
// asked for by name alone, last in each. Nothing to
// offer closes the list with a word; the one action of a request that
// applies at once (ask.apply) is chosen.
func (s *State) quickFixesAnswered(seq uint64, actions []lsp.CodeAction, own []fixAction, err error, fx flatte.Effects[State]) {
	q := &s.quickFix
	if !q.open || q.seq != seq {
		return
	}
	ask := q.ask
	actions = ask.kinds(actions)
	if len(ask.only) == 0 { // what cannot be done here is news only to who asked for a refactoring
		actions = slices.DeleteFunc(actions, func(a lsp.CodeAction) bool { return a.Disabled != "" })
	}
	problem := false
	if f := s.files[q.path]; f != nil {
		problem = len(f.diagnostics.line(q.caret.Line)) > 0
	}
	rank := func(a lsp.CodeAction) int {
		r := 2 * int(fixTier(a, problem))
		if a.Disabled != "" {
			r++
		}
		return r
	}
	slices.SortStableFunc(actions, func(a, b lsp.CodeAction) int { return cmp.Compare(rank(a), rank(b)) })
	list := make([]fixAction, 0, len(actions)+len(own))
	penne := func(after bool) {
		for _, a := range own {
			if a.after == after {
				list = append(list, a)
			}
		}
	}
	penne(false)
	fixes := slices.IndexFunc(actions, func(a lsp.CodeAction) bool { return fixTier(a, problem) > tierFix })
	for i := range actions {
		if i == fixes && !ask.generate {
			penne(true)
		}
		a := &actions[i]
		tier := fixTier(*a, problem)
		icon := layout.IconHammer
		if tier <= tierFix {
			icon = layout.IconLightBulb
		}
		list = append(list, fixAction{title: a.Title, icon: icon, disabled: a.Disabled, server: a, more: tier == tierMore && !ask.generate})
	}
	if fixes < 0 || ask.generate {
		penne(true)
	}
	if len(list) == 0 {
		s.closeQuickFix()
		s.notice = cmp.Or(ask.none, "No quick fixes here")
		if err != nil && !errors.Is(err, lsp.ErrCodeActionsUnsupported) && !errors.Is(err, context.Canceled) {
			s.notice += " (" + err.Error() + ")"
		}
		return
	}
	q.actions, q.pending = list, false
	if q.ask.apply && len(list) == 1 && list[0].disabled == "" {
		s.chooseQuickFix(0, fx)
	}
}

// actionTier is where a server's action is listed.
type actionTier int

const (
	tierPreferred actionTier = iota // the server's own pick
	tierFix                         // a quick fix, or a whole-file fix of a problem on the caret's line
	tierRefactor                    // a refactor of the code at hand
	tierMore                        // the rest, under More Actions: other source actions, documentation, unknown kinds
)

// fixTier ranks a: organizing imports and fixing all count as fixes when
// the caret's line has a problem (problem), which they likely fix.
func fixTier(a lsp.CodeAction, problem bool) actionTier {
	switch {
	case a.Preferred:
		return tierPreferred
	case a.QuickFix():
		return tierFix
	case problem && (a.Kind == string(protocol.CodeActionKindSourceOrganizeImports) || a.Kind == string(protocol.CodeActionKindSourceFixAll)):
		return tierFix
	case kindUnder(a.Kind, protocol.CodeActionKindRefactor):
		return tierRefactor
	}
	return tierMore
}

func (s *State) closeQuickFix() {
	s.quickFix = quickFix{seq: s.quickFix.seq, forSnapshot: s.quickFix.forSnapshot}
}

// followQuickFix closes the list once what it was asked for is gone: the
// text edited, the caret moved, another file, pane or focus.
func (s *State) followQuickFix() {
	q := &s.quickFix
	if !q.open {
		return
	}
	f := s.currentFile()
	if !f.ready() {
		s.closeQuickFix()
		return
	}
	sels, _ := f.doc.Sels()
	if f.path != q.path || s.pane != q.pane || s.focused() != PaneEditor || s.activeOverlay() != overlayNone ||
		f.doc.Version() != q.version || f.doc.Cursor() != q.caret || !slices.Equal(sels, q.sels) {
		s.closeQuickFix()
	}
}

// quickFixKey is a key the open list takes: moving, choosing, closing.
// Others close it and go on to the editor.
func (s *State) quickFixKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	q := &s.quickFix
	if !q.open {
		return false
	}
	switch {
	case k.Key == flatte.KeyEscape && k.Mod == 0:
		s.closeQuickFix()
	case q.pending:
		return false // nothing shown yet: the keys are the editor's (and moving closes it)
	case k.Key == flatte.KeyUp && k.Mod == 0:
		s.moveQuickFix(-1)
	case k.Key == flatte.KeyDown && k.Mod == 0:
		s.moveQuickFix(1)
	case k.Key == flatte.KeyPageUp && k.Mod == 0, k.Key == flatte.KeyHome && k.Mod == 0:
		s.moveQuickFix(-len(q.actions))
	case k.Key == flatte.KeyPageDown && k.Mod == 0, k.Key == flatte.KeyEnd && k.Mod == 0:
		s.moveQuickFix(len(q.actions))
	case k.Key == flatte.KeyEnter && k.Mod == 0, k.Key == flatte.KeyTab && k.Mod == 0:
		s.chooseQuickFix(q.cursor, fx)
	default:
		if n := int(k.Rune - '1'); k.Key == flatte.KeyCharacter && k.Mod == 0 && n >= 0 && n < min(9, len(q.actions)) {
			s.chooseQuickFix(n, fx) // a row's number chooses it, as IntelliJ's list does
			return true
		}
		s.closeQuickFix()
		return false
	}
	return true
}

func (s *State) moveQuickFix(n int) {
	q := &s.quickFix
	q.move(n, len(q.actions))
	q.reveal(q.cursor, quickFixRows)
}

// quickFixMouse chooses a row pressed, scrolls the rows by the wheel over
// them and closes the list on a press anywhere else. It reports whether
// the list took the event.
func (s *State) quickFixMouse(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	q := &s.quickFix
	if m.Action == flatte.MousePress && m.Target == idQuickFixBulb && s.quickFixBulb() {
		if q.open { // a second press closes the list
			s.closeQuickFix()
		} else {
			s.askQuickFixes(fx)
		}
		return true
	}
	if !q.open || q.pending || m.Action != flatte.MousePress {
		return false
	}
	if over := m.Target == idQuickFix || strings.HasPrefix(m.Target, quickFixRowPrefix); over && q.wheel(m, len(q.actions), quickFixRows) {
		return true
	}
	if i, ok := strings.CutPrefix(m.Target, quickFixRowPrefix); ok {
		if n, err := strconv.Atoi(i); err == nil {
			s.chooseQuickFix(n, fx)
		}
		return true
	}
	if m.Target == idQuickFix {
		return true
	}
	s.closeQuickFix()
	return false
}

// chooseQuickFix applies action i: Penne's runs; a server's is resolved
// when it needs to be, then its edit is applied and its command run.
func (s *State) chooseQuickFix(i int, fx flatte.Effects[State]) {
	q := &s.quickFix
	if i < 0 || i >= len(q.actions) {
		return
	}
	a, f := q.actions[i], s.files[q.path]
	base := editBase{file: f, version: q.version, writes: q.writes}
	if a.disabled != "" {
		s.notice = a.title + ": " + a.disabled
		s.closeQuickFix()
		return
	}
	s.closeQuickFix()
	if a.run != nil {
		a.run(s, fx)
		return
	}
	svc := s.servingService(f)
	if svc == nil || a.server == nil {
		s.notice = "The language server stopped: " + a.title + " was not applied"
		return
	}
	s.resolveAndApply(svc, *a.server, base, fx)
}

// resolveAndApply applies a server's action to the text it was asked
// about (base): its edit, then its command; one without either
// is resolved first.
func (s *State) resolveAndApply(svc *languageService, a lsp.CodeAction, base editBase, fx flatte.Effects[State]) {
	if a.Edit != nil || a.Command != nil {
		s.applyCodeAction(svc, a, base, fx)
		return
	}
	service := svc.service
	flatte.Go(fx, "quickfix.resolve", func(ctx context.Context) (lsp.CodeAction, error) {
		ctx, cancel := context.WithTimeout(ctx, quickFixTimeout)
		defer cancel()
		return service.ResolveCodeAction(ctx, a)
	}, func(s *State, resolved lsp.CodeAction, err error) {
		if err != nil {
			s.notice = a.Title + ": " + err.Error()
			return
		}
		resolved.Kind = cmp.Or(resolved.Kind, a.Kind)
		s.applyCodeAction(svc, resolved, base, fx)
	})
}

// applyCodeAction applies a server's action to the text it was asked
// about (base): its edit, then its command.
func (s *State) applyCodeAction(svc *languageService, a lsp.CodeAction, base editBase, fx flatte.Effects[State]) {
	base.label = a.Title
	if a.Edit == nil && a.Command == nil {
		s.notice = a.Title + ": the server gave nothing to do"
		return
	}
	command := func(s *State, applied bool, reason string) {
		if !applied {
			s.notice = a.Title + " was not applied: " + reason
			return
		}
		if a.Command == nil {
			return
		}
		// A plain goroutine, not flatte.Go: the server asks for its edit
		// while the command runs, and that request needs the loop (a test
		// driver's Settle would wait on Go work first).
		cmd, service, ctx := *a.Command, svc.service, fx.Ctx()
		base.writes = s.shared().writes // the edit before the command is the action's own
		run := &commandRun{action: a, base: base}
		s.running = run
		go func() {
			err := service.ExecuteCommand(ctx, cmd)
			fx.Send(flatte.Named("quickfix.command", func(s *State) {
				if s.running == run {
					s.running = nil
				}
				if err != nil {
					s.notice = a.Title + ": " + err.Error()
				}
			}))
		}()
	}
	if a.Edit == nil {
		command(s, true, "")
		return
	}
	if isInlining(a.Kind) {
		s.applyInline(svc, a, base, fx, command)
		return
	}
	s.applyActionEdit(a, *a.Edit, base, fx, command)
}

// commandRun is an action's command while the server runs it: the edits it
// asks for meanwhile are the action's.
type commandRun struct {
	action lsp.CodeAction
	base   editBase
}

// applyActionEdit applies the edit of action a, made for origin. An
// extraction's new name is then the user's to type (extract.go).
func (s *State) applyActionEdit(a lsp.CodeAction, edit lsp.WorkspaceEdit, base editBase, fx flatte.Effects[State], done func(*State, bool, string)) {
	origin := base.file
	if !isExtraction(a.Kind) || origin == nil || origin.doc.Version() != base.version {
		s.applyWorkspaceEdit(edit, base, fx, done)
		return
	}
	before := origin.doc.Text()
	edit, x, ok := s.planExtraction(a, edit, origin)
	s.applyWorkspaceEdit(edit, base, fx, func(s *State, applied bool, reason string) {
		if applied && ok {
			s.startNaming(x, before)
		}
		done(s, applied, reason)
	})
}

// editBase is the text an edit was computed for: a file's document at a
// version (zero: any file's text as the server last had it).
type editBase struct {
	file    *openFile
	version uint64
	writes  uint64 // hub.writes when it was asked for: a file Penne wrote since has another text
	targets map[string]editExpectation
	label   string // what the edit is, for Undo and the versions the local history keeps ("": a quick fix)
}

// askedOf is the base of an edit asked for now, for f as it is.
func (s *State) askedOf(f *openFile, label string) editBase {
	return editBase{file: f, version: f.doc.Version(), writes: s.shared().writes, label: label}
}

type editExpectation struct {
	open        *openFile
	version     uint64
	disk        bool
	diskVersion workspace.Version
	diskTarget  workspace.FileTarget
}

// applyWorkspaceEdit applies a server's edit. One to an open file alone is
// one undo step in it, saved when the user saves. Any other is a change
// across files (changeset.go): the files no tab has and the open ones
// without unsaved edits are written together, those with unsaved edits
// change in their editors, all or none; Undo takes all of it back. An edit
// made for another text than a file has now is refused whole. done hears
// the outcome once it is all done.
func (s *State) applyWorkspaceEdit(e lsp.WorkspaceEdit, base editBase, fx flatte.Effects[State], done func(*State, bool, string)) {
	steps := make([]changeStep, 0, len(e.Files))
	set := &changeSet{name: cmp.Or(base.label, "Quick Fix")}
	for _, fe := range e.Files {
		st, file, reason := s.planFileEdit(fe, base, fx)
		if reason != "" {
			done(s, false, reason)
			return
		}
		steps, set.files = append(steps, st), append(set.files, file)
	}
	if len(steps) == 0 {
		done(s, true, "")
		return
	}
	if len(steps) == 1 && steps[0].win.s == s && s.files[steps[0].file.path] == steps[0].file {
		steps[0].disk = nil // the one file in front: as if it were typed
		s.landSteps(set.name, steps, nil, fx)
		done(s, true, "")
		return
	}
	s.runSteps(set.name, steps, fx, func(s *State, err error) {
		if err != nil {
			done(s, false, err.Error())
			return
		}
		for i, c := range set.files {
			c.landed(steps[i])
		}
		s.shared().keepChange(set, s.deps.undoLimit)
		s.notice = changeNotice(set.name, steps, nil)
		done(s, true, "")
	})
}

// planFileEdit is fe as a step of a change across files, and the file's
// two texts; reason says why it cannot be made ("": it can).
func (s *State) planFileEdit(fe lsp.FileEdit, base editBase, fx flatte.Effects[State]) (st changeStep, file *changedFile, reason string) {
	path := s.uriPath(fe.URI)
	name := s.tabName(path)
	file = &changedFile{disk: s.diskPath(path)}
	st = changeStep{name: name, path: file.disk}
	own := s.files[path]
	expected, hasExpected := base.targets[path]
	switch {
	case !hasExpected:
	case expected.open == nil && own != nil:
		return st, file, name + " opened while the rename was being reviewed"
	case expected.open != nil && own == nil:
		return st, file, name + " closed while the rename was being reviewed"
	case expected.open != nil && (own != expected.open || !own.ready() || own.doc.Version() != expected.version):
		return st, file, name + " changed while the rename was being reviewed"
	}
	w, f := hubWindow{s: s, fx: fx}, own
	if own == nil {
		w, f = s.windowFile(file.disk, fx)
	}
	if s.shared().wroteAt[file.disk] > base.writes && (f == nil || f.lspVersion == 0) { // an open one's version says it
		return st, file, name + " changed since the edit was computed"
	}
	if f == nil {
		edit := lspDiskEdit(file.disk, fe.Edits)
		if hasExpected {
			edit.expected, edit.expectedVersion, edit.expectedTarget = true, expected.diskVersion, expected.diskTarget
		}
		st.disk = &edit
		return st, file, ""
	}
	switch {
	case !f.ready():
		return st, file, name + " is not loaded"
	case own == nil && f.doc.Dirty():
		return st, file, name + " has unsaved edits in another window"
	}
	if stale := editStale(f, fe.Version, base); stale != "" {
		return st, file, name + " " + stale
	}
	text := f.doc.Text()
	reps := make([]editor.Replacement, 0, len(fe.Edits))
	for _, te := range fe.Edits {
		reps = append(reps, editor.Replacement{From: lsp.TextPos(text, te.Range.Start), To: lsp.TextPos(text, te.Range.End), Text: te.NewText})
	}
	file.before, file.beforeVer, file.newFinal = text, f.doc.Version(), f.newFinal
	st.win, st.file, st.version = w, f, f.doc.Version()
	st.edit = func(w hubWindow, f *openFile) { w.s.replaceInFile(f, reps, w.fx) }
	if f.savedWith() {
		st.disk = w.s.saveEdit(f, applyTextEdits(text, fe.Edits))
	}
	return st, file, ""
}

// replaceInFile makes reps in f as one undo step; its carets stay where
// they are, moved with the text.
func (s *State) replaceInFile(f *openFile, reps []editor.Replacement, fx flatte.Effects[State]) {
	v := s.viewForFile(f)
	sels, _ := v.Sels()
	own := make([]editor.Replacement, len(sels))
	for i, sel := range sels {
		own[i] = editor.Replacement{From: sel.Cursor, To: sel.Cursor}
	}
	s.afterFileEdit(f, v.ReplaceEach(own, reps), fx)
}

// editStale says why f's text is not what an edit was made for ("": it
// is): another version than the edit names, edits the server has not
// been told of, or the origin's edits since it asked.
func editStale(f *openFile, version *int32, base editBase) string {
	switch {
	case f.stale():
		return "changed on disk: choose its version first"
	case version != nil && *version != f.lspVersion:
		return "changed since the server looked"
	case f.lspVersion != 0 && f.lspDocVersion != f.doc.Version():
		return "changed since the server looked"
	case base.file == f && base.version != f.doc.Version():
		return "changed since the fix was asked for"
	}
	return ""
}

// uriPath is the path s.files knows a server's URI by: relative to the
// workspace inside it, absolute outside.
func (s *State) uriPath(u string) string {
	abs := uri.URI(u).FsPath()
	if rel, ok := within(s.rootAbs(), abs); ok {
		return rel
	}
	return abs
}

// applyEditRequest answers a server asking for an edit (as a command
// runs): applied against the text it last had.
func (s *State) applyEditRequest(e lsp.Event, fx flatte.Effects[State]) {
	base := editBase{label: "Language Server Edit", writes: s.shared().writes}
	var action lsp.CodeAction
	if run := s.running; run != nil {
		action, base.label, base.writes = run.action, run.action.Title, run.base.writes
		if run.base.file.doc.Version() == run.base.version {
			base.file, base.version = run.base.file, run.base.version
		}
	}
	run := s.running
	s.applyActionEdit(action, e.Edit, base, fx, func(s *State, applied bool, reason string) {
		if applied && run != nil {
			run.base.writes = s.shared().writes // the command's next edit is made on this one
		}
		if !applied {
			s.notice = "The language server's edit was not applied: " + reason
		}
		e.Reply(applied, reason)
	})
}

// serverInstallFixes offers what a missing language server needs: its
// install command run in a terminal, or, once it is there, starting it.
func (s *State) serverInstallFixes(f *openFile) []fixAction {
	lang := f.lang
	server, ok := s.languageServerFor(lang)
	if !ok {
		return nil
	}
	if name := server.Command; name != "" && !s.userLanguageServer(lang) && s.installs.failed[name] != nil {
		return []fixAction{{title: "Retry installing " + name, icon: layout.IconRepeat, run: func(s *State, fx flatte.Effects[State]) {
			s.retryServer(name, fx)
		}}}
	}
	if !s.servers.missing[s.serverLang(lang)] {
		return nil
	}
	name := syntax.DisplayName(lang)
	if _, found := s.deps.lspFind(server.Command); found {
		return []fixAction{{title: "Start the " + name + " language server", icon: layout.IconPlay, run: func(s *State, _ flatte.Effects[State]) {
			s.restartServers(server.Command) // the sync after this event starts it
		}}}
	}
	var fixes []fixAction
	if r, ok := s.serverRecipe(server.Command); ok && !s.userLanguageServer(lang) {
		name := server.Command
		fixes = append(fixes, fixAction{title: "Download " + name + " " + r.Version + " into Penne", icon: layout.IconArrowDown, run: func(s *State, fx flatte.Effects[State]) {
			s.retryServer(name, fx)
		}})
	}
	if server.Install == "" {
		return fixes
	}
	return append(fixes, fixAction{title: "Install " + server.Command + ": " + server.Install, icon: layout.IconTerminal, run: func(s *State, fx flatte.Effects[State]) {
		s.runAgentIn(s.rootAbs(), "install "+server.Command, server.Install, fx)
		s.notice = "Once it is installed, " + s.chord(mQuickFix) + " starts the " + name + " language server"
	}})
}

// moreActions captions the source actions, under the fixes.
const moreActions = "More Actions"

// quickFixView is the open list: a mark over the caret's cell (its anchor)
// and the actions under it; nil while there is nothing to show.
func (s *State) quickFixView(g bool) []layout.Node {
	q := &s.quickFix
	if !q.open || q.pending || len(q.actions) == 0 || s.activeOverlay() != overlayNone {
		return nil
	}
	v := s.paneView(s.pane)
	x, y, _, ok := v.caretPoint(g)
	if !ok {
		return nil
	}
	mark := v.pointAnchor(idQuickFixCaret, x, y)
	end := min(q.top+quickFixRows, len(q.actions))
	rows := make([]kit.ListRow, 0, end-q.top)
	for i := q.top; i < end; i++ {
		a := q.actions[i]
		row := kit.ListRow{
			ID: quickFixRowPrefix + strconv.Itoa(i), Icon: a.icon, Title: a.title, Code: a.code, Meta: a.disabled,
			Selected: i == q.cursor, Active: true, Disabled: a.disabled != "",
		}
		if a.more {
			row.Group = moreActions
		}
		if i == 0 && row.Group == "" {
			row.Group = q.ask.caption // the list's title, as IntelliJ's Refactor This has
		}
		rows = append(rows, row)
	}
	// As wide as the titles in the window's font (no Width).
	panel := kit.Popover{ID: idQuickFix, Anchor: idQuickFixCaret, Rows: rows}.Layout()
	return []layout.Node{mark, panel}
}

// quickFixBulb reports whether the gutter shows its light bulb: the
// editor is focused and the caret's line (not a folded one) has a problem, which is what
// asking for quick fixes there would be about. It needs no request, so
// moving the caret costs nothing.
func (s *State) quickFixBulb() bool {
	f := s.currentFile()
	if !f.ready() || s.focused() != PaneEditor || s.activeOverlay() != overlayNone {
		return false
	}
	line := f.doc.Cursor().Line
	if _, folded := f.doc.FoldAt(line); folded { // the fold's chevron keeps the cell
		return false
	}
	return len(f.diagnostics.line(line)) > 0
}

// quickFixBulbView is the gutter's light bulb over the caret line's mark
// cell (two cells wide, so a terminal's emoji fits); nil when there is
// none to show.
func (s *State) quickFixBulbView(g bool) []layout.Node {
	if !s.quickFixBulb() {
		return nil
	}
	v := s.paneView(s.pane)
	_, y, _, ok := v.caretPoint(g)
	if !ok {
		return nil
	}
	x := 0.0
	if !s.settings.cfg.Editor.HideLineNumbers {
		x = float64(s.gutterCols(v.file.doc.Lines()) - 3)
	}
	return []layout.Node{layout.Col{
		NodeBase: layout.NodeBase{
			ID: idQuickFixBulb, Overlay: true, Anchor: v.id(idEditorBody), At: &layout.Point{X: x, Y: y},
			W: layout.Fixed(2), H: layout.Fixed(1), NoPadding: true, Tooltip: "Quick fixes",
			Box: layout.Box{Background: color.Transparent, Interactive: true},
		},
		Children: []layout.Node{kit.Icon(layout.IconLightBulb, layout.ColorWarning)},
	}}
}
