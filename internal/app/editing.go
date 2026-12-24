package app

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"slices"
	"strconv"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// openFile is one file loaded into the editor, as one window has it: its
// name there (path), whose file it is, and the document. Open files stay in
// State.files while the window is open, so switching files never loses
// edits. The document (fileDoc) is the file's for every window: a file open
// in two windows is one text, one undo history, one save state (shareddocs.go).
type openFile struct {
	*fileDoc
	move   *pathOp     // the barrier between its saves and a rename or delete
	path   string      // "" for the empty placeholder (nothing open)
	origin vcs.Origin  // set for a file that is not the workspace's own
	asked  place       // the position it was last opened at
	marks  changeMarks // its changes since HEAD, marked in the gutter (changemarks.go)

	// closeAfterSave: "Save" was chosen when closing its tab in the pane
	// of this view ID (0: none); the tab closes once the save lands, if
	// that pane is still the active one.
	closeAfterSave int
}

// fileDoc is an open file's document and what is known of it: one per
// file on disk, whichever windows have it open.
type fileDoc struct {
	doc       editor.Doc
	newFinal  bool           // give a recovered buffer without a disk file a final newline
	colors    *syntax.Colors // highlighting, per chunk; nil for plain text
	live      *liveDoc       // Markdown shown live (livemd); nil for other files
	coloring  bool           // a highlighting pass is running for this file
	lang      string
	structure structureCache
	err       error // load error
	loading   bool

	ver    workspace.Version    // what the buffer was read from or saved as
	target workspace.FileTarget // where the path resolved when opened
	disk   *diskChange          // the file on disk is another version now

	saving     bool
	formatting bool // being formatted for a save (formatsave.go)
	saveErr    error
	roSaved    bool // "Save" answered for this read-only file: its saves go ahead (readonly.go)
	roRefused  bool // its question was cancelled: an auto-save of it does not ask again

	// The language server's view of the file (lsp.go): the version it was
	// last told and what it said about the text: diagnostics and semantic
	// tokens, which move with edits.
	lspVersion    int32          // 0: the server does not have it open
	lspDocVersion uint64         // the doc version that was
	lspDisk       *buffer.Text   // or the disk's text it was given in the doc's place (serverText)
	outdated      bool           // stale, as holdStale last saw it
	diagnostics   diagnostics    // for lspVersion's text
	tokens        semanticTokens // as the server answered for the visible lines
	inlays        inlayHints     // the server's inlay hints for the lines it was asked about (inlay.go)
	blame         fileBlame      // who last changed each line (blame.go)

	// large: the text is past a limit of large-file mode (largefile.go);
	// largeOn: its features were turned on anyway.
	large, largeOn bool
}

// fileAt is path as a window opens it, with a document of its own until
// it loads: loading (or a page, or "" for nothing open).
func fileAt(path string) *openFile { return &openFile{fileDoc: &fileDoc{}, path: path} }

// loadingFile is path while it loads.
func loadingFile(path string) *openFile {
	f := fileAt(path)
	f.loading = true
	return f
}

// failedFile is path that did not load.
func failedFile(path string, err error) *openFile {
	f := fileAt(path)
	f.err = err
	return f
}

// ready reports a file that loaded and can be edited (false for no file:
// a tab whose file has no entry yet).
func (f *openFile) ready() bool {
	return f != nil && f.path != "" && !isPage(f.path) && !f.loading && f.err == nil && f.doc.Valid() // Settings and diffs are no file
}

// loaded is a file read off the loop: its text, chunked for coloring,
// with the chunks at the top already highlighted.
type loaded struct {
	file   workspace.File
	text   buffer.Text
	lang   string
	colors *syntax.Colors
	large  bool       // past a limit of large-file mode: no colors
	origin vcs.Origin // not the workspace's own file: whose it is
}

// passLines is about how many lines one highlighting pass parses (~15 ms),
// so colors for an edit never wait long behind a pass already running.
const passLines = 600

// loadFile reads path and builds its text and colors, highlighting the
// first screen; the rest follows in background passes (all of a typical
// file, the chunks near the view in a huge one). Highlighting is best
// effort: an unknown language opens as plain text.
func loadFile(ctx context.Context, root, path, lang string) (loaded, error) {
	f, err := readIn(root, path)
	if err != nil {
		return loaded{}, err
	}
	l := loaded{file: f, text: buffer.NewFile(f.Lines, f.CRLF, f.FinalNewline, f.AlternateEndings), lang: lang, origin: originIn(ctx, root, path)}
	if l.large = largeText(l.text); !l.large {
		l.colors = colorsFor(path, l.text, lang)
	}
	if l.colors != nil {
		jobs := l.colors.Want(0, passLines)
		l.colors.Apply(jobs, syntax.RunJobsForLanguage(path, lang, jobs, nil))
	}
	return l, nil
}

