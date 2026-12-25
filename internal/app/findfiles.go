package app

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/syntax"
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
	query, repl, include, exclude flatui.TextField
	opts                          editor.SearchOptions
	field                         string // the field with the keyboard ("": the results)
	replacing                     bool   // the replace field was used: rows preview replacements and offer replacing (findreplace.go)
	job                           *replaceJob
	usages                        *usageList // the rows are a name's usages, no search's (usages.go); nil otherwise

	scope     *flatte.Scope    // the running search's: cancelled when another starts
	asked     searchAsk        // what the results are for
	searcher  *editor.Searcher // asked's query compiled; nil when it has none or is invalid
	rows      []searchRow
	running   bool
	done      searchDone
	sel       int             // the row picked; -1 none
	collapsed map[string]bool // groups folded, by groupKey (findgroups.go)
	scroll    glide
	lines     listLines // the results' height and a row's, from the last layout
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
	ended       bool
	truncated   bool
	err         error
	files, hits int
}

// searchRow is one row of results: a folder of Files (with several), a
// file, or a hit in it.
type searchRow struct {
	kind     searchRowKind
	section  string // the folder's tree ID
	label    string
	path     string              // the file's tree ID
	count    int                 // a file's hits
	disk     string              // a file's path on disk
	stamp    workspace.FileStamp // a file's stamp as the search read it (zero: its unsaved text was searched)
	hit      search.Hit
	digits   int  // how many a hit's file needs for its line numbers (0: count them)
	excluded bool // a hit left alone by replacing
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
	if sr.usages != nil { // kept until left
		s.setTool(toolSearch, true)
		s.focus.Select(int(PaneSearch))
		return
	}
	if f := s.currentFile(); f.ready() {
		if q := f.doc.SeedQuery(); q != "" {
			s.cancelFieldPaste(&sr.query)
			sr.query = flatui.TextField{}
			sr.query.InsertText(q)
		}
	}
	s.setTool(toolSearch, true)
	s.focus.Select(int(PaneSearch))
	sr.field, sr.replacing = idSearchQuery, sr.repl.Value != ""
	sr.query.SelectAll()
	s.searchNow(sr, fx)
}

// projectFiles lists every file Find in Files searches: the tree's, in
// Files' order, less what it leaves out (gitignored files and Files ▸ Hide),
// then the file index's in folders the tree has not read. What it returns
// lists them once for each scan, when first called, and reads only
// snapshots: call it off the loop. The list is shared: never written to.
func (s *State) projectFiles() func() []search.File {
	if s.fileList == nil {
		root, tree, unread := s.rootAbs(), s.treeFindData, s.pending // the maps are replaced, not changed, by the next scan
		hide, index := slices.Clone(s.settings.cfg.Files.Hide), maps.Clone(s.index.files)
		sections := []string{rootID}
		for _, f := range s.folders {
			sections = append(sections, f.path)
		}
		s.fileList = sync.OnceValue(func() []search.File { return listFiles(root, sections, tree, index, hide, unread) })
	}
	return s.fileList
}

func listFiles(rootAbs string, sections []string, tree treeFindSnapshot, index map[string][]string, hide []string, unread map[string]bool) []search.File {
	var out []search.File
	for i, section := range sections {
		top := ""
		if section != rootID {
			top = section
		}
		file := func(p string) {
			out = append(out, search.File{Root: section, Rel: strings.TrimPrefix(p, top+"/"), Path: onDisk(rootAbs, p)})
		}
		for p := range tree.files(i, len(sections)) {
			if !tree.ignored[p] {
				file(p)
			}
		}
		for p := range unlistedFiles(section, index[section], hide, tree.dirs, unread) {
			file(p)
		}
	}
	return out
}

// unsavedTexts are the open files' unsaved texts, by path on disk.
func (s *State) unsavedTexts() map[string]*buffer.Text {
	var out map[string]*buffer.Text
	for p, f := range s.files {
		if f.ready() && f.doc.Dirty() {
			if out == nil {
				out = map[string]*buffer.Text{}
			}
			t := f.doc.Text()
			out[onDisk(s.rootAbs(), p)] = &t
		}
	}
	return out
}

