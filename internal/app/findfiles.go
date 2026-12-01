package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/workspace"
)

// Find in Files is a side pane: a query with the find bar's toggles, globs
// to include and exclude, and the matches in every folder of Files,
// grouped by folder and file. The search runs off the loop, its results
// streaming in, and starts again (the old one cancelled) whenever what is
// asked changes.

// Layout IDs of the Find in Files pane.
const (
	idSearchPane    = "search"
	idSearchQuery   = "search.query"
	idSearchInclude = "search.include"
	idSearchExclude = "search.exclude"
	idSearchCase    = "search.case"
	idSearchRegex   = "search.regex"
	idSearchWord    = "search.word"
	idSearchView    = "search.view"
	idSearchContent = "search.content"
	searchRowPrefix = "search.row:"
	searchLimit     = 2000 // hits listed by default (deps.searchLimit); the note says when there are more
)

// searchState is the pane: its fields and toggles, what the results are
// for, and the results as rows, built as they arrive.
type searchState struct {
	query, include, exclude flatui.TextField
	opts                    editor.SearchOptions
	field                   string // the field with the keyboard ("": the results)

	scope   *flatte.Scope // the running search's: cancelled when another starts
	asked   searchAsk     // what the results are for
	rows    []searchRow
	running bool
	done    searchDone
	sel     int // the row picked; -1 none
	scroll  glide
	lines   listLines // the results' height and a row's, from the last layout
}

// searchAsk is what a search is for: a change starts another.
type searchAsk struct {
	text             string
	opts             editor.SearchOptions
	include, exclude string
	roots            string
}

// searchDone is how the last search ended.
type searchDone struct {
	ended              bool
	truncated          bool
	err                error
	files, hits, skips int
}

// searchRow is one row of results: a folder of Files (with several), a
// file, or a hit in it.
type searchRow struct {
	kind    searchRowKind
	section string // the folder's tree ID
	label   string
	path    string // the file's tree ID
	count   int    // a file's hits
	hit     search.Hit
}

type searchRowKind uint8

const (
	searchSection searchRowKind = iota
	searchFile
	searchHit
)

// openSearch shows the pane with the keyboard in its query (seeded from a
// one-line selection in the editor), all of it selected.
func (s *State) openSearch(fx flatte.Effects[State]) {
	sr := &s.search
	if f := s.currentFile(); f.ready() {
		if q := f.doc.SeedQuery(); q != "" {
			s.cancelFieldPaste(&sr.query)
			sr.query = flatui.TextField{}
			sr.query.InsertText(q)
		}
	}
	s.hideSearch = false
	s.focus.Select(int(PaneSearch))
	sr.field = idSearchQuery
	sr.query.SelectAll()
	s.searchNow(fx)
}

// searchFiles is every file Find in Files searches: the tree's, in Files'
// order, less what it leaves out (gitignored files and Files ▸ Hide), an
// open file's unsaved text in place of its disk's.
func (s *State) searchFiles() []search.File {
	var out []search.File
	add := func(section, top string, es []workspace.Entry) {
		var walk func([]workspace.Entry)
		walk = func(es []workspace.Entry) {
			for _, e := range es {
				if e.Ignored || s.hiddenEntry(e) {
					continue
				}
				if e.Dir {
					walk(e.Children)
					continue
				}
				f := search.File{Root: section, Rel: strings.TrimPrefix(e.Path, top+"/"), Path: onDisk(s.rootAbs(), e.Path)}
				if open, ok := s.files[e.Path]; ok && open.ready() && open.doc.Dirty() {
					t := open.doc.Text()
					f.Text = &t
				}
				out = append(out, f)
			}
		}
		walk(es)
	}
	add(rootID, "", s.entries.Children)
	for _, f := range s.folders {
		add(f.path, f.path, f.entries.Children)
	}
	return out
}

// askNow is what the pane asks for now.
func (s *State) askNow() searchAsk {
	sr := &s.search
	roots := s.root
	for _, f := range s.folders {
		roots += "\x00" + f.path
	}
	return searchAsk{text: sr.query.Value, opts: sr.opts, include: sr.include.Value, exclude: sr.exclude.Value, roots: roots}
}

// searchNow starts a search for what the pane asks, unless the results are
// for it already; the one running is cancelled.
func (s *State) searchNow(fx flatte.Effects[State]) {
	sr := &s.search
	ask := s.askNow()
	if ask == sr.asked && (sr.running || sr.done.ended) {
		return
	}
	if sr.scope != nil {
		sr.scope.Cancel()
	}
	sr.asked, sr.rows, sr.sel, sr.done, sr.running, sr.scroll = ask, nil, -1, searchDone{}, ask.text != "", glide{}
	if ask.text == "" {
		sr.scope = nil
		return
	}
	files, limit := s.searchFiles(), s.deps.searchLimit
	q := search.Query{Text: ask.text, Options: ask.opts, Include: globs(ask.include), Exclude: globs(ask.exclude)}
	sr.scope = flatte.NewScope(fx, "search")
	flatte.ScopeStream(sr.scope, fx,
		func(ctx context.Context, emit func(search.Batch)) { search.Run(ctx, files, q, limit, emit) },
		func(s *State, b search.Batch) { s.searchArrived(b) })
}