func (l loaded) openFile(path string, err error, tabs editor.Tabs) *openFile {
	o := failedFile(path, err)
	if err != nil {
		return o
	}
	o.doc = editor.New(l.text)
	o.doc.SetTabs(tabs)
	o.ver, o.target = l.file.Version, l.file.Target
	o.newFinal = !o.ver.Known() && l.file.FinalNewline
	o.lang, o.colors, o.origin, o.large = l.lang, l.colors, l.origin, l.large
	return o
}

// open shows path in the editor: at once when it is already open, else
// after loading it.
func (s *State) open(path string, fx flatte.Effects[State]) {
	if path != s.currentFile().path {
		s.closeDiffSymbols(s.shownDiff())
	}
	s.focus.Select(int(PaneEditor))
	if isPage(path) { // Settings or a diff, not a file
		s.setCurrentFile(fileAt(path))
		return
	}
	s.remember(path)
	if f, ok := s.files[path]; ok && !f.loading && f.err == nil {
		s.setCurrentFile(f)
		return
	}
	f := loadingFile(path)
	s.setCurrentFile(f)
	delete(s.loadFailed, path)
	s.loadFile(path, fx)
}

// loadFile reads path off the loop into s.files, showing it if it is the
// shown file. The latest load of a path wins; loads of other paths go on.
func (s *State) loadFile(path string, fx flatte.Effects[State]) {
	root := s.root
	lang, _ := s.languageFor(path)
	flatte.Latest(fx, "file.load:"+path,
		func(ctx context.Context) (loaded, error) { return loadFile(ctx, root, path, lang) },
		func(s *State, l loaded, err error) {
			if s.root != root || !s.tabbed(path) {
				return // the workspace changed, or the tab closed, while it loaded
			}
			if f := s.files[path]; f != nil {
				if f.move != nil && f.move.moving.Load() {
					return // a rename or delete is taking this path elsewhere
				}
			}
			if errors.Is(err, fs.ErrNotExist) && s.command.fresh[path] {
				l, err = freshFile(lang), nil
				delete(s.command.fresh, path)
			}
			f := l.openFile(path, err, s.tabStops())
			if now := s.files[path]; now != nil && now.ready() && now.doc.Dirty() {
				f, err = now, nil // restored meanwhile, unsaved edits and all
			} else if err != nil {
				s.fileFailed(path) // retry on the next open
				delete(s.jumps, path)
				s.settleWaits(fx)
			}
			restoredView := false
			if err == nil {
				restoredView = s.fileLoaded(f, fx)
			}
			if s.currentFile().path == path {
				s.setCurrentFile(f)
				if !restoredView {
					s.ensureVisible()
				}
			}
			s.jump(f)
			if err == nil {
				s.colorize(f, fx)
			}
		})
}

// fileLoaded is the one fold of a file just read, by hand or restored
// (another window's document for it, when one has it open: shareddocs.go): it
// goes in s.files in the language now chosen for it, with the linters'
// problems, a view in every pane with its tab, any kept text and saved
// view, and its structure. It reports whether a saved view went back.
func (s *State) fileLoaded(f *openFile, fx flatte.Effects[State]) bool {
	if s.adoptShared(f) { // open in another window: its document, edits and all
		delete(s.restore.unsaved, f.path)
		s.files[f.path] = f
		s.seedProblems(f)
		s.ensureViewsForFile(f)
		restored := s.restoreView(f)
		s.syncStructure(fx)
		return restored
	}
	s.files[f.path] = f
	if current, _ := s.languageFor(f.path); current != f.lang {
		s.setFileLanguage(f, current, fx)
	}
	s.seedProblems(f)
	s.ensureViewsForFile(f)
	s.joinChanges(f)
	s.keepText(f.path, f.doc.Text(), f.newFinal, keptOpened, fx) // as read: the version an outside change is compared with
	s.applyKept(f)
	restored := s.restoreView(f)
	s.syncStructure(fx)
	return restored
}

// fileFailed forgets a file that did not load, so the next open retries;
// loadPanes leaves it.
func (s *State) fileFailed(path string) {
	delete(s.files, path)
	if s.loadFailed == nil {
		s.loadFailed = map[string]bool{}
	}
	s.loadFailed[path] = true
}