// withTexts is files with texts, by path, in place of the disk's.
func withTexts(files []search.File, texts map[string]*buffer.Text) []search.File {
	if len(texts) == 0 {
		return files
	}
	files = slices.Clone(files)
	for i := range files {
		files[i].Text = texts[files[i].Path]
	}
	return files
}

// searchFiles is projectFiles' list, now, with the open files' unsaved
// texts.
func (s *State) searchFiles() []search.File {
	return withTexts(s.projectFiles()(), s.unsavedTexts())
}

// askNow is what sr asks for now.
func (s *State) askNow(sr *searchState) searchAsk {
	roots := s.root
	for _, f := range s.folders {
		roots += "\x00" + f.path
	}
	return searchAsk{text: sr.query.Value, opts: sr.opts, include: sr.include.Value, exclude: sr.exclude.Value, roots: roots}
}

// searchNow starts a search for what sr (the pane's or the window's) asks,
// unless the results are for it already; the one running is cancelled.
func (s *State) searchNow(sr *searchState, fx flatte.Effects[State]) {
	if sr.usages != nil {
		return
	}
	ask := s.askNow(sr)
	if ask == sr.asked && (sr.running || sr.done.ended) {
		return
	}
	if sr.scope != nil {
		sr.scope.Cancel()
	}
	sr.asked, sr.rows, sr.sel, sr.done, sr.running, sr.scroll = ask, nil, -1, searchDone{}, ask.text != "", glide{}
	sr.collapsed = nil
	sr.searcher = nil
	if ask.text == "" {
		sr.scope = nil
		return
	}
	sr.searcher, _ = editor.NewSearcher(ask.text, ask.opts)
	files, texts, limit := s.projectFiles(), s.unsavedTexts(), s.deps.searchLimit
	q := search.Query{Text: ask.text, Options: ask.opts, Include: globs(ask.include), Exclude: globs(ask.exclude)}
	if sr == &s.findWin.search {
		q.Context = previewContext
	}
	scope := flatte.NewScope(fx, "search")
	sr.scope = scope
	flatte.ScopeStream(scope, fx,
		func(ctx context.Context, emit func(search.Batch)) {
			search.Run(ctx, withTexts(files(), texts), q, limit, emit)
		},
		func(s *State, b search.Batch) {
			if sr := s.searchOf(func(sr *searchState) bool { return sr.scope == scope }); sr != nil { // the window's results may have moved to the pane
				s.searchArrived(sr, b)
				s.colorHits(fx)
				if sr == &s.findWin.search {
					s.followFindPreview(fx)
				}
			}
		})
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

// searchArrived adds a batch's results to sr as rows: a file's under its
// folder (when Files has several), its hits under it.
func (s *State) searchArrived(sr *searchState, b search.Batch) {
	for _, r := range b.Results {
		section := r.File.Root
		if len(s.folders) > 0 && (len(sr.rows) == 0 || sr.rows[len(sr.rows)-1].section != section) {
			sr.rows = append(sr.rows, searchRow{kind: searchSection, section: section, label: s.sectionName(section)})
		}
		path := r.File.Rel
		if section != rootID {
			path = section + "/" + r.File.Rel
		}
		sr.rows = append(sr.rows, searchRow{kind: searchFile, section: section, label: r.File.Rel, path: path, count: len(r.Hits), disk: r.File.Path, stamp: r.Stamp})
		for _, h := range r.Hits {
			sr.rows = append(sr.rows, searchRow{kind: searchHit, section: section, path: path, hit: h, digits: digitsOf(r.Hits)})
		}
		sr.done.files++
		sr.done.hits += len(r.Hits)
	}
	if b.Done {
		sr.running = false
		sr.done.ended, sr.done.truncated, sr.done.err = true, b.Truncated, b.Err
	}
	if sr.sel < 0 {
		sr.sel = sr.nextHit(-1, 1)
	}
}

// searchOf is the search, the pane's or the window's, that is.
func (s *State) searchOf(is func(*searchState) bool) *searchState {
	for _, sr := range []*searchState{&s.search, &s.findWin.search} {
		if is(sr) {
			return sr
		}
	}
	return nil
}

// searchIs picks sr by which it is, the pane's or the window's, wherever
// its results are by then (the window's move to the pane).
func (s *State) searchIs(sr *searchState) func(*searchState) bool {
	window := sr == &s.findWin.search
	return func(x *searchState) bool { return (x == &s.findWin.search) == window }
}

// sid is the pane's layout ID id (idSearch…, searchRowPrefix) as sr's: the
// window's begin "findwin" where the pane's begin "search".
func (s *State) sid(sr *searchState, id string) string {
	if sr == &s.findWin.search {
		return idFindWin + strings.TrimPrefix(id, idSearchPane)
	}
	return id
}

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
func (sr *searchState) nextHit(i, d int) int {
	rows := sr.rows
	for j := i + d; j >= 0 && j < len(rows); j += d {
		if rows[j].kind != searchSection {
			return j
		}
	}
	return i
}

// status says how the search stands: how many hits in how many files,
// that the list stops at the cap, or why there is none.
func (sr *searchState) status() string {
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
func (s *State) searchPane(frameW int, g bool, pal *theme.Palette) layout.Node {
	sr := &s.search
	focused := s.focused() == PaneSearch
	h := layout.Fixed(1)
	if g {
		h = layout.ControlSize()
	}
	field := func(id string, f *flatui.TextField, placeholder, tip string, trailing ...layout.Node) layout.Node {
		in := f.Layout(id, focused && sr.field == id)
		in.Placeholder, in.W, in.H, in.Tooltip, in.Trailing = placeholder, layout.Grow(1), h, tip, trailing
		return in
	}
	toggle := func(id, text, tip string, on bool) layout.Node {
		return kit.ToggleButton{ID: id, Label: text, Tooltip: tip, On: on}.Layout()
	}
	line := func(kids ...layout.Node) layout.Node {
		return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: h, Gap: 1, PadLeft: 1, PadRight: 1}, Align: layout.AlignCenter, Children: kids}
	}
	options := []layout.Node{
		toggle(idSearchCase, "Aa", commandTip(g, "Match case", "⌥⌘C"), sr.opts.Case),
		toggle(idSearchRegex, ".*", commandTip(g, "Regular expression", "⌥⌘R"), sr.opts.Regex),
		toggle(idSearchWord, "W", commandTip(g, "Whole words", "⌥⌘W"), sr.opts.Word),
	}
	// The query's options sit inside its field and Replace All inside the
	// replace field, at their ends, as in VS Code.
	around := layout.NodeBase{W: layout.Grow(1), PanePadding: true, Gap: 1}
	low := g && s.paneRoom(toolSearch) < 14*s.design().Size.Control
	below := 1 // the room under the status
	if low {   // the results need the room more
		around.PanePadding, around.Gap, below = false, 0, 0
	}
	controls := layout.Col{NodeBase: around, Children: []layout.Node{
		layout.Fit{ // under the field where they leave no room to type in it
			Measure:   layout.Row{NodeBase: layout.NodeBase{Gap: 1, PadLeft: 1, PadRight: 1}, Children: append([]layout.Node{fieldRoom()}, options...)},
			Preferred: line(field(idSearchQuery, &sr.query, "Find in files", "", options...)),
			Fallback:  layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{line(field(idSearchQuery, &sr.query, "Find in files", "")), line(options...)}},
		},
		line(field(idSearchReplace, &sr.repl, "Replace", "Regular expressions: $1 or ${name} for a group",
			kit.Action{ID: idSearchReplaceAll, Icon: layout.IconReplaceAll, Tooltip: "Replace all  " + applyKeys(g)}.Layout())),
		line(field(idSearchInclude, &sr.include, "Files to include", "Globs, comma-separated: *.go, cmd")),
		line(field(idSearchExclude, &sr.exclude, "Files to exclude", "Globs, comma-separated: vendor, *_test.go")),
	}}
	// The count, or why there is none, stays over the results as they
	// scroll: the scrolled content is the rows alone, so a row's place in
	// it is its index times a row's height (window, revealRow).
	var status layout.Node = layout.Col{}
	if sr.usages != nil {
		controls = layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{sr.usagesControls()}}
	} else if sr.query.Value == "" { // what the pane is for, until asked
		status = inset(emptyState("Search every file", "Matches in every folder of Files show here, by file. Files git ignores or Files hides are left out.", true))
	}
	if text := sr.status(); text != "" && sr.usages == nil {
		style := subtle
		if sr.done.err != nil {
			style = layout.TextStyle{Color: layout.ColorDanger}
		}
		status = inset(layout.Label{NodeBase: layout.NodeBase{PadBottom: below}, Text: text, Style: style, Wrap: true})
	}
	shown := sr.shown()
	first, end, per := sr.lines.window(len(shown), sr.scroll.at)
	rows, kinds := []layout.Node{s.listSpacer(first, per)}, codePaletteOf(pal).kinds
	for _, i := range shown[first:end] {
		rows = append(rows, s.searchPaneRow(sr, i, focused && sr.field == "", g, kinds))
	}
	rows = append(rows, s.listSpacer(len(shown)-end, per))
	content := layout.Col{NodeBase: layout.NodeBase{ID: idSearchContent, W: layout.Grow(1)}, Children: rows}
	view := s.scrolled(layout.Scroll{NodeBase: layout.NodeBase{ID: idSearchView, W: layout.Grow(1), H: layout.Grow(1)}, Child: content}, sr.scroll)
	return layout.Col{NodeBase: layout.NodeBase{ID: idSearchPane, W: layout.Fixed(s.treeWidth(frameW)), H: layout.Grow(1), Box: s.paneBox()}, Children: []layout.Node{
		sectionTitle("Find in Files", focused),
		controls,
		hrule(g),
		layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), PanePadding: !low}, Children: []layout.Node{status, view}},
	}}
}

