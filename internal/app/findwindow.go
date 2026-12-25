package app

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/syntax"
)

// The Find window floats over the frame, as JetBrains' Find in Files
// dialog does: a query with the pane's toggles, globs and replace field,
// the results grouped by file, and the picked hit in its file, highlighted,
// beside them in a wide window and under them in a narrow one
// (findpreview.go). It moves and resizes (floating.go), and the line
// between results and preview is dragged. Enter opens the hit and closes
// the window; ⌘↩ (or Open in Pane) moves the results into the Find in Files
// pane to keep them. Its other mode, Find Files, matches file names: the
// query anywhere in a name, any case, the file as the preview.
//
// Its search is a searchState of its own (findWindow.search), drawn and
// replaced by the pane's code; its layout IDs are the pane's with
// "findwin" for "search" (State.sid).

// Layout IDs of the window; its fields and rows are the pane's through sid.
const (
	idFindWin      = "findwin"
	idFindWinMode  = "findwin.mode"
	idFindWinKeep  = "findwin.keep"
	idFindWinNames = "findwin.name:" // a Find Files row, by index
	idFindWinView  = "findwin.view"
	idFindWinSplit = "findwin.split"
	idFindWinArrow = "findwin.arrow" // opens and folds the replace field
	previewContext = 4               // lines around a hit that come with it, shown until its file is read
)

// Find window modes, the segmented control's options in order.
var findWinModes = []string{"Text", "Files"}

// findWindow is the window: open, its mode, its search (Text), its name
// matches (Files, for the query namesFor), the picked name and the first
// result row shown (a Text search picks through its own sel), and the
// preview; where the window floats, and the results' share of the room they
// have with the preview (0: the default).
type findWindow struct {
	listScroll
	wheelRest float64 // trackpad scrolling not yet a whole row
	open      bool
	files     bool // Find Files: names, not text
	search    searchState
	names     []foundName
	namesFor  string
	accept    bool // Enter came before the query's names: opens their first
	preview   findPreview
	float     floating
	share     float64
	replace   bool        // the replace field shows, once opened until folded
	folder    string      // the folder's glob the window put in "Files to include" ("": none)
	split     pointerHold // the line between results and preview held
	splitFrom float64     // the results' size when it was
}

// foundName is a file whose name holds Find Files' query, at the name's
// runes [from, to).
type foundName struct {
	search.File
	from, to int
}

// openFindWindow shows the window in Text (or Files) mode with the
// keyboard in its query, seeded from a one-line selection, all selected.
// From Files with a folder picked it searches that folder.
func (s *State) openFindWindow(files bool, fx flatte.Effects[State]) {
	folder := s.filesTree().CursorID()
	if s.focused() != PaneTree || folder != s.treePicked || !s.dirs[folder] || s.isSection(folder) {
		folder = ""
	}
	s.openFindFor(files, "", folder, fx)
}

// openFindFor is openFindWindow looking for text ("": a one-line selection,
// else the last query) under folder, a tree ID ("": everywhere, unless the
// user has typed what to include).
func (s *State) openFindFor(files bool, text, folder string, fx flatte.Effects[State]) {
	fw := &s.findWin
	sr := &fw.search
	set := func(f *flatui.TextField, value string) {
		s.cancelFieldPaste(f)
		*f = flatui.TextField{}
		f.InsertText(value)
	}
	if !fw.open {
		s.closeOverlay()
		if f := s.currentFile(); text == "" && f.ready() {
			if q := f.doc.SeedQuery(); q != "" && !sr.pickedIs(f.path, q) {
				text = q
			}
		}
		if fw.folder != "" && sr.include.Value == fw.folder { // the last opening's
			set(&sr.include, "")
		}
		fw.folder = ""
		if folder != "" && folder != rootID {
			fw.folder = search.FolderGlob(folder)
			set(&sr.include, fw.folder)
		}
	}
	if text != "" {
		set(&sr.query, text)
	}
	fw.open, fw.files = true, files
	fw.preview = findPreview{} // its file may have changed
	sr.field, sr.replacing = idSearchQuery, fw.replace && sr.repl.Value != ""
	sr.query.SelectAll()
	s.findWinChanged(fx)
}

// pickedIs reports whether text, selected in path, is the picked hit as the
// window opened it: no new query.
func (sr *searchState) pickedIs(path, text string) bool {
	i := sr.hitAt(sr.sel)
	if i < 0 || sr.rows[i].path != path {
		return false
	}
	h := sr.rows[i].hit
	return h.Text[h.Match.From.Col:h.Match.To.Col] == text
}

