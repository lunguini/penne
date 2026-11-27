package app

import (
	"context"
	"errors"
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

// openFile is one file loaded into the editor. Open files stay in
// State.files while the app runs, so switching files never loses edits.
type openFile struct {
	move     *pathOp // the barrier between its saves and a rename or delete
	path     string  // "" for the empty placeholder (nothing open)
	doc      editor.Doc
	newFinal bool           // give a recovered buffer without a disk file a final newline
	colors   *syntax.Colors // highlighting, per chunk; nil for plain text
	coloring bool           // a highlighting pass is running for this file
	lang     string
	err      error // load error
	loading  bool
	origin   vcs.Origin // set for a file that is not the workspace's own
	scroll   int        // first visible line
	left     int        // first visible column
	frac     float64    // and how far past its top the view is, 0 ≤ frac < 1 (smooth scrolling in a window)
	// scrollCol is, with soft wrap, the byte of the first visible line
	// where the top row starts.
	scrollCol int

	ver    workspace.Version    // what the buffer was read from or saved as
	target workspace.FileTarget // where the path resolved when opened
	disk   *diskChange          // the file on disk is another version now
	asked  place                // the position it was last opened at

	saving  bool
	saveErr error
	// closeAfterSave: "Save" was chosen when closing its tab; the tab
	// closes once the save lands.
	closeAfterSave bool
}

// ready reports a file that loaded and can be edited.
func (f *openFile) ready() bool {
	return f.path != "" && !isPage(f.path) && !f.loading && f.err == nil // Settings and diffs are no file
}

// loaded is a file read off the loop: its text, chunked for coloring,
// with the chunks at the top already highlighted.
type loaded struct {
	file   workspace.File
	text   buffer.Text
	lang   string
	colors *syntax.Colors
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
	if l.colors = colorsFor(path, l.text, lang); l.colors != nil {
		jobs := l.colors.Want(0, passLines)
		l.colors.Apply(jobs, syntax.RunJobsForLanguage(path, lang, jobs, nil))
	}
	return l, nil
}

func (l loaded) openFile(path string, err error, tabs editor.Tabs) *openFile {
	o := &openFile{path: path, err: err}
	if err != nil {
		return o
	}
	o.doc = editor.New(l.text)
	o.doc.SetTabs(tabs)
	o.ver, o.target = l.file.Version, l.file.Target
	o.newFinal = !o.ver.Known() && l.file.FinalNewline
	o.lang, o.colors, o.origin = l.lang, l.colors, l.origin
	return o
}

// open shows path in the editor: at once when it is already open, else
// after loading it (a newer open supersedes a pending one).
func (s *State) open(path string, fx flatte.Effects[State]) {
	if path != s.file.path {
		s.closeDiffSymbols(s.shownDiff())
	}
	s.focus.Select(int(PaneEditor))
	if isPage(path) { // Settings or a diff, not a file
		s.file = &openFile{path: path}
		return
	}
	s.remember(path)
	if f, ok := s.files[path]; ok && !f.loading && f.err == nil {
		s.file = f
		return
	}
	s.file = &openFile{path: path, loading: true}
	s.files[path] = s.file
	delete(s.loadFailed, path)
	s.loadFile(path, "file.open", fx)
}

// loadFile reads path off the loop (the latest under name wins) into
// s.files, showing it if it is the shown file.
func (s *State) loadFile(path, name string, fx flatte.Effects[State]) {
	root := s.root
	lang, _ := s.languageFor(path)
	flatte.Latest(fx, name,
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
			f := l.openFile(path, err, s.tabStops())
			if now := s.files[path]; now != nil && now.ready() && now.doc.Dirty() {
				f, err = now, nil // restored meanwhile, unsaved edits and all
			} else if err != nil {
				delete(s.files, path) // retry on the next open
				delete(s.jumps, path)
				if s.loadFailed == nil {
					s.loadFailed = map[string]bool{}
				}
				s.loadFailed[path] = true // and only then: loadPanes leaves it
			} else {
				if current, _ := s.languageFor(path); current != l.lang {
					l.lang, l.colors = current, colorsFor(path, l.text, current)
				}
				s.files[path] = f
				s.applyKept(f)
			}
			if err == nil {
				s.restoreView(f)
			}
			if s.file.path == path {
				s.file = f
				s.ensureVisible()
			}
			s.jump(f)
			if err == nil {
				s.colorize(f, fx)
			}
		})
}

