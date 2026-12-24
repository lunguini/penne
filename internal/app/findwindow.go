package app

import (
	"context"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/workspace"
)

// The Find window floats over the frame, as JetBrains' Find in Files
// dialog does: a query with the pane's toggles, globs and replace field,
// the results grouped by file, and the picked hit's lines under them,
// highlighted. Enter opens the hit and closes the window; ⌘↩ (or Open in
// Pane) moves the results into the Find in Files pane to keep them. Its
// other mode, Find Files, matches file names: the query anywhere in a
// name, any case, the file's start as the preview.
//
// Its search is a searchState of its own (findWindow.search), drawn and
// replaced by the pane's code; its layout IDs are the pane's with
// "findwin" for "search" (State.sid).

// Layout IDs of the window; its fields and rows are the pane's through sid.
const (
	idFindWin       = "findwin"
	idFindWinAnchor = "findwin.anchor"
	idFindWinMode   = "findwin.mode"
	idFindWinKeep   = "findwin.keep"
	idFindWinNames  = "findwin.name:" // a Find Files row, by index
	previewContext  = 4               // lines around a hit its preview shows
	findWinMost     = 10              // result rows shown at once
	findWinWidth    = 110             // columns, at most
	findWinPoints   = 860             // width in a window, at most
	namePreviewMax  = 2*previewContext + 1
)

// Find window modes, the segmented control's options in order.
var findWinModes = []string{"Text", "Files"}

// findWindow is the window: open, its mode, its search (Text), its name
// matches (Files), the picked name and the first result row shown (a
// Text search picks through its own sel), and the preview.
type findWindow struct {
	listScroll
	open    bool
	files   bool // Find Files: names, not text
	search  searchState
	names   []search.File
	preview findPreview
}

// findPreview is the lines the preview shows: key says for what (a hit's
// place, or a file), first is lines[0]'s number (0-based), and hit the
// line with the match (-1: none) at bytes from to to.
type findPreview struct {
	key      string
	note     string // in place of lines: loading, or why there are none
	first    int
	lines    []string
	spans    [][]syntax.Span
	hit      int
	from, to int
}

// openFindWindow shows the window in Text (or Files) mode with the
// keyboard in its query, seeded from a one-line selection, all selected.
func (s *State) openFindWindow(files bool, fx flatte.Effects[State]) {
	fw := &s.findWin
	if !fw.open {
		s.closeOverlay()
	}
	sr := &fw.search
	if f := s.currentFile(); f.ready() && !fw.open {
		if q := f.doc.SeedQuery(); q != "" {
			s.cancelFieldPaste(&sr.query)
			sr.query = flatui.TextField{}
			sr.query.InsertText(q)
		}
	}
	fw.open, fw.files = true, files
	sr.field, sr.replacing = idSearchQuery, sr.repl.Value != ""
	sr.query.SelectAll()
	s.findWinChanged(fx)
}

// openReplaceInFiles opens the window in Text mode with the keyboard in
// its replace field and the previews on.
func (s *State) openReplaceInFiles(fx flatte.Effects[State]) {
	s.openFindWindow(false, fx)
	sr := &s.findWin.search
	sr.field, sr.replacing = idSearchReplace, true
	sr.repl.SelectAll()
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
}

// findWinChanged follows a change to what the window asks: Text searches
// again (when it asks something new), Files lists the names anew; either
// way the preview follows.
func (s *State) findWinChanged(fx flatte.Effects[State]) {
	fw := &s.findWin
	if fw.files {
		s.findNames()
	} else {
		before := fw.search.asked
		s.searchNow(&fw.search, fx)
		if fw.search.asked != before {
			fw.top = 0
		}
	}
	s.followFindPreview(fx)
}

// findNames lists the files whose name holds the query, any case: those
// whose name starts with it first, then in Files' order.
func (s *State) findNames() {
	fw := &s.findWin
	fw.names, fw.cursor, fw.top = nil, 0, 0
	matcher := newNameMatcher(fw.search.query.Value)
	if len(matcher) == 0 {
		return
	}
	for _, f := range s.searchFiles() {
		if _, _, ok := matcher.find(baseName(f.Rel)); ok {
			f.Text = nil
			fw.names = append(fw.names, f)
			if len(fw.names) == s.deps.searchLimit {
				break
			}
		}
	}
	slices.SortStableFunc(fw.names, func(a, b search.File) int {
		pa, pb := matcher.prefix(baseName(a.Rel)), matcher.prefix(baseName(b.Rel))
		switch {
		case pa == pb:
			return 0
		case pa:
			return -1
		}
		return 1
	})
}

// treePath is a searched file's ID in Files.
func treePath(f search.File) string {
	if f.Root == rootID {
		return f.Rel
	}
	return f.Root + "/" + f.Rel
}