// openReplaceInFiles opens the window in Text mode with the keyboard in
// its replace field and the previews on; asked again there, it folds the
// field away.
func (s *State) openReplaceInFiles(fx flatte.Effects[State]) {
	if fw := &s.findWin; fw.open && !fw.files && fw.search.field == idSearchReplace {
		s.showFindReplace(false, fx)
		return
	}
	s.openFindWindow(false, fx)
	s.showFindReplace(true, fx)
}

// showFindReplace opens the replace field, the keyboard in it and the
// previews on, or folds it away; it stays so, here and in the next window.
func (s *State) showFindReplace(on bool, fx flatte.Effects[State]) {
	fw := &s.findWin
	sr := &fw.search
	if fw.replace != on {
		fw.replace = on
		s.keepFindPlace(fx)
	}
	sr.replacing = on
	if on {
		sr.field = idSearchReplace
		sr.repl.SelectAll()
	} else if sr.field == idSearchReplace {
		sr.field = idSearchQuery
	}
}

// fields are the window's in Tab's order.
func (fw *findWindow) fields() []string {
	out := slices.Clone(searchFields[:len(searchFields)-1])
	if !fw.replace {
		out = slices.DeleteFunc(out, func(id string) bool { return id == idSearchReplace })
	}
	return out
}

// closeFindWindow hides the window; a search still running stops, to run
// again when it opens.
func (s *State) closeFindWindow() {
	fw := &s.findWin
	sr := &fw.search
	if sr.running && sr.scope != nil {
		sr.scope.Cancel()
		sr.scope, sr.running = nil, false
	}
	for _, f := range []*flatui.TextField{&sr.query, &sr.repl, &sr.include, &sr.exclude} {
		s.cancelFieldPaste(f)
	}
	fw.open = false
	fw.float.drag, fw.split = floatDrag{}, pointerHold{}
}

// findWinChanged follows a change to what the window asks: Text searches
// again (when it asks something new), Files lists the names anew; either
// way the preview follows.
func (s *State) findWinChanged(fx flatte.Effects[State]) {
	fw := &s.findWin
	if fw.files {
		s.findNames(fx)
	} else {
		before := fw.search.asked
		s.searchNow(&fw.search, fx)
		if fw.search.asked != before {
			fw.top = 0
		}
	}
	s.followFindPreview(fx)
}

// findNames lists, off the loop, the files whose name holds the query. The
// last query's names stay until they land; for the same query again the pick
// stays.
func (s *State) findNames(fx flatte.Effects[State]) {
	fw := &s.findWin
	query, files, limit := fw.search.query.Value, s.projectFiles(), s.deps.searchLimit
	fw.accept = false
	flatte.Latest(fx, "findwin.names",
		func(ctx context.Context) ([]foundName, error) { return matchNames(ctx, files(), query, limit) },
		func(s *State, names []foundName, err error) {
			fw := &s.findWin
			if err != nil || !fw.open || !fw.files || fw.search.query.Value != query {
				return
			}
			if fw.namesFor != query {
				fw.namesFor, fw.cursor, fw.top = query, 0, 0
			}
			fw.names = names
			fw.cursor = max(min(fw.cursor, len(names)-1), 0)
			fw.top = max(min(fw.top, len(names)-1), 0)
			if fw.accept {
				fw.accept = false
				s.openFindPick(fx)
				return
			}
			s.followFindPreview(fx)
		})
}

// matchNames is the files whose name holds query, any case, limit at most:
// those whose name starts with it first, then in Files' order.
func matchNames(ctx context.Context, files []search.File, query string, limit int) ([]foundName, error) {
	matcher := newNameMatcher(query)
	if len(matcher) == 0 {
		return nil, nil
	}
	var names []foundName
	for i, f := range files {
		if i&1023 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if from, to, ok := matcher.find(baseName(f.Rel)); ok {
			if names = append(names, foundName{f, from, to}); len(names) == limit {
				break
			}
		}
	}
	slices.SortStableFunc(names, func(a, b foundName) int {
		pa, pb := a.from == 0, b.from == 0
		switch {
		case pa == pb:
			return 0
		case pa:
			return -1
		}
		return 1
	})
	return names, nil
}

// treePath is a searched file's ID in Files.
func treePath(f search.File) string {
	if f.Root == rootID {
		return f.Rel
	}
	return f.Root + "/" + f.Rel
}