// searchRow is result row i: a folder, a file with its count, or a
// hit's number (its line's text is hitRuns, as hitRowFit cuts it). While
// replacing, an excluded hit or file is greyed, and the picked row offers
// Replace and Exclude.
func (s *State) searchRow(sr *searchState, i int, focused, g bool) kit.ListRow {
	row := sr.rows[i]
	r := kit.ListRow{ID: s.sid(sr, searchRowPrefix) + strconv.Itoa(i), Selected: i == sr.sel, Active: focused, Plain: true}
	inFolder := 0 // a file steps in under its folder's row, when there are folders
	if sr.rows[0].kind == searchSection {
		inFolder = 2
	}
	switch row.kind {
	case searchSection:
		r.Title, r.Strong, r.Disclosure = row.label, true, kit.DisclosureNone
		if g && !usageSection(row.section) {
			r.Icon = layout.IconFolder
		}
	case searchFile:
		name := baseName(row.label)
		r.Runs = sr.fileRuns(i, parentPath(row.label))
		r.Trailing = append(s.searchRowActions(sr, i, sr.replacing && sr.fileExcluded(i)), kit.Badge{Text: strconv.Itoa(row.count)}.Layout())
		r.KeepEnd, r.Tooltip, r.Indent = kit.NameEnd(name), row.label, inFolder
		if g {
			r.Icon, r.IconColor = fileIcon(row.label), s.fileIconColor(row.label)
		}
	case searchHit:
		// The line's number in a gutter as wide as its file's widest,
		// right-aligned, then the line's text.
		h := row.hit
		r.Indent = inFolder + 2
		digits := row.digits
		if digits == 0 {
			digits = sr.lastLineDigits(sr.fileRowOf(i))
		}
		line := layout.Label{Align: layout.AlignEnd, Text: strconv.Itoa(h.Match.From.Line + 1), Style: layout.TextStyle{Role: layout.TextMeta},
			Reserve: []layout.Run{{Text: strings.Repeat("8", digits), Style: layout.TextStyle{Role: layout.TextMeta}}}}
		if sr.replacing && row.excluded {
			line.Style.Color = layout.ColorDisabled
		}
		r.Leading, r.Code = []layout.Node{line}, true
		r.Trailing = s.searchRowActions(sr, i, row.excluded)
	}
	return r
}