// followFindPreview points the preview at what is picked: a hit's lines
// come with it; a file's start is read off the loop (an open one's from
// its editor).
func (s *State) followFindPreview(fx flatte.Effects[State]) {
	fw := &s.findWin
	if !fw.files {
		s.syncFindPreview()
		return
	}
	if fw.cursor < 0 || fw.cursor >= len(fw.names) {
		fw.preview = findPreview{}
		return
	}
	f := fw.names[fw.cursor]
	path := treePath(f)
	if fw.preview.key == path {
		return
	}
	if open, ok := s.files[path]; ok && open.ready() {
		fw.preview = previewOf(path, open.doc.Text().LinesRange(nil, 0, namePreviewMax), 0, -1, 0, 0)
		return
	}
	fw.preview = findPreview{key: path, note: "Loading…"}
	disk := f.Path
	flatte.Latest(fx, "findwin.preview",
		func(context.Context) (findPreview, error) {
			if fi, err := os.Stat(disk); err == nil && fi.Size() > search.MaxFileBytes {
				return findPreview{key: path, note: "Too large to preview"}, nil
			}
			file, err := workspace.ReadPath(disk)
			if err != nil {
				return findPreview{}, err
			}
			return previewOf(path, file.Lines[:min(len(file.Lines), namePreviewMax)], 0, -1, 0, 0), nil
		},
		func(s *State, p findPreview, err error) {
			if err != nil { // binary, gone, unreadable
				p = findPreview{key: path, note: "No preview"}
			}
			if s.findWin.preview.key == p.key {
				s.findWin.preview = p
			}
		})
}

// syncFindPreview shows the picked hit with the lines around it.
func (s *State) syncFindPreview() {
	fw := &s.findWin
	sr := &fw.search
	i := sr.hitAt(sr.sel)
	if i < 0 {
		fw.preview = findPreview{}
		return
	}
	row := sr.rows[i]
	h := row.hit
	key := row.path + ":" + strconv.Itoa(h.Match.From.Line) + ":" + strconv.Itoa(h.Match.From.Col)
	if fw.preview.key == key {
		return
	}
	lines := append(append(slices.Clone(h.Before), h.Text), h.After...)
	fw.preview = previewOf(row.path, lines, h.Match.From.Line-len(h.Before), len(h.Before), h.Match.From.Col, h.Match.To.Col)
	fw.preview.key = key
}

// previewOf is lines of path from line first, highlighted as path's
// language, the match on line hit (-1: none) at [from, to).
func previewOf(path string, lines []string, first, hit, from, to int) findPreview {
	p := findPreview{key: path, first: first, lines: lines, hit: hit, from: from, to: to}
	if r, ok := syntax.Highlight(path, lines); ok {
		p.spans = r.Lines
	}
	return p
}

// findWinKey handles a key while the window is open: the mode's commands
// switch it, Up and Down pick, Enter opens, ⌘↩ keeps the results in the
// pane, Tab walks the fields, ⌥⌘C/R/W flip the toggles; the rest types.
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
	case k.Key == flatte.KeyPageUp:
		s.moveFindPick(-s.findWinRows(), fx)
		return
	case k.Key == flatte.KeyPageDown:
		s.moveFindPick(s.findWinRows(), fx)
		return
	case k.Key == flatte.KeyTab:
		if !fw.files {
			sr.stepField(searchFields[:len(searchFields)-1], k.Mod.Contains(flatte.ModShift))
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
		if fw.cursor < 0 || fw.cursor >= len(fw.names) {
			return
		}
		path := treePath(fw.names[fw.cursor])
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
	switch m.Button {
	case flatte.MouseWheelUp, flatte.MouseWheelDown:
		count := len(sr.rows)
		if fw.files {
			count = len(fw.names)
		}
		fw.wheel(m, count, s.findWinRows())
		return
	case flatte.MouseLeft:
	default:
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
		s.syncFindPreview()
		return
	case strings.HasPrefix(m.Target, idFindWin):
		return // inside the window
	default:
		s.closeFindWindow()
		return
	}
	s.findWinChanged(fx)
}

// findWinPanel is the window: the mode and status over the query and its
// options, the results, and the preview, a kit.Popover dialog.
func (s *State) findWinPanel(frameW int, g bool, p *theme.Palette) layout.Node {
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
	mode := 0
	if fw.files {
		mode = 1
	}
	status := fmt.Sprintf("%d file%s", len(fw.names), plural(len(fw.names)))
	if fw.files && sr.query.Value == "" {
		status = ""
	}
	head := []layout.Node{kit.Segmented{ID: idFindWinMode, Options: findWinModes, Selected: mode, Tooltip: s.tip("Find in Files", mFindInFiles) + "\n" + s.tip("Find Files", mFindFiles)}.Layout(), layout.NewSpacer()}
	if !fw.files {
		status = sr.status()
		if len(sr.rows) > 0 {
			head = append(head, button(idFindWinKeep, "Open in Pane", "Keep the results in the Find in Files pane  "+applyKeys(g)))
		}
	}
	head = slices.Insert(head, 2, layout.Node(layout.Label{Text: status, Style: subtle}))
	var fields []layout.Node
	if fw.files {
		fields = append(fields, line(field(idSearchQuery, "File name", "")))
	} else {
		fields = append(fields,
			line(field(idSearchQuery, "Find in files", ""),
				toggle(idSearchCase, "Aa", commandTip(g, "Match case", "⌥⌘C"), sr.opts.Case),
				toggle(idSearchRegex, ".*", commandTip(g, "Regular expression", "⌥⌘R"), sr.opts.Regex),
				toggle(idSearchWord, "W", commandTip(g, "Whole words", "⌥⌘W"), sr.opts.Word)),
			line(field(idSearchReplace, "Replace", "Regular expressions: $1 or ${name} for a group"),
				button(s.sid(sr, idSearchReplaceAll), "Replace All", "Replace every result not excluded")),
			line(field(idSearchInclude, "Files to include", "Globs, comma-separated: *.go, cmd"),
				field(idSearchExclude, "Files to exclude", "Globs, comma-separated: vendor, *_test.go")))
	}
	rows, empty := s.findWinResults(g)
	return kit.Popover{ID: idFindWin, Anchor: idFindWinAnchor, Width: findWinSize(frameW, g), Header: head, Children: fields,
		Rows: rows, ListRows: s.findWinRows(), Empty: empty, Preview: s.findWinPreview(p)}.Layout()
}