// findWinKey handles a key while the window is open: the mode's commands
// switch it, Up and Down pick, Enter opens, ⌘↩ keeps the results in the
// pane, Tab walks the fields, ⇧Page Up and ⇧Page Down scroll the preview,
// ⌥⌘C/R/W flip the toggles; the rest types.
func (s *State) findWinKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	fw := &s.findWin
	sr := &fw.search
	switch {
	case k.Key == flatte.KeyEscape:
		s.closeFindWindow()
		return
	case s.is(k, mFindInFiles):
		fw.files = false
	case s.is(k, mFindFiles):
		fw.files = true
	case s.is(k, mReplaceInFiles):
		s.openReplaceInFiles(fx)
		return
	case k.Key == flatte.KeyEnter && primary(k) && !fw.files:
		s.keepFindResults(fx)
		return
	case k.Key == flatte.KeyEnter:
		s.openFindPick(fx)
		return
	case k.Key == flatte.KeyUp:
		s.moveFindPick(-1, fx)
		return
	case k.Key == flatte.KeyDown:
		s.moveFindPick(1, fx)
		return
	case (k.Key == flatte.KeyPageUp || k.Key == flatte.KeyPageDown) && k.Mod.Contains(flatte.ModShift):
		page := math.Max(math.Floor(s.findShapeNow().lines)-1, 1)
		if k.Key == flatte.KeyPageUp {
			page = -page
		}
		s.scrollFindPreview(page, fx)
		return
	case k.Key == flatte.KeyPageUp:
		s.moveFindPick(-s.findWinRows(), fx)
		return
	case k.Key == flatte.KeyPageDown:
		s.moveFindPick(s.findWinRows(), fx)
		return
	case k.Key == flatte.KeyTab:
		if !fw.files {
			sr.stepField(fw.fields(), k.Mod.Contains(flatte.ModShift))
		}
		return
	case fw.files:
		s.inputEvent(k, fx)
	case optionToggle(k, 'c'):
		sr.opts.Case = !sr.opts.Case
	case optionToggle(k, 'r'):
		sr.opts.Regex = !sr.opts.Regex
	case optionToggle(k, 'w'):
		sr.opts.Word = !sr.opts.Word
	default:
		if sr.field == idSearchReplace {
			sr.replacing = true
		}
		s.inputEvent(k, fx)
	}
	s.findWinChanged(fx)
}

// moveFindPick moves the pick n results (hits and files in Text, names
// in Files), keeping it in the rows shown, and previews it.
func (s *State) moveFindPick(n int, fx flatte.Effects[State]) {
	fw := &s.findWin
	var at int
	if !fw.files {
		sr := &fw.search
		at = sr.sel
		d := 1
		if n < 0 {
			d, n = -1, -n
		}
		for range n {
			at = sr.nextHit(at, d)
		}
		sr.sel = at
	} else {
		fw.move(n, len(fw.names))
		at = fw.cursor
	}
	fw.reveal(at, s.findWinRows())
	s.followFindPreview(fx)
}

// openFindPick opens what is picked, a hit at its match or a file, and
// closes the window.
func (s *State) openFindPick(fx flatte.Effects[State]) {
	fw := &s.findWin
	if fw.files {
		if fw.namesFor != fw.search.query.Value {
			s.findNames(fx)
			fw.accept = true
			return
		}
		if fw.cursor < 0 || fw.cursor >= len(fw.names) {
			return
		}
		path := treePath(fw.names[fw.cursor].File)
		s.closeFindWindow()
		s.openQuickFile(path, false, fx)
		return
	}
	sr := &fw.search
	i := sr.hitAt(sr.sel)
	if i < 0 {
		return
	}
	row := sr.rows[i]
	s.closeFindWindow()
	s.openHit(row, fx)
	s.keepTab(row.path)
	s.focus.Select(int(PaneEditor))
}

// keepFindResults moves the window's search, results and all, into the
// Find in Files pane, which keeps it; the window keeps its query for the
// next time.
func (s *State) keepFindResults(fx flatte.Effects[State]) {
	fw := &s.findWin
	if s.search.job != nil {
		s.notice = "Still replacing in the pane"
		return
	}
	if s.search.scope != nil {
		s.search.scope.Cancel()
	}
	for _, f := range []*flatui.TextField{&s.search.query, &s.search.repl, &s.search.include, &s.search.exclude} {
		s.cancelFieldPaste(f)
	}
	moved := fw.search
	fw.search = searchState{opts: moved.opts, replacing: moved.replacing, field: idSearchQuery}
	for _, id := range searchFields[:len(searchFields)-1] {
		fw.search.fieldOf(id).InsertText(moved.fieldOf(id).Value)
	}
	moved.field, moved.scroll = "", glide{}
	if moved.sel < 0 {
		moved.sel = moved.nextHit(-1, 1)
	}
	s.search = moved
	fw.open = false
	s.setTool(toolSearch, true)
	s.focus.Select(int(PaneSearch))
	if s.search.query.Value != "" && !s.search.running && !s.search.done.ended { // never ran to its end: run it here
		s.searchNow(&s.search, fx)
	}
}