// hitRuns is hit row i's text: its line's preview in the editor's font and
// colors (kinds), the match accented or, while replacing, struck out before
// its replacement. The picked row is plain on its fill.
func (s *State) hitRuns(sr *searchState, i int, preview string, from, to int, kinds map[syntax.Kind]lipgloss.Style) []layout.Run {
	row := sr.rows[i]
	if i == sr.sel {
		kinds = nil
	}
	at, spans := row.hit.Match.From.Col-from, s.hitColors.lines[row.line()] // preview's start in the line
	match, gone := matchStyle(), layout.TextStyle{Role: layout.TextCode, Color: layout.ColorSecondary, Strikethrough: true}
	match.Role = layout.TextCode
	// The preview's own "…" stands for no part of the line: a colored span
	// over it would split its bytes.
	cut := layout.Run{Text: "…", Style: layout.TextStyle{Role: layout.TextCode, Color: layout.ColorSecondary}}
	var runs []layout.Run
	before, after := preview[:from], preview[to:]
	if rest, ok := strings.CutPrefix(before, cut.Text); ok {
		runs, before = append(runs, cut), rest
	}
	runs = append(runs, codeRuns(before, at+from-len(before), spans, kinds, 0, 0)...)
	if with, ok := sr.replacementOf(i); ok {
		runs = append(runs, layout.Run{Text: preview[from:to], Style: gone})
		if with != "" {
			runs = append(runs, layout.Run{Text: with, Style: match})
		}
	} else {
		runs = append(runs, layout.Run{Text: preview[from:to], Style: match})
	}
	rest, short := strings.CutSuffix(after, cut.Text)
	runs = append(runs, codeRuns(rest, at+to, spans, kinds, 0, 0)...)
	if short {
		runs = append(runs, cut)
	}
	if sr.replacing && sr.rows[i].excluded {
		runs = greyRuns(runs)
	}
	return runs
}