// primary reports the platform's command modifier: ⌘ in a window, Ctrl in
// a terminal (which has no ⌘).
func primary(k flatte.KeyEvent) bool {
	return k.Mod.Contains(flatte.ModSuper) || k.Mod.Contains(flatte.ModCtrl)
}

// primaryLetter is the primary modifier and a letter, in either
// case: an overlay's own chord (the quick open's ⌘P again), not a command's.
func primaryLetter(k flatte.KeyEvent, r rune) bool {
	return k.Key == flatte.KeyCharacter && primary(k) && (k.Rune == r || k.Rune == r-'a'+'A')
}

// editorKey edits the current file. It reports whether it used the key.
func (s *State) editorKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	f := s.currentFile()
	if !f.ready() {
		return false
	}
	d := f.doc
	page := max(s.editorRows-1, 1)
	tall := s.paneView(s.pane).tall()
	extend := k.Mod.Contains(flatte.ModShift)
	// The menu's chords (Find, Add Next Occurrence, Undo…) are the
	// registry's, run before this (shortcut).
	switch {
	case (k.Key == flatte.KeyUp || k.Key == flatte.KeyDown) && k.Mod.Contains(flatte.ModAlt) && primary(k):
		// ⌥⌘↑/↓ (Ctrl+Alt in a terminal) adds a cursor above or below.
		n := 1
		if k.Key == flatte.KeyUp {
			n = -1
		}
		if v := s.paneView(s.pane); v.live() { // by the text as shown
			d.AddCursorVerticalBy(n, v.rowX, func(line, x int) buffer.Pos { return v.atRowX(vrow{line, 0}, x) })
		} else {
			d.AddCursorVertical(n)
		}
	case k.Key == flatte.KeyUp && primary(k):
		d.SetCursor(buffer.Pos{}, extend)
	case k.Key == flatte.KeyDown && primary(k):
		d.SetCursor(buffer.Pos{Line: d.Lines() - 1, Col: len(d.Line(d.Lines() - 1))}, extend)
	case k.Key == flatte.KeyUp:
		s.vertical(-1, extend)
	case k.Key == flatte.KeyDown:
		s.vertical(1, extend)
	case k.Key == flatte.KeyPageUp && tall:
		s.pageTall(-1, extend)
	case k.Key == flatte.KeyPageDown && tall:
		s.pageTall(1, extend)
	case k.Key == flatte.KeyPageUp:
		s.vertical(-page, extend)
		s.scrollRows(-page)
	case k.Key == flatte.KeyPageDown:
		s.vertical(page, extend)
		s.scrollRows(page)
	// Word movement: ⌥←/→ in a window, Ctrl+←/→ or readline Alt+b/f in a
	// terminal; with Shift it extends the selection.
	case k.Key == flatte.KeyLeft && wordMod(k), altRune(k, 'b'):
		d.WordLeft(extend)
	case k.Key == flatte.KeyRight && wordMod(k), altRune(k, 'f'):
		d.WordRight(extend)
	case k.Key == flatte.KeyLeft && primary(k) && !wordMod(k):
		s.home(extend)
	case k.Key == flatte.KeyRight && primary(k) && !wordMod(k):
		s.end(extend)
	case k.Key == flatte.KeyBackspace && k.Mod == flatte.ModSuper|flatte.ModShift:
		// IntelliJ's last edit location, which Penne has not: it must not
		// delete to the line's start, as ⌘⌫ does.
	case s.settings.cfg.Keymap.Preset == "intellij" && k.Key == flatte.KeyCharacter && k.Mod&^flatte.ModShift == flatte.ModAlt && (k.Rune == ' ' || k.Rune == '\u00a0'):
		// Its quick definition: no space, breaking or not.
	case k.Key == flatte.KeyBackspace && k.Mod.Contains(flatte.ModSuper):
		if e, ok := d.DeleteToLineStart(); ok {
			s.afterEdit(e, fx)
		}
	case k.Key == flatte.KeyBackspace && wordMod(k):
		if e, ok := d.DeleteWordBackward(); ok {
			s.afterEdit(e, fx)
		}
	case k.Key == flatte.KeyDelete && wordMod(k):
		if e, ok := d.DeleteWordForward(); ok {
			s.afterEdit(e, fx)
		}
	case k.Key == flatte.KeyDelete && primary(k) && !wordMod(k):
		if e, ok := d.DeleteToLineEnd(); ok {
			s.afterEdit(e, fx)
		}
	case k.Key == flatte.KeyLeft:
		d.Left(extend)
	case k.Key == flatte.KeyRight:
		d.Right(extend)
	case k.Key == flatte.KeyHome:
		s.home(extend)
	case k.Key == flatte.KeyEnd:
		s.end(extend)
	case k.Key == flatte.KeyEnter:
		s.afterEdit(s.newline(d), fx)
	case k.Key == flatte.KeyTab && k.Mod == flatte.ModShift && multilineSelection(d):
		s.afterEdit(s.indentLines(d, true), fx)
	case k.Key == flatte.KeyTab && k.Mod == 0 && multilineSelection(d):
		s.afterEdit(s.indentLines(d, false), fx)
	case k.Key == flatte.KeyTab && k.Mod == 0 && s.settings.cfg.Editor.SpacesForTab:
		s.afterEdit(d.InsertSpacesToTab(), fx)
	case k.Key == flatte.KeyTab && k.Mod == 0:
		s.afterEdit(d.Insert("\t"), fx)
	case k.Key == flatte.KeyBackspace:
		if e, ok := s.backspace(f.openFile, d); ok {
			s.afterEdit(e, fx)
		}
	case k.Key == flatte.KeyDelete:
		if e, ok := d.Delete(); ok {
			s.afterEdit(e, fx)
		}
	case k.Key == flatte.KeyCharacter && !primary(k):
		if s.snippet == nil || !hasSelection(d) { // a closer after a stop is typed over, as anywhere
			if edit, wrapped := wrapSelectedPair(d, k.Rune, s.pairsFor(f.lang)); wrapped {
				s.afterEdit(edit, fx)
			} else {
				s.afterEdit(s.typeRune(f.openFile, d, k.Rune), fx)
			}
		} else {
			// A snippet stop is a placeholder for typed input, even when
			// that input is normally an auto-pair that wraps a selection.
			s.afterEdit(d.Insert(string(k.Rune)), fx)
		}
	default:
		return false
	}
	s.ensureVisible()
	return true
}