// findWinMouse handles a press while the window is open: fields take the
// keyboard, toggles and the mode flip, a row picks (twice: opens), its
// actions replace or exclude; a press outside closes the window.
func (s *State) findWinMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	fw := &s.findWin
	sr := &fw.search
	if isWheel(m.Button) {
		s.findWinWheel(m, fx)
		return
	}
	if m.Button != flatte.MouseLeft || s.pressFindFrame(m, fx) {
		return
	}
	id := m.Target
	if pane, ok := strings.CutPrefix(id, idFindWin); ok && strings.HasPrefix(pane, ".") {
		id = idSearchPane + pane // the pane's ID for the same control
	}
	switch {
	case id == idSearchQuery || id == idSearchReplace || id == idSearchInclude || id == idSearchExclude:
		sr.field = id
		sr.replacing = sr.replacing || id == idSearchReplace
		s.inputEvent(m, fx)
		return
	case id == idSearchCase:
		sr.opts.Case = !sr.opts.Case
	case id == idSearchRegex:
		sr.opts.Regex = !sr.opts.Regex
	case id == idSearchWord:
		sr.opts.Word = !sr.opts.Word
	case m.Target == kit.OptionID(idFindWinMode, 0) || m.Target == kit.OptionID(idFindWinMode, 1):
		fw.files = m.Target == kit.OptionID(idFindWinMode, 1)
	case m.Target == idFindWinArrow:
		s.showFindReplace(!fw.replace, fx)
		return
	case m.Target == idFindWinKeep:
		s.keepFindResults(fx)
		return
	case id == idSearchReplaceAll:
		s.confirmReplaceAll(sr, fx)
		return
	case strings.HasPrefix(m.Target, idFindWinNames):
		if i, err := strconv.Atoi(strings.TrimPrefix(m.Target, idFindWinNames)); err == nil && i < len(fw.names) {
			fw.cursor = i
			if m.Clicks >= 2 {
				s.openFindPick(fx)
				return
			}
			s.followFindPreview(fx)
		}
		return
	case strings.HasPrefix(id, searchRowPrefix):
		n := strings.TrimPrefix(id, searchRowPrefix)
		n, replace := strings.CutSuffix(n, rowReplaceSuffix)
		n, exclude := strings.CutSuffix(n, rowExcludeSuffix)
		i, err := strconv.Atoi(n)
		switch {
		case err != nil || i >= len(sr.rows):
		case replace:
			sr.sel = i
			s.replaceAt(sr, i, fx)
		case exclude:
			sr.sel = i
			sr.toggleExcluded(i)
		default:
			sr.sel = i
			if m.Clicks >= 2 {
				s.openFindPick(fx)
				return
			}
		}
		s.followFindPreview(fx)
		return
	case strings.HasPrefix(m.Target, idFindWin):
		return // inside the window
	default:
		s.closeFindWindow()
		return
	}
	s.findWinChanged(fx)
}

// findShape is how the window is laid out: where it is, whether the
// preview is beside the results or under them, the results' size across
// that line and what the two share, in points in a window and cells in a
// terminal, and what shows of each.
type findShape struct {
	place       floatPlace
	beside      bool
	list, total float64
	rows        float64 // result rows, the last one in part
	rowH        float64
	lines       float64 // the preview's height in lines
	gap         int     // points between the lines over the results
	cols        int     // and its width in columns
}

// The window's sizes in points at the regular text size, and a
// terminal's in cells: the least it needs, the most it opens at, and the
// room in which the preview goes beside the results.
const (
	findLeastW, findLeastCols   = 460, 60
	findMostW, findMostCols     = 1400, 170
	findMostH, findMostLines    = 960, 56
	findBesideW, findBesideCols = 860, 104
	findListW, findListCols     = 260, 36 // the least the results get beside the preview
	findPreviewW, findPreviewC  = 320, 44 // and the preview beside them
	findListRows                = 3       // and each of them, stacked
	findPreviewLines            = 4
	findRoomyH                  = 420        // from this height the lines over the results stand apart
	findShare, findShareBeside  = 0.45, 0.42 // the results' share, by default
)