// hitLeads are how much of a hit's line, in bytes, a row shows before the
// match, as its room allows, and hitTrail how much after it a longer lead
// must leave room for.
var hitLeads = []int{8, 16, 24, 40, 64, 200}

const hitTrail = 12

// hitRowFit is r, a hit's row, with as much of the line before the match as
// leaves the match in view at the row's width: from the line's start where
// that fits, else from a word nearer the match. runs is the row's text with
// a preview of the line, the match at [from, to).
func hitRowFit(r kit.ListRow, h search.Hit, runs func(preview string, from, to int) []layout.Run) layout.Node {
	var node layout.Node
	last := ""
	for _, lead := range hitLeads { // each longer one falls back to the one before
		text, from, to := h.Preview(lead)
		if text == last {
			continue
		}
		last = text
		row := r
		row.Runs = runs(text, from, to)
		if node == nil {
			node = row.Layout()
			continue
		}
		need, end := r, to
		for i := range text[to:] {
			if i > hitTrail {
				break
			}
			end = to + i
		}
		need.Runs = runs(text[:end], from, to)
		node = layout.Fit{Preferred: row.Layout(), Measure: need.Natural(), Fallback: node}
	}
	return node
}

// fileRuns is file row i's title: its name, then dir (if any) quieter,
// greyed while all its hits are left out of replacing.
func (sr *searchState) fileRuns(i int, dir string) []layout.Run {
	runs := []layout.Run{{Text: baseName(sr.rows[i].label), Style: body}}
	if dir != "" {
		runs = append(runs, layout.Run{Text: "  " + dir, Style: subtle})
	}
	if sr.replacing && sr.fileExcluded(i) {
		runs = greyRuns(runs)
	}
	return runs
}