// afterEdit keeps highlight spans aligned with the edited lines (the
// edited lines lose their color until the new highlight lands) and asks for
// a fresh highlight off the loop.
func (s *State) afterEdit(e editor.Edit, fx flatte.Effects[State]) {
	s.afterFileEdit(s.currentFile().openFile, e, fx)
}

func (s *State) afterFileEdit(f *openFile, e editor.Edit, fx flatte.Effects[State]) {
	if e.Lines == 0 { // nothing changed
		return
	}
	if s.showsFile(f) {
		s.find.noteEdit(e)
	}
	if f.colors != nil {
		f.colors.Edit(f.doc.Text(), e.From, e.To+1, e.From+e.Lines)
	}
	f.tokens.edit(e)      // what the server said moves with the lines
	f.diagnostics.edit(e) // and stays on the edited lines until it says anew
	f.inlays.edit(e, f.doc.Text())
	f.blame.edit(e, f.doc.Text())
	s.syncChanges(fx)
	s.shiftNavigation(f.path, e)
	s.shiftBookmarks(f.path, e)
	s.shiftUsages(f.path, e)
	f.editedStructure(e)
	spliceLive(f, e)
	f.saveErr = nil
	s.keepTab(f.path) // an edited preview stays
	s.colorize(f, fx)
	s.noteEditForAutoSave(fx)
}

// editHistory is Undo and Redo in the current file. A step that is one of
// a change across files is taken in all of them, after asking.
func (s *State) editHistory(redo bool, fx flatte.Effects[State]) {
	if s.stepWholeChange(redo, fx) {
		return
	}
	f := s.currentFile().openFile
	s.stepHistory(f, redo, fx)
	s.joinChanges(f)
	s.ensureVisible()
}

// colorize starts a highlighting pass for f when one is wanted and none is
// running: the uncolored chunks nearest the view. Each pass, when it
// lands, starts the next, until nothing is wanted; scrolling and edits
// call it again. Results apply by chunk hash, so a pass that ran on text
// edited since still colors every chunk that did not change.
func (s *State) colorize(f *openFile, fx flatte.Effects[State]) {
	near := 0
	if s.showsFile(f) {
		near = s.activePane().scroll
	}
	s.colorizeAt(f, near+max(s.editorRows, 1)/2, fx)
}