// primary reports the platform's command modifier: ⌘ in a window, Ctrl in
// a terminal (which has no ⌘).
func primary(k flatte.KeyEvent) bool {
	return k.Mod.Contains(flatte.ModSuper) || k.Mod.Contains(flatte.ModCtrl)
}

func command(k flatte.KeyEvent, r rune) bool {
	return k.Key == flatte.KeyCharacter && primary(k) && (k.Rune == r || k.Rune == r-'a'+'A')
}

// editorKey edits the current file. It reports whether it used the key.
func (s *State) editorKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	f := s.file
	if !f.ready() {
		return false
	}
	d := &f.doc
	page := max(s.editorRows-1, 1)
	extend := k.Mod.Contains(flatte.ModShift)
	switch {
	case command(k, 'f'):
		s.openFind(k.Mod.Contains(flatte.ModAlt), fx)
		return true
	case command(k, 'g'), k.Key == flatte.KeyF3:
		dir := 1
		if k.Mod.Contains(flatte.ModShift) {
			dir = -1
		}
		s.stepMatch(dir)
		return true
	case command(k, 'a'):
		d.SelectAll()
	case command(k, 'd'):
		d.SelectNextMatch()
	case (k.Key == flatte.KeyUp || k.Key == flatte.KeyDown) && k.Mod.Contains(flatte.ModAlt) && primary(k):
		// ⌥⌘↑/↓ (Ctrl+Alt in a terminal) adds a cursor above or below.
		n := 1
		if k.Key == flatte.KeyUp {
			n = -1
		}
		d.AddCursorVertical(n)
	case command(k, 'c'), k.Key == flatte.KeyCtrlC:
		s.copy(fx)
		return true
	case command(k, 'x'):
		s.cut(fx)
	case command(k, 's'):
		s.save(fx)
		return true
	case command(k, 'z') && k.Mod.Contains(flatte.ModShift), command(k, 'y'):
		s.editHistory(true, fx)
		return true
	case command(k, 'z'):
		s.editHistory(false, fx)
		return true
	case k.Key == flatte.KeyUp && primary(k):
		d.SetCursor(buffer.Pos{}, extend)
	case k.Key == flatte.KeyDown && primary(k):
		d.SetCursor(buffer.Pos{Line: d.Lines() - 1, Col: len(d.Line(d.Lines() - 1))}, extend)
	case k.Key == flatte.KeyUp:
		s.vertical(-1, extend)
	case k.Key == flatte.KeyDown:
		s.vertical(1, extend)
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
	case k.Key == flatte.KeyLeft:
		d.Left(extend)
	case k.Key == flatte.KeyRight:
		d.Right(extend)
	case k.Key == flatte.KeyHome:
		s.home(extend)
	case k.Key == flatte.KeyEnd:
		s.end(extend)
	case k.Key == flatte.KeyEnter:
		s.afterEdit(d.Newline(), fx)
	case k.Key == flatte.KeyTab && k.Mod == 0 && s.settings.cfg.Editor.SpacesForTab:
		s.afterEdit(d.InsertSpacesToTab(), fx)
	case k.Key == flatte.KeyTab && k.Mod == 0:
		s.afterEdit(d.Insert("\t"), fx)
	case k.Key == flatte.KeyBackspace:
		if e, ok := d.Backspace(); ok {
			s.afterEdit(e, fx)
		}
	case k.Key == flatte.KeyDelete:
		if e, ok := d.Delete(); ok {
			s.afterEdit(e, fx)
		}
	case altRune(k, 'z'): // a terminal's ⌥Z (a window's is the menu's)
		s.toggleSoftWrap(fx)
		return true
	case k.Key == flatte.KeyCharacter && !primary(k):
		s.afterEdit(d.Insert(string(k.Rune)), fx)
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
	s.afterFileEdit(s.file, e, fx)
}

func (s *State) afterFileEdit(f *openFile, e editor.Edit, fx flatte.Effects[State]) {
	if e.Lines == 0 { // nothing changed
		return
	}
	if f == s.file {
		s.find.noteEdit(e)
	}
	if f.colors != nil {
		f.colors.Edit(f.doc.Text(), e.From, e.To+1, e.From+e.Lines)
	}
	f.saveErr = nil
	s.keepTab(f.path) // an edited preview stays
	s.colorize(f, fx)
	s.noteEditForAutoSave(fx)
}