// findChrome is the height of what is over the results: the header, the
// fields and the hairline, with the window's edges; gap points go before
// each line and after the last.
func (s *State) findChrome(g bool, gap int) float64 {
	lines := 4.0
	switch {
	case s.findWin.files:
		lines = 2
	case !s.findWin.replace:
		lines = 3
	}
	if !g {
		return lines + 1 + 2
	}
	return lines*s.design().Size.Control + (lines+1)*float64(gap) + separatorPoints + 2*floatEdgePoints
}

// findRoom is what the window is placed in, in a frame frameW by frameH.
func (s *State) findRoom(frameW, frameH int, g bool) floatRoom {
	r := floatRoom{w: float64(frameW), h: float64(frameH), top: 1, minW: findLeastCols, maxW: findMostCols, maxH: findMostLines,
		minH: s.findChrome(false, 0) + findListRows + 1 + findPreviewLines}
	if g {
		column, line := s.cellSize(true)
		size, scale := s.design().Size, s.textScale()
		r.top = TitleBarPoints / line
		r.minW, r.maxW, r.maxH = findLeastW*scale/column, findMostW*scale/column, findMostH*scale/line
		r.minH = (s.findChrome(true, 0)+3*size.MenuInset+findListRows*size.MenuRow+separatorPoints)/line + findPreviewLines
	}
	return r
}

// textScale is how much larger the interface's text is than its regular
// size.
func (s *State) textScale() float64 {
	return s.design().Size.Line / theme.Default().Size.Line
}

// findShape is the window's layout in a frame frameW by frameH.
func (s *State) findShape(frameW, frameH int, g bool) findShape {
	fw := &s.findWin
	room := s.findRoom(frameW, frameH, g)
	column, line := s.cellSize(g)
	sh := findShape{place: fw.float.place(room), rowH: 1}
	gap, share := 1.0, fw.share // the divider's thickness
	var w, h, inset, leastList, leastPreview float64
	if g {
		size, scale := s.design().Size, s.textScale()
		if sh.place.h*line >= findRoomyH*scale {
			sh.gap = int(size.MenuInset)
		}
		w, h = sh.place.w*column-2*floatEdgePoints, sh.place.h*line-s.findChrome(true, sh.gap)
		sh.rowH, inset = size.MenuRow, 2*size.MenuInset
		sh.beside = w >= findBesideW*scale
		leastList, leastPreview = inset+findListRows*sh.rowH, inset/2+findPreviewLines*line
		if sh.beside {
			leastList, leastPreview, gap = findListW*scale, findPreviewW*scale, separatorPoints
		}
	} else {
		p := room.initial() // a terminal's does not move
		sh.place = floatPlace{math.Floor(p.x), math.Floor(p.y), math.Floor(p.w), math.Floor(p.h)}
		w, h = sh.place.w-2, sh.place.h-s.findChrome(false, 0)
		sh.beside = w >= findBesideCols
		leastList, leastPreview = findListRows, findPreviewLines
		if sh.beside {
			leastList, leastPreview = findListCols, findPreviewC
		}
	}
	sh.total = max(h-gap, 0)
	if sh.beside {
		sh.total = max(w-gap, 0)
	}
	if share <= 0 {
		share = findShare
		if sh.beside {
			share = findShareBeside
		}
	}
	if sh.total < leastList+leastPreview { // short of both: each gives way alike
		sh.list = sh.total * leastList / (leastList + leastPreview)
	} else {
		sh.list = min(max(sh.total*share, leastList), sh.total-leastPreview)
	}
	sh.list = math.Round(sh.list)
	listH, previewW, previewH := sh.list, w, sh.total-sh.list
	if sh.beside {
		listH, previewW, previewH = h, sh.total-sh.list, h
	}
	sh.rows = max((listH-inset)/sh.rowH, 1)
	sh.lines, sh.cols = max((previewH-inset/2)/line, 1), max(int(previewW/column), 1)
	return sh
}

// findShapeNow is the window's layout in the frame as it is.
func (s *State) findShapeNow() findShape {
	return s.findShape(s.frameW, s.frameH, s.inWindow())
}

// findWinRows is how many results show whole.
func (s *State) findWinRows() int { return int(s.findShapeNow().rows) }

// findWinCount is how many rows the results have.
func (fw *findWindow) count() int {
	if fw.files {
		return len(fw.names)
	}
	return len(fw.search.rows)
}