// colorizeAt is colorize around line near (a diff's view of the file).
func (s *State) colorizeAt(f *openFile, near int, fx flatte.Effects[State]) {
	if f.colors == nil || f.coloring || !f.ready() {
		return
	}
	f.colors.Forget(near)
	jobs := f.colors.Want(near, passLines)
	if len(jobs) == 0 {
		return
	}
	f.coloring = true
	path := f.path
	colors, lang := f.colors, f.lang
	flatte.Go(fx, "syntax.highlight",
		func(context.Context) (map[uint64][][]syntax.Span, error) {
			return syntax.RunJobsForLanguage(path, lang, jobs, nil), nil
		},
		func(s *State, res map[uint64][][]syntax.Span, _ error) {
			if s.files[path] != f || f.colors != colors || f.lang != lang {
				return // closed or reopened meanwhile
			}
			f.coloring = false
			colors.Apply(jobs, res)
			s.colorize(f, fx)
		})
}

// save writes the current file.
func (s *State) save(fx flatte.Effects[State]) { s.saveFile(s.currentFile().openFile, fx) }

// saveFile writes f off the loop. The saved version is the one at the time
// of the save, so edits made meanwhile stay unsaved.
func (s *State) saveFile(f *openFile, fx flatte.Effects[State]) { s.saveFileAs(f, false, fx) }

// saveFileAs is saveFile; typing is an auto-save while typing, which
// leaves the text untidied.
func (s *State) saveFileAs(f *openFile, typing bool, fx flatte.Effects[State]) {
	if !f.ready() || f.saving || f.formatting {
		return
	}
	if s.askReadOnly(f, typing, fx) { // the save waits for the answer
		return
	}
	if !typing && s.formatsOnSave(f) {
		s.formatThenSave(f, fx) // writeFile follows
		return
	}
	s.writeFile(f, typing, fx)
}

// writeFile is the save itself, after any formatting.
func (s *State) writeFile(f *openFile, typing bool, fx flatte.Effects[State]) {
	if !f.ready() || f.saving {
		return
	}
	pathOp := s.pathOpFor(f)
	if pathOp.moving.Load() {
		s.notice = "File operation in progress"
		f.saveErr = errPathMoved
		s.continueSaves(fx)
		return
	}
	generation := pathOp.generation.Load()
	s.tidyForSave(f, typing, fx)
	f.saving, f.saveErr = true, nil
	f.doc.Checkpoint()
	path, version, root := f.path, f.doc.Version(), s.root
	text, newFinal, was, target := f.doc.Text(), f.newFinal, f.ver, f.target
	savePath, store := s.penneWrites(s.deps.savePath), s.localStore()
	if s.waitedFor(path) {
		savePath = s.penneWrites(workspace.SaveInPlace) // its caller may look for the same file
	}
	flatte.Go(fx, "file.save",
		func(context.Context) (workspace.Saved, error) {
			content := fileContent(text, newFinal)
			saved, err := withFileSystemLock(func() (workspace.Saved, error) {
				if pathOp.moving.Load() || pathOp.generation.Load() != generation {
					return workspace.Saved{}, errPathMoved
				}
				return savePath(onDisk(root, path), content, was, target)
			})
			if err == nil && store != nil {
				_, _ = store.Record(path, []byte(content), keptSaved)
			}
			return saved, err
		},
		func(s *State, saved workspace.Saved, err error) {
			if s.root != root {
				return
			}
			if s.files[f.path] != f { // closed since
				s.continueSaves(fx)
				return
			}
			f.saving, f.saveErr = false, err
			switch {
			case err == nil:
				s.fileSaved(f, path, version, saved, fx)
				s.loadGitStatus(fx) // its color in the tree, now rather than at the next look
			case errors.Is(err, workspace.ErrChangedOnDisk), errors.Is(err, workspace.ErrMoved):
				f.disk = &diskChange{ver: saved.Version, blocked: true, moved: errors.Is(err, workspace.ErrMoved)}
				if f.closeAfterSave != 0 && s.tabIndex(f.path) >= 0 {
					s.open(f.path, fx) // where it is asked
				}
			}
			s.continueSaves(fx)
		})
}

// fileSaved is what follows f's text at version landing on disk at path.
func (s *State) fileSaved(f *openFile, path string, version uint64, saved workspace.Saved, fx flatte.Effects[State]) {
	f.doc.MarkSaved(version)
	f.ver, f.disk = saved.Version, nil
	s.languageSaved(f)
	s.problemsSaved(f, fx)
	s.reblameFile(f, fx)                          // its blame is asked again, now that git can name its lines
	s.settingsFileSaved(onDisk(s.root, path), fx) // the settings file applies at once
	if f.path == path {                           // else renamed since, its target too
		f.target = saved.Target
	}
}

func (s *State) continueSaves(fx flatte.Effects[State]) {
	s.closeSavedTabs(fx)
	s.continueAfterSave(fx)
	s.continueBranchAfterSave(fx)
}