// editHistory finds the edit made by undo or redo by comparing the two versions.
func (s *State) editHistory(redo bool, fx flatte.Effects[State]) {
	d := &s.file.doc
	before := d.Text()
	step := d.Undo
	if redo {
		step = d.Redo
	}
	if !step() {
		return
	}
	if e, ok := editor.EditBetween(before, d.Text()); ok {
		s.afterEdit(e, fx)
	}
	s.ensureVisible()
}

// colorize starts a highlighting pass for f when one is wanted and none is
// running: the uncolored chunks nearest the view. Each pass, when it
// lands, starts the next, until nothing is wanted; scrolling and edits
// call it again. Results apply by chunk hash, so a pass that ran on text
// edited since still colors every chunk that did not change.
func (s *State) colorize(f *openFile, fx flatte.Effects[State]) {
	s.colorizeAt(f, f.scroll+max(s.editorRows, 1)/2, fx)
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
func (s *State) save(fx flatte.Effects[State]) { s.saveFile(s.file, fx) }

// saveFile writes f off the loop. The saved version is the one at the time
// of the save, so edits made meanwhile stay unsaved.
func (s *State) saveFile(f *openFile, fx flatte.Effects[State]) { s.saveFileAs(f, false, fx) }

// saveFileAs is saveFile; typing is an auto-save while typing, which
// leaves the text untidied.
func (s *State) saveFileAs(f *openFile, typing bool, fx flatte.Effects[State]) {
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
	flatte.Go(fx, "file.save",
		func(context.Context) (workspace.Saved, error) {
			return withFileSystemLock(func() (workspace.Saved, error) {
				if pathOp.moving.Load() || pathOp.generation.Load() != generation {
					return workspace.Saved{}, errPathMoved
				}
				content := text.FileString()
				if newFinal {
					content += "\n"
				}
				return savePath(onDisk(root, path), content, was, target)
			})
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
				f.doc.MarkSaved(version)
				f.ver, f.disk = saved.Version, nil
				s.loadGitStatus(fx) // its color in the tree, now rather than at the next look
				if f.path == path { // else renamed since, its target too
					f.target = saved.Target
				}
			case errors.Is(err, workspace.ErrChangedOnDisk), errors.Is(err, workspace.ErrMoved):
				f.disk = &diskChange{ver: saved.Version, blocked: true, moved: errors.Is(err, workspace.ErrMoved)}
				if f.closeAfterSave && s.tabIndex(f.path) >= 0 {
					s.open(f.path, fx) // where it is asked
				}
			}
			s.continueSaves(fx)
		})
}

func (s *State) continueSaves(fx flatte.Effects[State]) {
	s.closeSavedTabs(fx)
	s.continueAfterSave(fx)
	s.continueBranchAfterSave(fx)
}

// ensureVisible scrolls so the cursor's line is on screen.
func (s *State) ensureVisible() {
	f := s.file
	if !f.ready() {
		return
	}
	if s.softWrap() {
		s.ensureWrapped()
		return
	}
	line, rows := f.doc.Cursor().Line, max(s.editorRows, 1)
	if line < f.scroll || line == f.scroll && f.frac > 0 {
		f.scroll, f.frac = line, 0
	}
	if line >= f.scroll+rows {
		f.scroll, f.frac = line-rows+1, 0
	}
	s.clampScroll()
	s.followColumn()
}

func (s *State) clampScroll() {
	f := s.file
	if !f.ready() {
		return
	}
	if s.softWrap() {
		s.clampWrapped()
		return
	}
	f.scrollCol = 0
	maxScroll := max(f.doc.Lines()-s.editorRows, 0)
	if f.frac < 0 || f.frac >= 1 || f.frac != f.frac {
		f.frac = 0
	}
	switch {
	case f.scroll < 0:
		f.scroll, f.frac = 0, 0
	case f.scroll >= maxScroll:
		f.scroll, f.frac = maxScroll, 0
	}
}