// searchPaneRow is result row i in the pane: searchRow with its group's
// chevron, a folder's hit count, and a file's folder shown as room allows
// (the whole path, then "…/" and its last folder, then that folder alone,
// then none; the tooltip has it all).
func (s *State) searchPaneRow(sr *searchState, i int, focused, g bool, kinds map[syntax.Kind]lipgloss.Style) layout.Node {
	r := s.searchRow(sr, i, focused, g)
	row := sr.rows[i]
	if row.kind == searchHit {
		return hitRowFit(r, row.hit, func(text string, from, to int) []layout.Run { return s.hitRuns(sr, i, text, from, to, kinds) })
	}
	r.Disclosure = kit.DisclosureOpen
	if sr.folded(i) {
		r.Disclosure = kit.DisclosureClosed
	}
	if row.kind == searchSection {
		r.Trailing = []layout.Node{kit.Badge{Text: strconv.Itoa(sr.sectionHits(i))}.Layout()}
		return r.Layout()
	}
	return fileRowFit(r, row.label, func(dir string) []layout.Run { return sr.fileRuns(i, dir) })
}

// fileRowFit is r, a file's row, with the file's folder as room allows:
// the whole folder, then "…/" and its last folder, then that folder
// alone, then none (the tooltip has it all). runs is the row's text with
// a form of the folder ("": none).
func fileRowFit(r kit.ListRow, path string, runs func(dir string) []layout.Run) layout.Node {
	dir := parentPath(path)
	if dir == "" {
		r.Runs = runs("")
		return r.Layout()
	}
	// Each shorter form, from the name alone up, falls back to the last.
	short := r
	short.Runs = runs("")
	fallback := short.Layout()
	forms := []string{dir}
	if tail := baseName(dir); tail != dir {
		forms = []string{dir, "…/" + tail, tail}
	}
	for _, form := range slices.Backward(forms) {
		with := r
		with.Runs = runs(form)
		fallback = layout.Fit{Preferred: with.Layout(), Measure: with.Natural(), Fallback: fallback}
	}
	return fallback
}

// searchRowActions is the picked row's Replace and Exclude (Include once
// excluded) while replacing; none on the other rows.
func (s *State) searchRowActions(sr *searchState, i int, excluded bool) []layout.Node {
	if !sr.replacing || i != sr.sel {
		return nil
	}
	id := s.sid(sr, searchRowPrefix) + strconv.Itoa(i)
	exclude := kit.Action{ID: id + rowExcludeSuffix, Icon: layout.IconClose, Tooltip: "Exclude from replacing  ⌫"}
	if excluded {
		exclude = kit.Action{ID: id + rowExcludeSuffix, Icon: layout.IconPlus, Tooltip: "Include in replacing  ⌫"}
		return []layout.Node{exclude.Layout()}
	}
	replace := kit.Action{ID: id + rowReplaceSuffix, Icon: layout.IconCheck, Tooltip: "Replace  " + applyKeys(s.inWindow())}
	return []layout.Node{replace.Layout(), exclude.Layout()}
}

// greyRuns is runs greyed, as an excluded row's.
func greyRuns(runs []layout.Run) []layout.Run {
	for k := range runs {
		runs[k].Style = layout.TextStyle{Color: layout.ColorDisabled, Strikethrough: runs[k].Style.Strikethrough}
	}
	return runs
}

// openSearchRow shows row i's file at its hit (a file row: its first), in a
// preview tab; the keyboard stays in the pane unless focus says otherwise.
func (s *State) openSearchRow(i int, focus bool, fx flatte.Effects[State]) {
	sr := &s.search
	if i = sr.hitAt(i); i < 0 {
		return
	}
	for _, up := range []int{sr.parentRow(i), sr.parentRow(sr.parentRow(i))} { // a folded group opens to show it
		if up >= 0 {
			sr.fold(up, false)
		}
	}
	sr.sel = i
	s.openHit(sr.rows[i], fx)
	if !focus {
		s.focus.Select(int(PaneSearch))
	}
}

// hitAt is the hit row i shows: its own, or a file's first; -1 for none.
func (sr *searchState) hitAt(i int) int {
	rows := sr.rows
	if i < 0 || i >= len(rows) || rows[i].kind == searchSection {
		return -1
	}
	if rows[i].kind == searchFile && i+1 < len(rows) {
		i++
	}
	return i
}

// openHit shows a hit row's file at its match, selected, in a preview tab.
func (s *State) openHit(row searchRow, fx flatte.Effects[State]) {
	m := row.hit.Match
	s.openAt(place{path: row.path, line: m.From.Line + 1, col: m.From.Col + 1, end: m.To.Col + 1, onDisk: true}, fx)
}