// ensureVisible scrolls so the cursor's line is on screen, unfolding the
// text it lands in.
func (s *State) ensureVisible() {
	if s.pane >= 0 && s.pane < len(s.panes) && s.panes[s.pane].terminal() != nil {
		return
	}
	f := s.currentFile()
	if !f.ready() {
		return
	}
	if v := s.paneView(s.pane); v.tall() { // rows of their real heights
		f.doc.Reveal(f.doc.Cursor().Line)
		v.showTall(v.rowOf(f.doc.Cursor()))
		v.keepBelowSticky()
		if !v.softWrap() {
			s.followColumn()
		}
		return
	}
	if s.softWrap() {
		s.ensureWrapped()
		s.paneView(s.pane).keepBelowSticky()
		return
	}
	line, rows := f.doc.Cursor().Line, max(s.editorRows, 1)
	f.doc.Reveal(line)
	v := s.paneView(s.pane)
	top := v.snapLine(f.scroll)
	if y := v.visibleIndex(top, line); y < 0 {
		f.scroll, f.frac = line, 0
	} else if y >= rows {
		f.scroll, f.frac = v.advance(line, -(rows-1)), 0
	}
	if line == f.scroll && f.frac > 0 {
		f.frac = 0
	}
	v.keepBelowSticky()
	s.clampScroll()
	s.followColumn()
}

func (s *State) clampScroll() {
	if v := s.paneView(s.pane); v.file != nil && v.file.ready() { // the pane's own file: a terminal pane has none
		v.clampScroll()
	}
}

// clampScroll keeps the view's top on a line in view, and the last line
// no higher than the view's bottom.
func (v paneView) clampScroll() {
	if v.tall() {
		v.clampTall()
		return
	}
	if v.softWrap() {
		v.clampWrapped()
		return
	}
	f := v.file
	f.col = 0
	if f.frac < 0 || f.frac >= 1 || f.frac != f.frac {
		f.frac = 0
	}
	if f.scroll < 0 {
		f.scroll, f.frac = 0, 0
	}
	f.scroll = v.snapLine(f.scroll)
	if top := v.lastTop(max(v.rows, 1)); f.scroll > top {
		f.scroll, f.frac = top, 0
	}
}

// scrollBy moves the view lines lines toward the end (back when negative),
// by fractions of a line from a trackpad in a window.
func (s *State) scrollBy(lines float64) {
	if f := s.currentFile(); f.ready() {
		s.paneView(s.pane).scrollBy(lines)
	}
}

// scrollBy is State.scrollBy for the pane's view; folded lines take no
// room.
func (v paneView) scrollBy(lines float64) {
	if lines != lines {
		return
	}
	if v.tall() {
		v.glideTall(lines)
		return
	}
	if v.file.frac >= 1 { // from a tall view, shown as source since
		v.file.frac = 0
	}
	if v.softWrap() {
		v.scrollWrapped(lines)
		return
	}
	f := v.file
	top := v.snapLine(f.scroll)
	pos := float64(top-f.doc.HiddenBefore(top)) + f.frac + lines
	pos = min(max(pos, 0), float64(max(f.doc.VisibleLines()-max(v.rows, 1), 0)))
	whole := math.Floor(pos)
	f.scroll, f.frac = v.lineAtVisible(int(whole)), pos-whole
	v.clampScroll()
}

// codeY is the code view's line under the pointer's line y (fractional,
// relative to the view's top), counting the part of a line scrolled past.
func (s *State) codeY(y float64) int { return int(math.Floor(y + s.activePane().frac)) }

// gutterWidth is the width of the line-number gutter for a file of n lines:
// a space, the right-aligned number (at least 3 digits), and three spaces.
func gutterWidth(n int) int { return max(len(strconv.Itoa(n)), 3) + 4 }

// posAt is the text position under cell (x, y) of the code view (relative
// to its top-left): above the text is its start, below it its end, the
// gutter is the line start.
func (s *State) posAt(x, y int) buffer.Pos {
	f := s.currentFile()
	if s.softWrap() {
		return s.posWrapped(x, y)
	}
	v := s.paneView(s.pane)
	line := v.snapLine(f.scroll)
	for i := 0; i < y && line < f.doc.Lines(); i++ {
		line = v.nextLine(line + 1)
	}
	switch {
	case y < 0 || line < 0:
		return buffer.Pos{}
	case line >= f.doc.Lines():
		last := f.doc.Lines() - 1
		return buffer.Pos{Line: last, Col: len(f.doc.Line(last))}
	}
	dc := 0
	if g := s.gutterCols(f.doc.Lines()); x >= g {
		dc = x - g + f.left
	}
	return buffer.Pos{Line: line, Col: v.toSrc(line, f.doc.Tabs().ColAt(v.lineText(line), dc))}
}