// pressFindFrame takes a press on the window's edges, its header or the
// line between results and preview.
func (s *State) pressFindFrame(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	fw := &s.findWin
	if m.Target == idFindWinSplit {
		if m.Clicks == 2 { // back to the default, as a pane border's
			fw.share = 0
			s.keepFindPlace(fx)
			return true
		}
		fw.splitFrom = s.findShapeNow().list
		fw.split.press(m, floatDragThreshold)
		return true
	}
	if !s.inWindow() {
		return false
	}
	took, changed := fw.float.press(idFindWin, m, s.findRoom(s.frameW, s.frameH, true))
	if changed {
		s.keepFindPlace(fx)
	}
	return took
}

// dragFindSplit moves the line between results and preview with the
// pointer.
func (s *State) dragFindSplit(m flatte.MouseEvent) {
	fw := &s.findWin
	if !fw.split.move(m) {
		return
	}
	sh := s.findShapeNow()
	x, y := m.Point()
	column, line := s.cellSize(s.inWindow())
	by := (y - fw.split.originY) * line
	if sh.beside {
		by = (x - fw.split.originX) * column
	}
	if sh.total > 0 {
		fw.share = min(max((fw.splitFrom+by)/sh.total, 0.01), 1)
		fw.share = s.findShapeNow().list / sh.total // as far as it goes
	}
}

// findWinWheel scrolls what the pointer is over: the preview, else the
// results.
func (s *State) findWinWheel(m flatte.MouseEvent, fx flatte.Effects[State]) {
	fw := &s.findWin
	if strings.HasPrefix(m.Target, idFindWinPreview) {
		by := wheelBy(m)
		if !s.smooth(m) {
			fw.preview.scroll.wheel += by
			by = math.Trunc(fw.preview.scroll.wheel)
			fw.preview.scroll.wheel -= by
		}
		s.scrollFindPreview(by, fx)
		return
	}
	sh := s.findShapeNow()
	if !m.HasPrecise {
		fw.wheel(m, fw.count(), int(sh.rows))
		return
	}
	fw.wheelRest += m.ScrollLines() * s.line / sh.rowH // a trackpad's lines are shorter than a row
	rows := int(fw.wheelRest)
	fw.wheelRest -= float64(rows)
	fw.scrollRows(rows, fw.count(), int(sh.rows))
}

// keepFindPlace keeps where the window is, its divider and whether it shows
// the replace field, for the user
// rather than the workspace: Penne's other windows take them now, a launch
// later.
func (s *State) keepFindPlace(fx flatte.Effects[State]) {
	fw := &s.findWin
	for _, w := range s.shared().each() {
		if w.s != s {
			w.s.findWin.float.kept, w.s.findWin.share = fw.float.kept, fw.share
			if !w.s.findWin.open { // what is typed there stays in view
				w.s.findWin.replace = fw.replace
			}
		}
	}
	dir := s.restore.dir
	if dir == "" {
		return
	}
	k := fw.float.kept
	place, ticket := restore.Place{X: k.x, Y: k.y, W: k.w, H: k.h, Share: fw.share, Replace: fw.replace}, writes.ticket()
	flatte.Go(fx, "findwin.place",
		func(context.Context) (struct{}, error) {
			return struct{}{}, writes.write(restore.PlacesFile(dir), ticket, func() error { return restore.SavePlace(dir, idFindWin, place) })
		},
		func(s *State, _ struct{}, err error) {
			if err != nil {
				s.notice = "Could not keep the window's place: " + err.Error()
			}
		})
}

// applyFindPlace puts the window where it was kept.
func (s *State) applyFindPlace(p restore.Place) {
	fw := &s.findWin
	fw.share, fw.replace = p.Share, p.Replace
	fw.float.kept = floatPlace{}
	if p.W > 0 && p.H > 0 {
		fw.float.kept = floatPlace{p.X, p.Y, p.W, p.H}
	}
}