// findWinSize is the window's width: findWinWidth columns, less in a
// narrow frame, at most findWinPoints in a window.
func findWinSize(frameW int, g bool) layout.Size {
	return panelWidth(frameW, g, findWinWidth, findWinPoints)
}

// findWinRows is how many results show: less than findWinMost where a low
// window has no room for them over the preview.
func (s *State) findWinRows() int {
	if s.line <= 0 {
		return findWinMost
	}
	preview := math.Ceil(namePreviewMax * s.line / s.design().Size.Control)
	return min(findWinMost, s.popoverRows(findWinMost, 5+int(preview)))
}

// findWinResults is the rows shown (the Popover holds the list
// findWinRows() tall, so the preview stays put) and what an empty list says.
func (s *State) findWinResults(g bool) ([]kit.ListRow, string) {
	fw := &s.findWin
	sr := &fw.search
	count := len(sr.rows)
	if fw.files {
		count = len(fw.names)
	}
	var rows []kit.ListRow
	for i := fw.top; i < min(fw.top+s.findWinRows(), count); i++ {
		if fw.files {
			rows = append(rows, s.findNameRow(i, g))
		} else {
			rows = append(rows, s.searchRow(sr, i, true, g))
		}
	}
	if count == 0 && sr.query.Value != "" && (fw.files || sr.done.ended) {
		return rows, "No results"
	}
	return rows, ""
}

// findNameRow is Find Files' row i: the name, the query accented, and its
// folder.
func (s *State) findNameRow(i int, g bool) kit.ListRow {
	fw := &s.findWin
	f := fw.names[i]
	name, dir := baseName(f.Rel), parentPath(f.Rel)
	if f.Root != rootID {
		dir = strings.TrimSuffix(s.sectionName(f.Root)+"/"+dir, "/")
	}
	at := strings.Index(strings.ToLower(name), strings.ToLower(fw.search.query.Value))
	runs := []layout.Run{{Text: name, Style: body}}
	if q := fw.search.query.Value; at >= 0 && q != "" {
		runs = []layout.Run{{Text: name[:at], Style: body}, {Text: name[at : at+len(q)], Style: matchStyle()}, {Text: name[at+len(q):], Style: body}}
	}
	if dir != "" {
		runs = append(runs, layout.Run{Text: "  " + dir, Style: subtle})
	}
	r := kit.ListRow{ID: idFindWinNames + strconv.Itoa(i), Runs: runs, Selected: i == fw.cursor, Active: true, Plain: true, KeepEnd: kit.NameEnd(name)}
	if g {
		r.Icon, r.IconColor = fileIcon(f.Rel), s.fileIconColor(f.Rel)
	}
	return r
}

// findWinPreview is the preview: the lines with their numbers, highlighted,
// the match marked; a note when there are none.
func (s *State) findWinPreview(p *theme.Palette) layout.Node {
	pv := s.findWin.preview
	box := layout.NodeBase{ID: idFindWin + ".preview", W: layout.Grow(1), PadLeft: 1, PadRight: 1}
	if len(pv.lines) == 0 {
		return layout.Label{NodeBase: box, Text: pv.note + strings.Repeat("\n", namePreviewMax-1), Style: subtle}
	}
	pal := codePaletteOf(p)
	st := codeStyle{kinds: pal.kinds, match: bg(p.Match), tabs: s.tabStops()}
	cols := len(strconv.Itoa(pv.first+len(pv.lines))) + 2
	out := make([]string, 0, namePreviewMax)
	for i, line := range pv.lines {
		var spans []syntax.Span
		if i < len(pv.spans) {
			spans = pv.spans[i]
		}
		var sel lineSel
		gutter := pal.gutter
		if i == pv.hit {
			sel.marks, gutter = [][2]int{{pv.from, pv.to}}, pal.gutterCur
		}
		out = append(out, gutter.Render(fmt.Sprintf("%*d  ", cols-2, pv.first+i+1))+renderLine(line, spans, sel, st))
	}
	for len(out) < namePreviewMax { // the window keeps its height
		out = append(out, "")
	}
	return layout.Text{NodeBase: box, String: strings.Join(out, "\n")}
}