func (s *State) clickCodeAt(m flatte.MouseEvent, x, y int, fx flatte.Effects[State]) {
	if s.clickFold(x, y, m.Clicks) {
		return
	}
	if s.clickCode(x, y, m.Clicks, m.Mod, fx) {
		s.codeDrag.press(m, 0)
		s.codeDrag.threshold = 0
		if s.columnDrag.from != nil {
			s.codeDrag.threshold = moveDragThreshold // a press with ⌥ adds a caret; a drag selects a column
		}
	}
}

// clickCode places the cursor or selects a word or line; true starts a
// drag. On a live Markdown tab a click on a task box ticks it, and one with
// the primary modifier follows the link under it.
func (s *State) clickCode(x, y, clicks int, mod flatte.Mod, fx flatte.Effects[State]) bool {
	f := s.currentFile()
	if !f.ready() {
		return false
	}
	p := s.posAt(x, y)
	if v := s.paneView(s.pane); v.live() && clicks <= 1 && !mod.Contains(flatte.ModShift) && !mod.Contains(flatte.ModAlt) {
		switch {
		case v.taskBox(p.Line, p):
			s.toggleTask(s.currentFile().doc, p.Line, fx)
			return false
		case mod.Contains(flatte.ModSuper) || mod.Contains(flatte.ModCtrl):
			if dest, ok := v.linkAt(p); ok {
				s.followLink(dest, fx)
				return false
			}
		}
	}
	if clicks <= 1 && (mod.Contains(flatte.ModSuper) || mod.Contains(flatte.ModCtrl)) && !mod.Contains(flatte.ModAlt|flatte.ModShift) && x >= s.gutterCols(f.doc.Lines()) {
		if wordAt(f.doc.Line(p.Line), p.Col) {
			f.doc.SetCursor(p, false)
			s.goToDefinition(fx)
			return false
		}
	}
	extend := mod.Contains(flatte.ModShift)
	if mod.Contains(flatte.ModAlt) && clicks <= 1 {
		f.doc.AddCursor(p)
		s.columnDrag.from = &p // an ⌥-drag on from here selects a column
		return true
	}
	switch clicks {
	case 2:
		f.doc.SelectWord(p)
		return false
	case 3:
		f.doc.SelectLine(p.Line)
		return false
	default:
		f.doc.SetCursor(p, extend)
		return true
	}
}

// dragCode extends the selection to cell (x, y) of the code view while the
// button is held, scrolling a line when the pointer is above or below it, a
// column when it is beside it.
func (s *State) dragCode(x, y int) {
	f := s.currentFile()
	if !s.codeDrag.held || !f.ready() {
		return
	}
	switch {
	case y < 0:
		s.scrollRows(-1)
	case y >= s.editorRows:
		s.scrollRows(1)
	}
	switch g := s.gutterCols(f.doc.Lines()); {
	case s.softWrap(): // no sideways scrolling
	case x < g && f.left > 0:
		f.left, x = f.left-1, g
	case s.editorBody.W > 0 && x >= s.editorBody.W:
		f.left = across(f.left, 1, s.textCols(), s.widestShown())
		x = s.editorBody.W - 1
	}
	s.clampScroll()
	if s.columnDrag.from != nil {
		s.columnSelect(x, min(max(y, -1), s.editorRows))
		return
	}
	f.doc.SetCursor(s.posAt(x, min(max(y, -1), s.editorRows)), true)
}

