package app

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/workspace"
)

// openFile is one file loaded into the editor. Open files stay in
// State.files while the app runs, so switching files never loses edits.
type openFile struct {
	path    string // "" for the empty placeholder (nothing open)
	doc     editor.Doc
	crlf    bool // line-ending style to write back
	final   bool // the file ends with a line ending
	spans   [][]syntax.Span
	hl      syntax.Cache // highlighted chunks by hash (see syntax.Chunks)
	lang    string
	err     error // load error
	loading bool
	scroll  int // first visible line

	saving  bool
	saveErr error
}

// ready reports a file that loaded and can be edited.
func (f *openFile) ready() bool { return f.path != "" && !f.loading && f.err == nil }

// loaded is a file read, and highlighted at its top, off the loop.
type loaded struct {
	file workspace.File
	lang string
	hl   highlightPass
}

// highlightPass is one background highlighting pass: the file's spans with
// every chunk known so far, the chunk cache, and whether chunks remain.
type highlightPass struct {
	spans    [][]syntax.Span
	cache    syntax.Cache
	computed map[uint64][][]syntax.Span
	done     bool
}

// passBudget bounds one highlighting pass, so a pass for an old version of
// the text never runs long after the next keystroke.
const passBudget = 30 * time.Millisecond

// loadFile reads path and highlights what one pass covers from the top
// (all of a typical file); the rest follows in background passes.
// Highlighting is best effort: an unknown language opens as plain text.
func loadFile(root, path string) (loaded, error) {
	f, err := workspace.ReadFile(root, path)
	if err != nil {
		return loaded{}, err
	}
	l := loaded{file: f}
	if lang, ok := syntax.Language(path); ok {
		l.lang = lang
		l.hl = highlight(path, f.Lines, nil, nil, 0, nil)
	}
	return l, nil
}

// highlight runs one pass over lines, given the cache and the spans so far.
func highlight(path string, lines []string, cache syntax.Cache, fallback [][]syntax.Span, near int, stop func() bool) highlightPass {
	cs := syntax.Chunks(lines)
	r := syntax.Pass(path, lines, cs, cache, near, passBudget, stop)
	merged := cache.With(r.Computed).Only(cs)
	return highlightPass{
		spans:    syntax.Assemble(cs, merged, fallback, len(lines)),
		cache:    merged,
		computed: r.Computed,
		done:     r.Done,
	}
}

func (l loaded) openFile(path string, err error) *openFile {
	o := &openFile{path: path, err: err}
	if err != nil {
		return o
	}
	o.doc = editor.New(buffer.New(l.file.Lines))
	o.crlf, o.final = l.file.CRLF, l.file.FinalNewline
	o.lang, o.spans, o.hl = l.lang, l.hl.spans, l.hl.cache
	return o
}