// globs splits a comma-separated list of globs.
func globs(list string) []string {
	var out []string
	for g := range strings.SplitSeq(list, ",") {
		if g = strings.TrimSpace(g); g != "" {
			out = append(out, g)
		}
	}
	return out
}

// searchArrived adds a batch's results as rows: a file's under its folder
// (when Files has several), its hits under it.
func (s *State) searchArrived(b search.Batch) {
	sr := &s.search
	for _, r := range b.Results {
		section := r.File.Root
		if len(s.folders) > 0 && (len(sr.rows) == 0 || s.searchSectionOf(len(sr.rows)-1) != section) {
			sr.rows = append(sr.rows, searchRow{kind: searchSection, section: section, label: s.sectionName(section)})
		}
		path := r.File.Rel
		if section != rootID {
			path = section + "/" + r.File.Rel
		}
		sr.rows = append(sr.rows, searchRow{kind: searchFile, section: section, label: r.File.Rel, path: path, count: len(r.Hits)})
		for _, h := range r.Hits {
			sr.rows = append(sr.rows, searchRow{kind: searchHit, section: section, path: path, hit: h})
		}
		sr.done.files++
		sr.done.hits += len(r.Hits)
	}
	if b.Done {
		sr.running = false
		sr.done.ended, sr.done.truncated, sr.done.err, sr.done.skips = true, b.Truncated, b.Err, b.Skipped
	}
	if sr.sel < 0 {
		sr.sel = s.nextHit(-1, 1)
	}
}

// searchSectionOf is the folder row i's results are in.
func (s *State) searchSectionOf(i int) string { return s.search.rows[i].section }

// sectionName is a folder's name in Files.
func (s *State) sectionName(id string) string {
	if id == rootID {
		return baseName(s.rootAbs())
	}
	if f := s.folderOf(id); f != nil {
		return f.name
	}
	return filepath.Base(id)
}

// nextHit is the first file or hit row from i, d rows at a time; i when
// there is none.
func (s *State) nextHit(i, d int) int {
	rows := s.search.rows
	for j := i + d; j >= 0 && j < len(rows); j += d {
		if rows[j].kind != searchSection {
			return j
		}
	}
	return i
}

// searchStatus says how the search stands: how many hits in how many
// files, that the list stops at the cap, or why there is none.
func (s *State) searchStatus() string {
	sr := &s.search
	d := sr.done
	switch {
	case d.err != nil:
		return "Invalid pattern"
	case sr.query.Value == "":
		return ""
	case sr.running && d.hits == 0:
		return "Searching…"
	case d.hits == 0:
		return "No results"
	}
	msg := fmt.Sprintf("%d result%s in %d file%s", d.hits, plural(d.hits), d.files, plural(d.files))
	switch {
	case d.truncated:
		msg = fmt.Sprintf("Showing the first %d results in %d file%s", d.hits, d.files, plural(d.files))
	case sr.running:
		msg += " so far"
	}
	return msg
}