func (s *State) mouseEditorArea(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	switch {
	case m.Target == idEditorBar && m.Button == flatte.MouseLeft:
		s.focus.Select(int(PaneEditor))
		s.barDrag = true
		if dv := s.shownDiff(); dv != nil {
			s.diffToBar(dv, m)
		} else {
			s.scrollToBar(m)
		}
		return true
	case m.Target == idEditorBarX && m.Button == flatte.MouseLeft:
		s.focus.Select(int(PaneEditor))
		s.barXDrag = true
		s.scrollToBarX(m)
		return true
	case m.Target == idBlameGutter && !isWheel(m.Button):
		return false // a press on the annotations is blame's
	case m.Target != idEditorBody && m.Target != idEditorPane && m.Target != idEditorBar && m.Target != idEditorBarX && m.Target != idBlameGutter:
		return false
	}
	switch m.Button {
	case flatte.MouseWheelUp, flatte.MouseWheelDown:
		lines := m.ScrollLines()
		switch {
		case !m.HasPrecise:
			lines *= wheelLines
		case s.settings.cfg.Editor.StepScroll:
			s.activePane().stepWheel += lines
			lines = float64(int(s.activePane().stepWheel))
			s.activePane().stepWheel -= lines
		}
		if mv := s.shownMerge(); mv != nil {
			mv.pos += lines
			s.clampMerge(mv)
		} else if dv := s.shownDiff(); dv != nil {
			s.scrollDiff(dv, lines)
		} else {
			s.scrollBy(lines)
		}
	case flatte.MouseLeft:
		s.focus.Select(int(PaneEditor))
		if mv := s.shownMerge(); mv != nil && m.Target == idEditorBody {
			px, py := m.Point()
			s.mergeBodyClick(mv, px-float64(m.TargetRect.X), py-float64(m.TargetRect.Y), m.TargetRect.W, m.Clicks)
		} else if dv := s.shownDiff(); dv != nil && m.Target == idEditorBody {
			px, py := m.Point()
			y := py - float64(m.TargetRect.Y)
			if s.chooseAt(dv, px-float64(m.TargetRect.X), y, m.Mod.Contains(flatte.ModShift), false) {
				s.lineDrag = true
			} else if !s.stageClick(dv, y, m.Clicks) {
				s.diffBodyClick(dv, y)
			}
		} else if m.Target == idEditorBody {
			s.find.focused = false
			if !s.clickDiagram(m) {
				x, y := s.codeCell(m, m.TargetRect)
				s.clickCodeAt(m, x, y, fx)
			}
		}
	}
	return true
}

// copy puts the selection (or, with none, the cursor's whole line) on the
// clipboard.
func (s *State) copy(fx flatte.Effects[State]) {
	if text := s.selectionOrLine(); text != "" {
		fx.SetClipboard(text)
	}
}

// cut copies like copy, then deletes what it copied.
func (s *State) cut(fx flatte.Effects[State]) {
	d := s.currentFile().doc
	if d.SelectedText() == "" && !d.Multi() {
		d.SelectLine(d.Cursor().Line)
	}
	if text, e, ok := d.Cut(); ok {
		fx.SetClipboard(text)
		s.afterEdit(e, fx)
	}
}

// selectionOrLine is what copy takes: the selected texts (joined by "\n"),
// else with a single cursor its whole line, else nothing.
func (s *State) selectionOrLine() string {
	d := s.currentFile().doc
	if text := d.SelectedText(); text != "" {
		return text
	}
	if d.Multi() {
		return ""
	}
	return d.Line(d.Cursor().Line) + "\n"
}

// caretCell is the cursor's cell in the code view, and whether it is in
// view.
func (s *State) caretCell() (x, y int, ok bool) {
	f := s.currentFile()
	if !f.ready() {
		return 0, 0, false
	}
	return s.cellOf(f.doc.Cursor())
}

// wordMod reports the word-wise modifier: Option (⌥) on macOS, Ctrl in
// terminals and elsewhere.
func wordMod(k flatte.KeyEvent) bool {
	return k.Mod.Contains(flatte.ModAlt) || k.Mod.Contains(flatte.ModCtrl)
}

// altRune reports readline's Alt+<r> (Alt+Shift for the selecting form):
// how terminals that send Option as Meta spell word movement. In a window,
// Option+b types a character (∫) instead, which never matches here.
func altRune(k flatte.KeyEvent, r rune) bool {
	return k.Key == flatte.KeyCharacter && k.Mod.Contains(flatte.ModAlt) && !primary(k) &&
		(k.Rune == r || k.Rune == r-'a'+'A')
}

// extraCarets are the visible cells of the cursors other than the primary,
// for a window to draw as further caret bars.
func (s *State) extraCarets() []layout.Caret {
	f := s.currentFile()
	sels, primary := f.doc.Sels()
	var out []layout.Caret
	for i, sel := range sels {
		if i == primary {
			continue
		}
		if x, y, ok := s.cellOf(sel.Cursor); ok {
			out = append(out, layout.Caret{X: x, Y: y})
		}
	}
	return out
}

// remember puts path at the front of the recent files.
func (s *State) remember(path string) {
	s.recent = slices.DeleteFunc(s.recent, func(p string) bool { return p == path })
	s.recent = slices.Insert(s.recent, 0, path)
	s.recent = s.recent[:min(len(s.recent), recentFiles)]
}