// findWinPanel is the window: the mode and status over the query and its
// options, the results, and the preview.
func (s *State) findWinPanel(frameW, frameH int, g bool, p *theme.Palette) layout.Node {
	fw := &s.findWin
	sr := &fw.search
	h := layout.Fixed(1)
	if g {
		h = layout.ControlSize()
	}
	field := func(id string, placeholder, tip string) layout.Node {
		in := sr.fieldOf(id).Layout(s.sid(sr, id), sr.field == id)
		in.Placeholder, in.W, in.H, in.Tooltip = placeholder, layout.Grow(1), h, tip
		return in
	}
	toggle := func(id, text, tip string, on bool) layout.Node {
		return kit.ToggleButton{ID: s.sid(sr, id), Label: text, Tooltip: tip, On: on}.Layout()
	}
	button := func(id, text, tip string) layout.Node {
		return layout.Button{NodeBase: layout.NodeBase{ID: id, H: h, Tooltip: tip, Box: layout.Box{Round: true, Interactive: true}},
			Label: text, Style: subtle, Plain: true}
	}
	line := func(kids ...layout.Node) layout.Node {
		return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: h, Gap: 1, PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: kids}
	}
	mode, status := 0, sr.status()
	if fw.files {
		mode, status = 1, ""
		if sr.query.Value != "" && (fw.namesFor == sr.query.Value || len(fw.names) > 0) {
			status = fmt.Sprintf("%d file%s", len(fw.names), plural(len(fw.names)))
		}
	}
	head := []layout.Node{
		kit.Segmented{ID: idFindWinMode, Options: findWinModes, Selected: mode, Tooltip: s.tip("Find in Files", mFindInFiles) + "\n" + s.tip("Find Files", mFindFiles)}.Layout(),
		layout.NewSpacer(),
		layout.Label{Text: status, Style: subtle, Truncate: true},
	}
	if !fw.files && len(sr.rows) > 0 {
		head = append(head, button(idFindWinKeep, "Open in Pane", "Keep the results in the Find in Files pane  "+applyKeys(g)))
	}
	sh := s.findShape(frameW, frameH, g)
	apart := layout.Col{NodeBase: layout.NodeBase{H: layout.Points(sh.gap).Cells(0), NoPadding: true}}
	content := []layout.Node{layout.Col{NodeBase: layout.NodeBase{ID: idFindWin + floatHead, W: layout.Grow(1), NoPadding: true}, Children: []layout.Node{apart, line(head...)}}, apart}
	if fw.files {
		content = append(content, line(field(idSearchQuery, "File name", "")), apart)
	} else {
		// The arrow leads the query; the lines under it start where it does.
		arrow := kit.Action{ID: idFindWinArrow, Icon: layout.IconDisclosureClosed, Glyph: "▸", Tooltip: s.tip("Replace", mReplaceInFiles), Label: "Show replace"}
		if fw.replace {
			arrow.Icon, arrow.Glyph, arrow.Label = layout.IconDisclosureOpen, "▾", "Hide replace"
		}
		lead := kit.Action{Icon: layout.IconBlank, Glyph: " "}.Layout()
		content = append(content,
			line(arrow.Layout(), field(idSearchQuery, "Find in files", ""),
				toggle(idSearchCase, "Aa", commandTip(g, "Match case", "⌥⌘C"), sr.opts.Case),
				toggle(idSearchRegex, ".*", commandTip(g, "Regular expression", "⌥⌘R"), sr.opts.Regex),
				toggle(idSearchWord, "W", commandTip(g, "Whole words", "⌥⌘W"), sr.opts.Word)), apart)
		if fw.replace {
			content = append(content, line(lead, field(idSearchReplace, "Replace", "Regular expressions: $1 or ${name} for a group"),
				button(s.sid(sr, idSearchReplaceAll), "Replace All", "Replace every result not excluded")), apart)
		}
		content = append(content, line(lead, field(idSearchInclude, "Files to include", "Globs, comma-separated: *.go, cmd"),
			field(idSearchExclude, "Files to exclude", "Globs, comma-separated: vendor, *_test.go")), apart)
	}
	list, preview := s.findWinList(sh, g, p), s.findPreviewNode(sh, p)
	parts := layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), NoPadding: true}
	var body layout.Node
	if sh.beside {
		body = layout.Row{NodeBase: parts, Align: layout.AlignStretch, Children: []layout.Node{list, findDivider(true, g), preview}}
	} else {
		body = layout.Col{NodeBase: parts, Children: []layout.Node{list, findDivider(false, g), preview}}
	}
	content = append(content, layout.Rule{Hairline: true}, body)
	column, lineH := s.cellSize(g)
	return floatNode(idFindWin, sh.place, g, column, lineH, content...)
}

// findDivider is the line between results and preview, dragged; as faint as
// the panel's other lines, which stand on its raised fill.
func findDivider(beside, g bool) layout.Node {
	base := layout.NodeBase{ID: idFindWinSplit, W: layout.Grow(1), H: layout.Fixed(1), Box: layout.Box{Resize: layout.ResizeRows}}
	glyph := "─"
	if beside {
		base.W, base.H, base.Box.Resize, glyph = layout.Fixed(1), layout.Grow(1), layout.ResizeColumns, "│"
	}
	if !g {
		return rule{NodeBase: base, glyph: glyph, across: !beside}
	}
	base.Box.Fill = layout.FillPressed
	if beside {
		base.W = layout.Points(separatorPoints)
	} else {
		base.H = layout.Points(separatorPoints)
	}
	return layout.Col{NodeBase: base}
}