// searchKey handles a key while the pane has focus: in a field it types
// (a change searches again), Tab and ⇧Tab walk the fields and results, ⌥⌘C,
// ⌥⌘R and ⌥⌘W flip the toggles; in the results arrows move (showing each
// hit) and Enter opens one in the editor. Escape goes back to the editor.
func (s *State) searchKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	sr := &s.search
	switch {
	case sr.usages != nil && k.Key != flatte.KeyEscape: // no fields
		return s.searchResultKey(k, fx)
	case optionToggle(k, 'c'):
		sr.opts.Case = !sr.opts.Case
	case optionToggle(k, 'r'):
		sr.opts.Regex = !sr.opts.Regex
	case optionToggle(k, 'w'):
		sr.opts.Word = !sr.opts.Word
	case k.Key == flatte.KeyEscape:
		s.focusEditor()
		return true
	case k.Key == flatte.KeyTab:
		return sr.stepField(searchFields, k.Mod.Contains(flatte.ModShift))
	case sr.field == idSearchReplace && s.applies(k):
		s.confirmReplaceAll(sr, fx)
		return true
	case sr.field != "":
		if sr.field == idSearchReplace {
			sr.replacing = true
		}
		if k.Key == flatte.KeyEnter || k.Key == flatte.KeyDown && sr.field == idSearchExclude {
			sr.field = ""
			if sr.sel < 0 {
				sr.sel = sr.nextHit(-1, 1)
			}
			return true
		}
		if !s.inputEvent(k, fx) {
			return false
		}
	default:
		return s.searchResultKey(k, fx)
	}
	s.searchNow(sr, fx)
	return true
}

// searchFields are the fields in Tab's order ("": the results, in the
// pane).
var searchFields = []string{idSearchQuery, idSearchReplace, idSearchInclude, idSearchExclude, ""}