// searchPane is the pane: the query with the toggles, the globs, the
// status, and the results.
func (s *State) searchPane(frameW int, g bool) layout.Node {
	sr := &s.search
	focused := s.focused() == PaneSearch
	h := layout.Fixed(1)
	if g {
		h = layout.ControlSize()
	}
	field := func(id string, f *flatui.TextField, placeholder, tip string) layout.Node {
		in := f.Layout(id, focused && sr.field == id)
		in.Placeholder, in.W, in.H, in.Tooltip = placeholder, layout.Grow(1), h, tip
		return in
	}
	toggle := func(id, text, tip string, on bool) layout.Node {
		return kit.ToggleButton{ID: id, Label: text, Tooltip: tip, On: on}.Layout()
	}
	line := func(kids ...layout.Node) layout.Node {
		return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: h, Gap: 1, PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: kids}
	}
	// The query has the pane's width, the toggles under it.
	controls := layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), PanePadding: true, Gap: 1}, Children: []layout.Node{
		line(field(idSearchQuery, &sr.query, "Find in files", "")),
		line(toggle(idSearchCase, "Aa", "Match case  ⌥⌘C", sr.opts.Case),
			toggle(idSearchRegex, ".*", "Regular expression  ⌥⌘R", sr.opts.Regex),
			toggle(idSearchWord, "W", "Whole words  ⌥⌘W", sr.opts.Word),
			layout.NewSpacer()),
		line(field(idSearchInclude, &sr.include, "Files to include", "Globs, comma-separated: *.go, cmd")),
		line(field(idSearchExclude, &sr.exclude, "Files to exclude", "Globs, comma-separated: vendor, *_test.go")),
	}}
	var rows []layout.Node
	if status := s.searchStatus(); status != "" { // the count, or why there is none, over the results
		style := subtle
		if sr.done.err != nil {
			style = layout.TextStyle{Color: layout.ColorDanger}
		}
		rows = append(rows, inset(layout.Label{NodeBase: layout.NodeBase{PadBottom: 1}, Text: status, Style: style, Wrap: true}))
	}
	first, end, per := sr.lines.window(len(sr.rows), sr.scroll.at)
	rows = append(rows, s.listSpacer(first, per))
	for i := first; i < end; i++ {
		rows = append(rows, s.searchRowNode(i, focused && sr.field == "", g))
	}
	rows = append(rows, s.listSpacer(len(sr.rows)-end, per))
	content := layout.Col{NodeBase: layout.NodeBase{ID: idSearchContent, W: layout.Grow(1)}, Children: rows}
	view := s.scrolled(layout.Scroll{NodeBase: layout.NodeBase{ID: idSearchView, W: layout.Grow(1), H: layout.Grow(1), PanePadding: true}, Child: content}, sr.scroll)
	return layout.Col{NodeBase: layout.NodeBase{ID: idSearchPane, W: layout.Fixed(s.treeWidth(frameW)), H: layout.Grow(1), Box: s.paneBox()}, Children: []layout.Node{
		sectionTitle("Find in Files", focused),
		controls,
		hrule(g),
		view,
	}}
}

// searchRowNode is result row i: a folder, a file with its count, or a
// hit's line number and preview with the match accented.
func (s *State) searchRowNode(i int, focused, g bool) layout.Node {
	row := s.search.rows[i]
	r := kit.ListRow{ID: searchRowPrefix + strconv.Itoa(i), Selected: i == s.search.sel, Active: focused, Plain: true}
	switch row.kind {
	case searchSection:
		r.Title, r.Strong, r.Disclosure = row.label, true, kit.DisclosureNone
		if g {
			r.Icon = layout.IconFolder
		}
	case searchFile:
		dir, name := parentPath(row.label), baseName(row.label)
		r.Runs = []layout.Run{{Text: name, Style: body}}
		if dir != "" {
			r.Runs = append(r.Runs, layout.Run{Text: "  " + dir, Style: subtle})
		}
		r.Trailing = []layout.Node{layout.Label{Text: strconv.Itoa(row.count), Style: subtle}}
		r.KeepEnd = kit.NameEnd(name)
		if g {
			r.Icon = fileIcon(row.label)
		}
	case searchHit:
		h := row.hit
		r.Indent = 2
		r.Runs = []layout.Run{
			{Text: strconv.Itoa(h.Line+1) + "  ", Style: subtle},
			{Text: h.Preview[:h.PFrom], Style: body},
			{Text: h.Preview[h.PFrom:h.PTo], Style: matchStyle()},
			{Text: h.Preview[h.PTo:], Style: body},
		}
	}
	return r.Layout()
}

// openSearchRow shows row i's file at its hit (a file row: its first), in a
// preview tab; the keyboard stays in the pane unless focus says otherwise.
func (s *State) openSearchRow(i int, focus bool, fx flatte.Effects[State]) {
	rows := s.search.rows
	if i < 0 || i >= len(rows) || rows[i].kind == searchSection {
		return
	}
	if rows[i].kind == searchFile && i+1 < len(rows) {
		i++
	}
	row := rows[i]
	s.search.sel = i
	s.openAt(place{path: row.path, line: row.hit.Line + 1, col: row.hit.From + 1, end: row.hit.To + 1}, fx)
	if !focus {
		s.focus.Select(int(PaneSearch))
	}
}