// findWinList is the results, scrolled to the first row shown: those in
// view, and the room of the rest.
func (s *State) findWinList(sh findShape, g bool, pal *theme.Palette) layout.Node {
	fw := &s.findWin
	sr := &fw.search
	count := fw.count()
	top := max(min(fw.top, count-int(sh.rows)), 0)
	first, end := max(top-1, 0), min(top+int(math.Ceil(sh.rows))+1, count) // one more each way: rows show in part
	first = min(first, end)
	// Offsets and room come from one row height, so they agree far down.
	points := func(rows int) int { return int(math.Round(float64(rows) * sh.rowH)) }
	room := func(rows int) layout.Node {
		return layout.Col{NodeBase: layout.NodeBase{H: layout.Points(points(rows)).Cells(rows), NoPadding: true}}
	}
	rows, kinds := []layout.Node{room(first)}, codePaletteOf(pal).kinds
	for i := first; i < end; i++ {
		rows = append(rows, s.findWinRow(i, g, kinds))
	}
	if count == 0 && sr.query.Value != "" && (fw.files && fw.namesFor == sr.query.Value || !fw.files && sr.done.ended) {
		rows = append(rows, layout.Label{NodeBase: layout.NodeBase{H: layout.MenuRowSize(), PadLeft: 1, PadRight: 1}, Text: "No results", Style: subtle, Truncate: true})
	}
	rows = append(rows, room(count-end))
	view := layout.Scroll{NodeBase: layout.NodeBase{ID: idFindWinView, W: layout.Grow(1), H: layout.Grow(1), NoPadding: true, Access: layout.Access{Role: layout.AccessList}},
		Child: layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), NoPadding: true}, Children: rows}}
	if g {
		view.OffsetPoints = float64(points(top))
	} else {
		view.OffsetY = top
	}
	side := layout.Col{NodeBase: layout.NodeBase{W: layout.MenuInsetSize(), NoPadding: true}}
	edge := layout.Col{NodeBase: layout.NodeBase{H: layout.MenuInsetSize(), NoPadding: true}}
	size := layout.Points(int(sh.list)).Cells(int(sh.list))
	base := layout.NodeBase{W: layout.Grow(1), H: size, NoPadding: true}
	if sh.beside {
		base.W, base.H = size, layout.Grow(1)
	}
	return layout.Col{NodeBase: base, Children: []layout.Node{
		edge,
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), NoPadding: true}, Align: layout.AlignStretch, Children: []layout.Node{side, view, side}},
		edge,
	}}
}

// findWinRow is result row i, a menu's height; a file's folder gives way
// before its name.
func (s *State) findWinRow(i int, g bool, kinds map[syntax.Kind]lipgloss.Style) layout.Node {
	fw := &s.findWin
	if fw.files {
		return s.findNameRow(i, g)
	}
	sr := &fw.search
	r := s.searchRow(sr, i, true, g)
	r.Menu = true
	switch row := sr.rows[i]; row.kind {
	case searchHit:
		return hitRowFit(r, row.hit, func(text string, from, to int) []layout.Run { return s.hitRuns(sr, i, text, from, to, kinds) })
	case searchFile:
		return fileRowFit(r, row.label, func(dir string) []layout.Run { return sr.fileRuns(i, dir) })
	}
	return r.Layout()
}

// findNameRow is Find Files' row i: the name, the query accented, and its
// folder.
func (s *State) findNameRow(i int, g bool) layout.Node {
	fw := &s.findWin
	f := fw.names[i]
	name, dir := baseName(f.Rel), parentPath(f.Rel)
	if f.Root != rootID {
		dir = strings.TrimSuffix(s.sectionName(f.Root)+"/"+dir, "/")
	}
	full := name
	if dir != "" {
		full = dir + "/" + name
	}
	title := treeFindRuns(name, f.from, f.to)
	r := kit.ListRow{ID: idFindWinNames + strconv.Itoa(i), Selected: i == fw.cursor, Active: true, Menu: true, Plain: true, KeepEnd: kit.NameEnd(name), Tooltip: full}
	if g {
		r.Icon, r.IconColor = fileIcon(f.Rel), s.fileIconColor(f.Rel)
	}
	return fileRowFit(r, full, func(dir string) []layout.Run {
		if dir == "" {
			return title
		}
		return append(slices.Clone(title), layout.Run{Text: "  " + dir, Style: subtle})
	})
}