// stepField moves the keyboard to the next field in order (or the
// previous); past either end it reports false, and Tab moves focus on as
// anywhere else.
func (sr *searchState) stepField(order []string, back bool) bool {
	at := 0
	for i, id := range order {
		if id == sr.field {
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
	sr.field = order[at+d]
	if f := sr.fieldOf(sr.field); f != nil {
		f.SelectAll()
	}
	return true
}

// fieldOf is the field id names (the pane's IDs).
func (sr *searchState) fieldOf(id string) *flatui.TextField {
	switch id {
	case idSearchQuery:
		return &sr.query
	case idSearchReplace:
		return &sr.repl
	case idSearchInclude:
		return &sr.include
	case idSearchExclude:
		return &sr.exclude
	}
	return nil
}

// searchResultKey moves through the results.
func (s *State) searchResultKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	sr := &s.search
	if len(sr.rows) == 0 {
		return false
	}
	shown := sr.shown()
	p := slices.Index(shown, sr.sel)
	var at int
	switch {
	case k.Key == flatte.KeyUp || isRune(k, 'k'):
		if at = sr.nextStop(shown, p, -1); at == p && sr.usages == nil {
			sr.field = idSearchQuery // above the first: back to the query
			return true
		}
	case k.Key == flatte.KeyDown || isRune(k, 'j'):
		at = sr.nextStop(shown, p, 1)
	case k.Key == flatte.KeyPageUp:
		at = sr.stopNear(shown, p-sr.lines.page())
	case k.Key == flatte.KeyPageDown:
		at = sr.stopNear(shown, p+sr.lines.page())
	case k.Key == flatte.KeyHome:
		at = sr.nextStop(shown, -1, 1)
	case k.Key == flatte.KeyEnd:
		at = sr.nextStop(shown, len(shown), -1)
	case k.Key == flatte.KeyLeft && p >= 0:
		at = s.searchLeft(sr, shown, p)
	case k.Key == flatte.KeyRight && p >= 0:
		at = s.searchRight(sr, shown, p)
	case s.applies(k) && sr.replacing:
		s.replaceAt(sr, sr.sel, fx)
		return true
	case k.Key == flatte.KeyEnter && sr.sel >= 0 && sr.rows[sr.sel].kind == searchSection:
		sr.fold(sr.sel, !sr.folded(sr.sel))
		return true
	case k.Key == flatte.KeyEnter:
		s.openSearchRow(sr.sel, true, fx)
		return true
	case (k.Key == flatte.KeyBackspace || k.Key == flatte.KeyDelete) && sr.replacing:
		sr.toggleExcluded(sr.sel)
		return true
	default:
		return false
	}
	shown = sr.shown() // ← and → may fold
	if at < 0 || at >= len(shown) {
		return true
	}
	sr.sel = shown[at]
	if sr.rows[sr.sel].kind == searchHit {
		s.openSearchRow(sr.sel, false, fx) // each hit shows as it is reached
	}
	s.revealSearchRow()
	return true
}

// revealSearchRow scrolls the pane to its picked row.
func (s *State) revealSearchRow() {
	sr := &s.search
	shown := sr.shown()
	sr.scroll.at = sr.lines.reveal(sr.scroll.at, slices.Index(shown, sr.sel), s.line <= 0)
}

// searchLeft is ← at place p of shown: an open group folds; a hit, or a
// folded file, goes to the row it is in. It returns the place picked.
func (s *State) searchLeft(sr *searchState, shown []int, p int) int {
	i := shown[p]
	if sr.rows[i].kind != searchHit && !sr.folded(i) {
		sr.fold(i, true)
		return slices.Index(sr.shown(), i)
	}
	if up := sr.parentRow(i); up >= 0 {
		return slices.Index(shown, up)
	}
	return p
}

// searchRight is → at place p of shown: a folded group opens; an open one
// goes to its first stop inside.
func (s *State) searchRight(sr *searchState, shown []int, p int) int {
	i := shown[p]
	switch {
	case sr.rows[i].kind == searchHit:
		return p
	case sr.folded(i):
		sr.fold(i, false)
		return slices.Index(sr.shown(), i)
	}
	return sr.nextStop(shown, p, 1)
}

// searchClick handles a press in the pane: a field takes the keyboard, a
// toggle flips, a row opens its hit in the editor.
func (s *State) searchClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Button != flatte.MouseLeft {
		return false
	}
	sr := &s.search
	switch m.Target {
	case idSearchQuery, idSearchReplace, idSearchInclude, idSearchExclude:
		s.focus.Select(int(PaneSearch))
		sr.field = m.Target
		sr.replacing = sr.replacing || m.Target == idSearchReplace
		s.inputEvent(m, fx)
		return true
	case idUsagesVue:
		s.findNameInVue(sr.usages.name, fx)
	case idUsagesClose:
		s.focus.Select(int(PaneSearch))
		s.leaveUsages(fx)
		return true
	case idSearchReplaceAll:
		s.focus.Select(int(PaneSearch))
		s.confirmReplaceAll(sr, fx)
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
		n, replace := strings.CutSuffix(n, rowReplaceSuffix)
		n, exclude := strings.CutSuffix(n, rowExcludeSuffix)
		i, err := strconv.Atoi(n)
		switch {
		case err != nil:
		case replace:
			s.focus.Select(int(PaneSearch))
			sr.field, sr.sel = "", i
			s.replaceAt(sr, i, fx)
		case exclude:
			s.focus.Select(int(PaneSearch))
			sr.field, sr.sel = "", i
			sr.toggleExcluded(i)
		case i >= 0 && i < len(sr.rows) && sr.rows[i].kind != searchHit: // a folder or file folds and opens
			s.focus.Select(int(PaneSearch))
			sr.field, sr.sel = "", i
			sr.fold(i, !sr.folded(i))
		default:
			s.openSearchRow(i, true, fx)
		}
		return true
	}
	s.focus.Select(int(PaneSearch))
	s.searchNow(sr, fx)
	return true
}

// mouseSearchScroll scrolls the results under the wheel.
func (s *State) mouseSearchScroll(m flatte.MouseEvent) bool {
	return s.glideList(&s.search.scroll, m, idSearchView, idSearchContent, searchRowPrefix, idSearchPane)
}