// searchKey handles a key while the pane has focus: in a field it types
// (a change searches again), Tab and ⇧Tab walk the fields and results, ⌥⌘C,
// ⌥⌘R and ⌥⌘W flip the toggles; in the results arrows move (showing each
// hit) and Enter opens one in the editor. Escape goes back to the editor.
func (s *State) searchKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	sr := &s.search
	switch {
	case optionToggle(k, 'c'):
		sr.opts.Case = !sr.opts.Case
	case optionToggle(k, 'r'):
		sr.opts.Regex = !sr.opts.Regex
	case optionToggle(k, 'w'):
		sr.opts.Word = !sr.opts.Word
	case k.Key == flatte.KeyEscape:
		s.focus.Select(int(PaneEditor))
		return true
	case k.Key == flatte.KeyTab:
		return s.stepSearchField(k.Mod.Contains(flatte.ModShift))
	case sr.field != "":
		if k.Key == flatte.KeyEnter || k.Key == flatte.KeyDown && sr.field == idSearchExclude {
			sr.field = ""
			if sr.sel < 0 {
				sr.sel = s.nextHit(-1, 1)
			}
			return true
		}
		if !s.inputEvent(k, fx) {
			return false
		}
	default:
		return s.searchResultKey(k, fx)
	}
	s.searchNow(fx)
	return true
}

// stepSearchField moves the keyboard to the next field (or the previous),
// the results counting as one; past either end it reports false, and Tab
// moves focus on as anywhere else.
func (s *State) stepSearchField(back bool) bool {
	order := []string{idSearchQuery, idSearchInclude, idSearchExclude, ""}
	at := 0
	for i, id := range order {
		if id == s.search.field {
			at = i
		}
	}
	d := 1
	if back {
		d = -1
	}
	if at+d < 0 || at+d >= len(order) {
		return false
	}
	s.search.field = order[at+d]
	if f := s.searchField(s.search.field); f != nil {
		f.SelectAll()
	}
	return true
}

// searchField is the pane's field id.
func (s *State) searchField(id string) *flatui.TextField {
	switch id {
	case idSearchQuery:
		return &s.search.query
	case idSearchInclude:
		return &s.search.include
	case idSearchExclude:
		return &s.search.exclude
	}
	return nil
}

// searchResultKey moves through the results.
func (s *State) searchResultKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	sr := &s.search
	if len(sr.rows) == 0 {
		return false
	}
	page := max(int(sr.lines.view)-1, 1)
	at := sr.sel
	switch {
	case k.Key == flatte.KeyUp || isRune(k, 'k'):
		if at = s.nextHit(at, -1); at == sr.sel {
			sr.field = idSearchQuery // above the first: back to the query
			return true
		}
	case k.Key == flatte.KeyDown || isRune(k, 'j'):
		at = s.nextHit(at, 1)
	case k.Key == flatte.KeyPageUp:
		at = s.nextHit(max(at-page, 0)+1, -1)
	case k.Key == flatte.KeyPageDown:
		at = s.nextHit(min(at+page, len(sr.rows)-1)-1, 1)
	case k.Key == flatte.KeyHome:
		at = s.nextHit(-1, 1)
	case k.Key == flatte.KeyEnd:
		at = s.nextHit(len(sr.rows), -1)
	case k.Key == flatte.KeyEnter:
		s.openSearchRow(at, true, fx)
		return true
	default:
		return false
	}
	s.openSearchRow(at, false, fx) // each hit shows as it is reached
	view, content := s.glideLines(idSearchView, idSearchContent)
	sr.scroll.at = revealRow(sr.scroll.at, sr.sel, len(sr.rows), view, content, s.line <= 0)
	return true
}

// searchClick handles a press in the pane: a field takes the keyboard, a
// toggle flips, a row opens its hit in the editor.
func (s *State) searchClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Button != flatte.MouseLeft {
		return false
	}
	sr := &s.search
	switch m.Target {
	case idSearchQuery, idSearchInclude, idSearchExclude:
		s.focus.Select(int(PaneSearch))
		sr.field = m.Target
		s.inputEvent(m, fx)
		return true
	case idSearchCase:
		sr.opts.Case = !sr.opts.Case
	case idSearchRegex:
		sr.opts.Regex = !sr.opts.Regex
	case idSearchWord:
		sr.opts.Word = !sr.opts.Word
	case idSearchPane, idSearchView, idSearchContent:
		s.focus.Select(int(PaneSearch))
		sr.field = ""
		return true
	default:
		n, ok := strings.CutPrefix(m.Target, searchRowPrefix)
		if !ok {
			return false
		}
		if i, err := strconv.Atoi(n); err == nil {
			s.openSearchRow(i, true, fx)
		}
		return true
	}
	s.focus.Select(int(PaneSearch))
	s.searchNow(fx)
	return true
}

// mouseSearchScroll scrolls the results under the wheel.
func (s *State) mouseSearchScroll(m flatte.MouseEvent) bool {
	if m.Button != flatte.MouseWheelUp && m.Button != flatte.MouseWheelDown {
		return false
	}
	if m.Target != idSearchPane && m.Target != idSearchView && m.Target != idSearchContent && !strings.HasPrefix(m.Target, searchRowPrefix) {
		return false
	}
	s.glideBy(&s.search.scroll, m, idSearchView, idSearchContent)
	return true
}