// scrollBy moves the view lines lines toward the end (back when negative),
// by fractions of a line from a trackpad in a window.
func (s *State) scrollBy(lines float64) {
	f := s.file
	if !f.ready() || lines != lines {
		return
	}
	if s.softWrap() {
		s.scrollWrapped(lines)
		return
	}
	pos := float64(f.scroll) + f.frac + lines
	pos = min(max(pos, 0), float64(max(f.doc.Lines()-s.editorRows, 0)))
	whole := math.Floor(pos)
	f.scroll, f.frac = int(whole), pos-whole
	s.clampScroll()
}

// codeY is the code view's line under the pointer's line y (fractional,
// relative to the view's top), counting the part of a line scrolled past.
func (s *State) codeY(y float64) int { return int(math.Floor(y + s.file.frac)) }

// gutterWidth is the width of the line-number gutter for a file of n lines:
// a space, the right-aligned number (at least 3 digits), and three spaces.
func gutterWidth(n int) int { return max(len(strconv.Itoa(n)), 3) + 4 }

// posAt is the text position under cell (x, y) of the code view (relative
// to its top-left): above the text is its start, below it its end, the
// gutter is the line start.
func (s *State) posAt(x, y int) buffer.Pos {
	f := s.file
	if s.softWrap() {
		return s.posWrapped(x, y)
	}
	line := f.scroll + y
	switch {
	case line < 0:
		return buffer.Pos{}
	case line >= f.doc.Lines():
		last := f.doc.Lines() - 1
		return buffer.Pos{Line: last, Col: len(f.doc.Line(last))}
	}
	dc := 0
	if g := s.gutterCols(f.doc.Lines()); x >= g {
		dc = x - g + f.left
	}
	return buffer.Pos{Line: line, Col: f.doc.Tabs().ColAt(f.doc.Line(line), dc)}
}

func (s *State) clickCodeAt(m flatte.MouseEvent, x, y int) {
	if s.clickCode(x, y, m.Clicks, m.Mod) {
		s.codeDrag.press(m, 0)
	}
}

// clickCode places the cursor or selects a word or line; true starts a drag.
func (s *State) clickCode(x, y, clicks int, mod flatte.Mod) bool {
	f := s.file
	if !f.ready() {
		return false
	}
	p := s.posAt(x, y)
	extend := mod.Contains(flatte.ModShift)
	if mod.Contains(flatte.ModAlt) && clicks <= 1 {
		f.doc.AddCursor(p)
		return false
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
	f := s.file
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
	f.doc.SetCursor(s.posAt(x, min(max(y, -1), s.editorRows)), true)
}

func (s *State) mouseEditorArea(m flatte.MouseEvent) bool {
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
	case m.Target != idEditorBody && m.Target != idEditorPane && m.Target != idEditorBar && m.Target != idEditorBarX:
		return false
	}
	switch m.Button {
	case flatte.MouseWheelUp, flatte.MouseWheelDown:
		lines := m.ScrollLines()
		switch {
		case !m.HasPrecise:
			lines *= wheelLines
		case s.settings.cfg.Editor.StepScroll:
			s.stepWheel += lines
			lines = float64(int(s.stepWheel))
			s.stepWheel -= lines
		}
		if dv := s.shownDiff(); dv != nil {
			s.scrollDiff(dv, lines)
		} else {
			s.scrollBy(lines)
		}
	case flatte.MouseLeft:
		s.focus.Select(int(PaneEditor))
		if dv := s.shownDiff(); dv != nil && m.Target == idEditorBody {
			_, py := m.Point()
			s.diffBodyClick(dv, py-float64(m.TargetRect.Y))
		} else if m.Target == idEditorBody {
			s.find.focused = false
			_, py := m.Point()
			s.clickCodeAt(m, m.X-m.TargetRect.X, s.codeY(py-float64(m.TargetRect.Y)))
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
	d := &s.file.doc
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
	d := &s.file.doc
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
	f := s.file
	if !f.ready() {
		return 0, 0, false
	}
	return s.cellOf(f.doc.Cursor())
}

// caretX is p's cell across the code view, and whether it is in view.
func (s *State) caretX(p buffer.Pos) (x int, ok bool) {
	f := s.file
	x = f.doc.Tabs().DisplayCol(f.doc.Line(p.Line), p.Col) - f.left
	if cols := s.textCols(); x < 0 || cols > 0 && x >= cols {
		return 0, false
	}
	return s.gutterCols(f.doc.Lines()) + x, true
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
	f := s.file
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