// open shows path in the editor: at once when it is already open, else
// after loading it (a newer open supersedes a pending one).
func (s *State) open(path string, fx flatte.Effects[State]) {
	s.focus.Select(int(PaneEditor))
	s.remember(path)
	if f, ok := s.files[path]; ok && !f.loading && f.err == nil {
		s.file = f
		return
	}
	s.file = &openFile{path: path, loading: true}
	s.files[path] = s.file
	root := s.root
	flatte.Latest(fx, "file.open",
		func(context.Context) (loaded, error) { return loadFile(root, path) },
		func(s *State, l loaded, err error) {
			f := l.openFile(path, err)
			if err != nil {
				delete(s.files, path) // retry on the next open
			} else {
				s.files[path] = f
			}
			if s.file.path == path {
				s.file = f
				s.ensureVisible()
			}
			if err == nil && !l.hl.done {
				s.rehighlightFile(f, fx)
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
		if d.Redo() {
			s.afterHistory(fx)
		}
		return true
	case command(k, 'z'):
		if d.Undo() {
			s.afterHistory(fx)
		}
		return true
	case k.Key == flatte.KeyUp && primary(k):
		d.SetCursor(buffer.Pos{}, extend)
	case k.Key == flatte.KeyDown && primary(k):
		d.SetCursor(buffer.Pos{Line: d.Lines() - 1, Col: len(d.Line(d.Lines() - 1))}, extend)
	case k.Key == flatte.KeyUp:
		d.Vertical(-1, extend)
	case k.Key == flatte.KeyDown:
		d.Vertical(1, extend)
	case k.Key == flatte.KeyPageUp:
		d.Vertical(-page, extend)
		f.scroll -= page
	case k.Key == flatte.KeyPageDown:
		d.Vertical(page, extend)
		f.scroll += page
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
		d.Home(extend)
	case k.Key == flatte.KeyEnd:
		d.End(extend)
	case k.Key == flatte.KeyEnter:
		s.afterEdit(d.Newline(), fx)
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
	case k.Key == flatte.KeyCharacter && !primary(k):
		s.afterEdit(d.Insert(string(k.Rune)), fx)
	default:
		return false
	}
	s.ensureVisible()
	return true
}

// paste inserts text at the cursor of the current file.
func (s *State) paste(text string, fx flatte.Effects[State]) {
	if !s.file.ready() || text == "" {
		return
	}
	s.afterEdit(s.file.doc.Insert(text), fx)
	s.ensureVisible()
}

// afterEdit keeps highlight spans aligned with the edited lines (the
// edited lines lose their color until the new highlight lands) and asks for
// a fresh highlight off the loop.
func (s *State) afterEdit(e editor.Edit, fx flatte.Effects[State]) {
	f := s.file
	if e.Lines == 0 { // nothing changed
		return
	}
	s.find.noteEdit(e)
	if f.spans != nil {
		to := min(e.To+1, len(f.spans))
		from := min(e.From, to)
		spliced := make([][]syntax.Span, 0, len(f.spans)-(to-from)+e.Lines)
		spliced = append(spliced, f.spans[:from]...)
		spliced = append(spliced, make([][]syntax.Span, e.Lines)...)
		spliced = append(spliced, f.spans[to:]...)
		f.spans = spliced
	}
	f.saveErr = nil
	s.rehighlight(fx)
}

// afterHistory follows an undo or redo: spans stay as they were (possibly
// misaligned for a moment) until the fresh highlight lands.
func (s *State) afterHistory(fx flatte.Effects[State]) {
	s.find.noteHistory()
	s.file.saveErr = nil
	s.rehighlight(fx)
	s.ensureVisible()
}

// rehighlight re-highlights the current file off the loop.
func (s *State) rehighlight(fx flatte.Effects[State]) { s.rehighlightFile(s.file, fx) }

// rehighlightFile runs a highlighting pass for f off the loop: chunks the
// cache lacks, nearest the view first. A pass's spans apply only to the
// text version it ran on; its chunks are kept either way (they are keyed by
// content). Passes continue until every chunk is highlighted, and a newer
// request supersedes a running one.
func (s *State) rehighlightFile(f *openFile, fx flatte.Effects[State]) {
	if f.lang == "" || !f.ready() {
		return
	}
	path, version := f.path, f.doc.Version()
	text, cache, fallback := f.doc.Text(), f.hl, f.spans
	near := f.scroll + max(s.editorRows, 1)/2
	flatte.Latest(fx, "syntax.highlight:"+path,
		func(ctx context.Context) (highlightPass, error) {
			lines := text.LinesRange(nil, 0, text.Lines())
			return highlight(path, lines, cache, fallback, near, func() bool { return ctx.Err() != nil }), nil
		},
		func(s *State, r highlightPass, _ error) {
			g, ok := s.files[path]
			if !ok {
				return
			}
			if g.doc.Version() != version {
				g.hl = g.hl.With(r.computed) // still valid for chunks that did not change
				return
			}
			g.spans, g.hl = r.spans, r.cache
			if !r.done {
				s.rehighlightFile(g, fx)
			}
		})
}

// save writes the current file.
func (s *State) save(fx flatte.Effects[State]) { s.saveFile(s.file, fx) }

// saveFile writes f off the loop. The saved version is the one at the time
// of the save, so edits made meanwhile stay unsaved.
func (s *State) saveFile(f *openFile, fx flatte.Effects[State]) {
	if !f.ready() || f.saving {
		return
	}
	f.saving, f.saveErr = true, nil
	f.doc.Checkpoint()
	path, version, root := f.path, f.doc.Version(), s.root
	text, crlf, final := f.doc.Text(), f.crlf, f.final
	flatte.Go(fx, "file.save",
		func(context.Context) (struct{}, error) {
			return struct{}{}, workspace.WriteFile(root, path, text.LinesRange(nil, 0, text.Lines()), crlf, final)
		},
		func(s *State, _ struct{}, err error) {
			g, ok := s.files[path]
			if !ok {
				return
			}
			g.saving, g.saveErr = false, err
			if err == nil {
				g.doc.MarkSaved(version)
			}
			s.quitIfSaved(fx)
		})
}

// ensureVisible scrolls so the cursor's line is on screen.
func (s *State) ensureVisible() {
	f := s.file
	if !f.ready() {
		return
	}
	line, rows := f.doc.Cursor().Line, max(s.editorRows, 1)
	if line < f.scroll {
		f.scroll = line
	}
	if line >= f.scroll+rows {
		f.scroll = line - rows + 1
	}
	s.clampScroll()
}

func (s *State) clampScroll() {
	f := s.file
	if !f.ready() {
		return
	}
	maxScroll := max(f.doc.Lines()-s.editorRows, 0)
	f.scroll = min(max(f.scroll, 0), maxScroll)
}

// gutterWidth is the width of the line-number gutter for a file of n lines:
// a space, the right-aligned number (at least 3 digits), and three spaces.
func gutterWidth(n int) int { return max(len(strconv.Itoa(n)), 3) + 4 }

// posAt is the text position under cell (x, y) of the code view (relative
// to its top-left): above the text is its start, below it its end, the
// gutter is the line start.
func (s *State) posAt(x, y int) buffer.Pos {
	f := s.file
	line := f.scroll + y
	switch {
	case line < 0:
		return buffer.Pos{}
	case line >= f.doc.Lines():
		last := f.doc.Lines() - 1
		return buffer.Pos{Line: last, Col: len(f.doc.Line(last))}
	}
	dc := max(x-gutterWidth(f.doc.Lines()), 0)
	return buffer.Pos{Line: line, Col: editor.ColAt(f.doc.Line(line), dc)}
}

// clickCode is a press at cell (x, y) of the code view: one click places the
// cursor (shift-click extends the selection; ⌥-click adds or removes a
// cursor) and starts a drag, two select the word, three the line.
func (s *State) clickCode(x, y, clicks int, mod flatte.Mod) {
	f := s.file
	if !f.ready() {
		return
	}
	p := s.posAt(x, y)
	extend := mod.Contains(flatte.ModShift)
	if mod.Contains(flatte.ModAlt) && clicks <= 1 {
		f.doc.AddCursor(p)
		return
	}
	switch clicks {
	case 2:
		f.doc.SelectWord(p)
	case 3:
		f.doc.SelectLine(p.Line)
	default:
		f.doc.SetCursor(p, extend)
		s.dragging = true
	}
}

// dragCode extends the selection to cell (x, y) of the code view while the
// button is held, scrolling a line when the pointer is above or below it.
func (s *State) dragCode(x, y int) {
	f := s.file
	if !s.dragging || !f.ready() {
		return
	}
	switch {
	case y < 0:
		f.scroll--
	case y >= s.editorRows:
		f.scroll++
	}
	s.clampScroll()
	f.doc.SetCursor(s.posAt(x, min(max(y, -1), s.editorRows)), true)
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
	c := f.doc.Cursor()
	y = c.Line - f.scroll
	if y < 0 || y >= max(s.editorRows, 1) {
		return 0, 0, false
	}
	return gutterWidth(f.doc.Lines()) + editor.DisplayCol(f.doc.Line(c.Line), c.Col), y, true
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
		y := sel.Cursor.Line - f.scroll
		if i == primary || y < 0 || y >= max(s.editorRows, 1) {
			continue
		}
		out = append(out, layout.Caret{X: gutterWidth(f.doc.Lines()) + editor.DisplayCol(f.doc.Line(sel.Cursor.Line), sel.Cursor.Col), Y: y})
	}
	return out
}

// remember puts path at the front of the recent files.
func (s *State) remember(path string) {
	s.recent = slices.DeleteFunc(s.recent, func(p string) bool { return p == path })
	s.recent = slices.Insert(s.recent, 0, path)
	s.recent = s.recent[:min(len(s.recent), recentFiles)]
}
