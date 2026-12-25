package app

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/workspace"
)

// searchWorkspace is a workspace with another folder added to Files, each
// with files that say "handler", one of them gitignored and one hidden.
func searchWorkspace(t *testing.T, options ...testOption) (*flatest.Driver[State], string, string) {
	t.Helper()
	write := func(dir string, files map[string]string) {
		for rel, text := range files {
			p := filepath.Join(dir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	base := realPath(t.TempDir())
	root, lib := filepath.Join(base, "app"), filepath.Join(base, "lib")
	write(root, map[string]string{
		".gitignore":    "build/\n",
		"main.go":       "package main\n\nfunc handler() {}\n",
		"api/routes.go": "package api\n\n// Handler routes.\nvar Handler = 1\n",
		"build/out.go":  "handler\n",
		"notes.md":      "nothing\n",
	})
	write(lib, map[string]string{"serve.go": "package lib\n\nfunc handler() {} // handler\n", "blob.bin": "handler\x00"})
	d := launch(t, root, append([]testOption{stateAt(withState(t))}, options...)...)
	d.Resize(200, 50)
	d.Send(flatte.MenuEvent{ID: mAddFolder})
	d.Answer(flatte.DialogResult{Paths: []string{lib}})
	d.Settle()
	return d, root, lib
}

// hitTexts is the hits listed, as "path:line".
func hitTexts(s *State) []string {
	var out []string
	for _, r := range s.search.rows {
		if r.kind == searchHit {
			out = append(out, r.path+":"+strconv.Itoa(r.hit.Match.From.Line+1))
		}
	}
	return out
}

// typeSearch replaces the focused search field's text with text.
func typeSearch(d *flatest.Driver[State], text string) {
	d.Send(cmdKey('a'))
	d.Send(key(flatte.KeyBackspace))
	typeText(d, text)
	d.Settle()
}

// ⇧⌘F opens Find in Files in every keymap; it searches every folder of
// Files, leaving out gitignored and binary files, and lists the hits by
// folder, then file.
func TestFindInFilesSearchesEveryFolder(t *testing.T) {
	t.Parallel()
	d, _, lib := searchWorkspace(t)
	s := d.State()
	for _, p := range presets {
		s.settings.cfg.Keymap.Preset = p.id
		s.resolveKeys()
		want := "⇧⌘F"
		if p.swap {
			want = "⌃⇧F" // Windows / Linux: Ctrl for ⌘
		}
		if ks := s.keys(mFindInFiles); len(ks) == 0 || keyLabel(ks[0]) != want {
			t.Errorf("preset %q: Find in Files is %v", p.id, ks)
		}
	}
	s.settings.cfg.Keymap.Preset = ""
	s.resolveKeys()
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	if !s.toolOn(toolSearch) || s.focused() != PaneSearch || s.search.field != idSearchQuery {
		t.Fatalf("not open: hidden %v, focus %v, field %q", !s.toolOn(toolSearch), s.focused(), s.search.field)
	}
	typeSearch(d, "handler")
	want := []string{"api/routes.go:3", "api/routes.go:4", "main.go:3", lib + "/serve.go:3", lib + "/serve.go:3"} // two on serve.go's line
	if got := hitTexts(s); !slices.Equal(got, want) {
		t.Fatalf("hits %v, want %v", got, want)
	}
	var sections []string
	for _, r := range s.search.rows {
		if r.kind == searchSection {
			sections = append(sections, r.label)
		}
	}
	if !slices.Equal(sections, []string{"app", "lib"}) {
		t.Fatalf("sections %v", sections)
	}
	text := frameText(d.Frame())
	if got := s.search.status(); got != "5 results in 3 files" {
		t.Fatalf("status %q", got)
	}
	for _, want := range []string{"FIND IN FILES", "5 results in 3", "routes.go", "Handler routes."} {
		if !strings.Contains(text, want) {
			t.Fatalf("lacks %q:\n%s", want, text)
		}
	}
	// The toggles search again, the old search giving way: ⌥⌘C matches case.
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'c', Mod: flatte.ModAlt | flatte.ModSuper})
	d.Settle()
	if got := hitTexts(s); !s.search.opts.Case || len(got) != 3 || slices.Contains(got, "api/routes.go:4") {
		t.Fatalf("matching case: %v", got)
	}
	// The globs narrow it: only lib's, then none of *.go.
	d.Send(key(flatte.KeyTab)) // past the replace field
	d.Send(key(flatte.KeyTab))
	typeSearch(d, "serve.go")
	if got := hitTexts(s); len(got) != 2 || !strings.HasPrefix(got[0], lib) {
		t.Fatalf("included serve.go: %v", got)
	}
	d.Send(key(flatte.KeyTab))
	typeSearch(d, "*.go")
	if len(hitTexts(s)) != 0 || s.search.status() != "No results" || !strings.Contains(frameText(d.Frame()), "No results") {
		t.Fatalf("excluded *.go: %v", hitTexts(s))
	}
}

// Arrows move through the hits, showing each in a preview tab with the
// match selected while the pane keeps the keyboard; Enter opens one in the
// editor, as a click does.
func TestFindInFilesOpensHits(t *testing.T) {
	t.Parallel()
	d, _, _ := searchWorkspace(t)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	typeSearch(d, "handler")
	d.Send(key(flatte.KeyEnter)) // from the query to the results
	d.Send(key(flatte.KeyDown))
	d.Settle()
	if s.focused() != PaneSearch || s.currentFile().path != "api/routes.go" {
		t.Fatalf("focus %v, shown %q", s.focused(), s.currentFile().path)
	}
	from, to, _ := s.currentFile().doc.Selection()
	if from != (buffer.Pos{Line: 2, Col: 3}) || to != (buffer.Pos{Line: 2, Col: 10}) { // "Handler" in "// Handler routes."
		t.Fatalf("selection %v..%v", from, to)
	}
	d.Send(key(flatte.KeyDown)) // routes.go's second
	d.Send(key(flatte.KeyDown)) // main.go, at its first
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.focused() != PaneEditor || s.currentFile().path != "main.go" || s.currentFile().doc.Cursor().Line != 2 {
		t.Fatalf("focus %v, shown %q at %v", s.focused(), s.currentFile().path, s.currentFile().doc.Cursor())
	}
	// Escape from the pane goes back to the editor; ⇧⌘F comes back to it.
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	d.Send(key(flatte.KeyEscape))
	if s.focused() != PaneEditor {
		t.Fatalf("focus %v", s.focused())
	}
}

// A hit in a Markdown file, which opens live, selects the match in its
// source, past the markers the live view hides, and shows it there.
func TestFindInFilesSelectsMatchesInLiveMarkdown(t *testing.T) {
	t.Parallel()
	d, root, _ := searchWorkspace(t)
	if err := os.WriteFile(filepath.Join(root, "notes.md"), []byte("# Notes\n\nSome **bold** handler [here](x.md).\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	typeSearch(d, "bold")
	d.Send(key(flatte.KeyEnter))
	d.Send(key(flatte.KeyDown))
	d.Settle()
	f := s.currentFile()
	if f.path != "notes.md" || !s.paneView(s.pane).live() {
		t.Fatalf("shown %q, live %v", f.path, s.paneView(s.pane).live())
	}
	if got := f.doc.SelectedText(); got != "bold" || f.doc.Cursor().Line != 2 {
		t.Fatalf("selected %q at %v", got, f.doc.Cursor())
	}
	if !strings.Contains(shown(d), "Some **bold** handler") { // the caret's line shows its source
		t.Fatalf("the match's line:\n%s", shown(d))
	}
	// Enter takes the keyboard to it, the match still selected.
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.focused() != PaneEditor || s.currentFile().doc.SelectedText() != "bold" {
		t.Fatalf("focus %v, selected %q", s.focused(), s.currentFile().doc.SelectedText())
	}
}

// The list stops at its cap and says so.
func TestFindInFilesSaysWhenItStopsAtTheCap(t *testing.T) {
	t.Parallel()
	d, _, _ := searchWorkspace(t, func(dd *deps) { dd.searchLimit = 2 })
	d.State().deps.searchLimit = 2
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	typeSearch(d, "handler")
	if len(hitTexts(s)) != 2 || !s.search.done.truncated || s.search.status() != "Showing the first 2 results in 1 file" {
		t.Fatalf("hits %v, truncated %v", hitTexts(s), s.search.done.truncated)
	}
	// An unsaved edit is searched as it stands.
	s.deps.searchLimit = 100
	openAll(t, d, "notes.md")
	s.focus.Select(int(PaneEditor))
	typeText(d, "handler ")
	if !s.currentFile().doc.Dirty() {
		t.Fatal("the edit did not land")
	}
	clickTarget(t, d, idSearchQuery) // back to the pane's query
	typeSearch(d, "handler ")
	if got := hitTexts(s); !slices.Contains(got, "notes.md:1") {
		t.Fatalf("the unsaved text was not searched: %v", got)
	}
}

// findSurface is Find in Files over two folders, its results in, a hit
// picked; for the design snapshots.
func findSurface(t *testing.T) *State {
	t.Helper()
	base := realPath(t.TempDir())
	write := func(dir string, files map[string]string) {
		for rel, text := range files {
			p := filepath.Join(dir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	root, lib := filepath.Join(base, "penne"), filepath.Join(base, "flatte")
	write(root, map[string]string{
		"internal/app/tabs.go": "package app\n\n// tabStrip lays out a pane's tabs.\nfunc (s *State) tabStrip(p *paneState) layout.Node {\n\treturn kit.Tabs{Items: s.tabItems(p)}.Layout()\n}\n",
		"internal/app/view.go": "package app\n\nfunc (s *State) header() layout.Node {\n\treturn s.tabStrip(s.activePane())\n}\n",
		"README.md":            "Penne keeps every tab of a session together.\n",
	})
	write(lib, map[string]string{
		"flatui/kit/tabs.go": "package kit\n\n// Tabs is a strip of tabs that fills itself when they do not fit.\ntype Tabs struct {\n\tItems []Tab\n}\n",
	})
	s := testScannedState(t, root, "internal/app/tabs.go")
	tree, err := workspace.ScanContext(t.Context(), lib, 0)
	if err != nil {
		t.Fatal(err)
	}
	prefixPaths(tree.Root.Children, lib)
	s.folders = append(s.folders, &folder{path: lib, name: "flatte", entries: tree.Root, scanned: true})
	s.nameFolders()
	s.rebuildTree()
	s.setTool(toolFiles, false)
	s.setTool(toolSearch, true)
	s.focus.Select(int(PaneSearch))
	s.search.query.InsertText("tabs")
	s.search.include.InsertText("*.go")
	s.search.asked = s.askNow(&s.search)
	search.Run(t.Context(), s.searchFiles(), search.Query{Text: "tabs", Include: []string{"*.go"}}, searchLimit, func(b search.Batch) { s.searchArrived(&s.search, b) })
	s.search.sel = s.search.nextHit(s.search.nextHit(-1, 1), 1)
	return s
}

// manyHits is a workspace with one file that has n hits for "needle", and
// the pane open on them in a short frame, the keyboard in the results.
func manyHits(t *testing.T, n int) *flatest.Driver[State] {
	t.Helper()
	root := realPath(t.TempDir())
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %d needle\n", i+1)
	}
	if err := os.WriteFile(filepath.Join(root, "hay.txt"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(withState(t)))
	d.Resize(160, 40)
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	typeSearch(d, "needle")
	d.Send(key(flatte.KeyEnter)) // from the query to the results
	d.Settle()
	return d
}

// rowShown reports whether result row i is drawn whole inside the
// results' view.
func rowShown(s *State, i int) bool {
	view, ok := s.rects[idSearchView]
	r, drawn := s.rects[searchRowPrefix+strconv.Itoa(i)]
	return ok && drawn && r.H > 0 && r.Y >= view.Y && r.Y+r.H <= view.Y+view.H
}

// Moving through many hits keeps the picked one in view, a line, a page
// and the ends at a time, and the count stays over the list, not
// scrolling away with it.
func TestFindInFilesKeepsThePickInView(t *testing.T) {
	t.Parallel()
	d := manyHits(t, 120)
	s := d.State()
	sr := &s.search
	if len(sr.rows) != 121 {
		t.Fatalf("%d rows", len(sr.rows))
	}
	for range 60 {
		d.Send(key(flatte.KeyDown))
		d.Settle()
		if !rowShown(s, sr.sel) {
			t.Fatalf("row %d out of view at scroll %v: %v in %v", sr.sel, sr.scroll.at, s.rects[searchRowPrefix+strconv.Itoa(sr.sel)], s.rects[idSearchView])
		}
	}
	for _, k := range []flatte.Key{flatte.KeyPageDown, flatte.KeyPageDown, flatte.KeyEnd, flatte.KeyPageUp, flatte.KeyHome, flatte.KeyPageDown} {
		d.Send(key(k))
		d.Settle()
		if !rowShown(s, sr.sel) {
			t.Fatalf("after %v: row %d out of view at scroll %v", k, sr.sel, sr.scroll.at)
		}
	}
	d.Send(key(flatte.KeyEnd))
	d.Settle()
	if sr.sel != 120 || !strings.Contains(frameText(d.Frame()), "120 results in 1 file") {
		t.Fatalf("at the end: pick %d, the count scrolled away:\n%s", sr.sel, frameText(d.Frame()))
	}
}

// The wheel scrolls the results alone (the fields stay), and every row in
// view is drawn: none left blank at the top.
func TestFindInFilesWheelDrawsEveryRowInView(t *testing.T) {
	t.Parallel()
	d := manyHits(t, 120)
	s := d.State()
	for range 10 {
		wheelOver(t, d, idSearchView, flatte.MouseWheelDown)
	}
	d.Settle()
	if s.search.scroll.at == 0 {
		t.Fatal("the wheel did not scroll")
	}
	if _, ok := s.rects[idSearchQuery]; !ok {
		t.Fatal("the query scrolled away")
	}
	view := s.rects[idSearchView]
	top := -1
	for i := range s.search.rows {
		if r, ok := s.rects[searchRowPrefix+strconv.Itoa(i)]; ok && r.Y <= view.Y && r.Y+r.H > view.Y {
			top = i
		}
	}
	if top < 0 {
		t.Fatalf("no row drawn at the top of the view (scroll %v)", s.search.scroll.at)
	}
}

// A page key moves a page of rows: in a window a row is taller than a
// line, so a page is fewer rows than lines.
func TestListPageIsRowsInView(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		l    listLines
		want int
	}{{listLines{view: 20, row: 1}, 19}, {listLines{view: 20, row: 1.5}, 12}, {listLines{view: 1, row: 1.5}, 1}, {listLines{}, 1}} {
		if got := c.l.page(); got != c.want {
			t.Errorf("%+v: page %d, want %d", c.l, got, c.want)
		}
	}
}

// A hit's row reads its line's number in a narrow gutter, then the line;
// a file's row has its chevron, name, folder and count, and the hits sit
// inside it.
func TestFindInFilesRowsReadNumberThenLine(t *testing.T) {
	t.Parallel()
	d, _, _ := searchWorkspace(t)
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	typeSearch(d, "handler")
	var hit, file string
	for _, l := range strings.Split(frameText(d.Frame()), "\n") {
		switch {
		case strings.Contains(l, "Handler routes."):
			hit = l
		case strings.Contains(l, "routes.go") && file == "":
			file = l
		}
	}
	if !regexp.MustCompile(`^\s*3 // Handler routes\.\s*$`).MatchString(cut(hit)) {
		t.Fatalf("hit row %q", hit)
	}
	if !regexp.MustCompile(`^\s*▾ routes\.go\s+api\s+2\s*$`).MatchString(cut(file)) {
		t.Fatalf("file row %q", file)
	}
	if strings.Index(hit, "3") <= strings.Index(file, "▾") {
		t.Fatalf("the hit is not inside its file:\n%s\n%s", file, hit)
	}
}

// cut is a frame line's text in the Find in Files pane: up to the pane's
// border.
func cut(line string) string {
	if i := strings.IndexAny(line, "│┃|"); i >= 0 {
		return line[:i]
	}
	return line
}

// Before a query the pane says what it searches; the hint goes once one
// is typed.
func TestFindInFilesSaysWhatItSearches(t *testing.T) {
	t.Parallel()
	d, _, _ := searchWorkspace(t)
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	if text := frameText(d.Frame()); !strings.Contains(text, "Search every file") {
		t.Fatalf("no hint:\n%s", text)
	}
	typeSearch(d, "handler")
	if text := frameText(d.Frame()); strings.Contains(text, "Search every file") {
		t.Fatalf("the hint stayed:\n%s", text)
	}
}

// rowOfSearch is the index of the result row of kind whose label or path
// is name.
func rowOfSearch(t *testing.T, s *State, kind searchRowKind, name string) int {
	t.Helper()
	for i, r := range s.search.rows {
		if r.kind == kind && (r.label == name || r.path == name) {
			return i
		}
	}
	t.Fatalf("no row %q", name)
	return -1
}

// A click on a file's row folds its hits away and keeps its count; ← and
// → fold, open and move as in a tree; arrows skip over an open group's
// row but stop at a folded one; a new search shows every group again.
func TestFindInFilesFoldsGroups(t *testing.T) {
	t.Parallel()
	d, _, _ := searchWorkspace(t)
	s := d.State()
	sr := &s.search
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	typeSearch(d, "handler")
	routes := rowOfSearch(t, s, searchFile, "api/routes.go")
	clickTarget(t, d, searchRowPrefix+strconv.Itoa(routes))
	text := frameText(d.Frame())
	if !sr.folded(routes) || strings.Contains(text, "Handler routes.") || !regexp.MustCompile(`▸ routes\.go\s+api\s+2`).MatchString(text) {
		t.Fatalf("folded %v:\n%s", sr.folded(routes), text)
	}
	// ↓ from the folded file goes to main.go's hit, past main.go's row;
	// ↑ comes back to the folded file, which → opens and → enters.
	d.Send(key(flatte.KeyDown))
	main := rowOfSearch(t, s, searchFile, "main.go")
	if sr.sel != main+1 || s.currentFile().path != "main.go" {
		t.Fatalf("↓: pick %d (want %d), shown %q", sr.sel, main+1, s.currentFile().path)
	}
	d.Send(key(flatte.KeyUp))
	if sr.sel != routes {
		t.Fatalf("↑: pick %d, want the folded file %d", sr.sel, routes)
	}
	d.Send(key(flatte.KeyRight))
	if sr.folded(routes) || sr.sel != routes {
		t.Fatalf("→ did not open it: folded %v, pick %d", sr.folded(routes), sr.sel)
	}
	d.Send(key(flatte.KeyRight))
	if sr.sel != routes+1 {
		t.Fatalf("→ on an open file: pick %d", sr.sel)
	}
	// ← on a hit picks its file, ← again folds it; ← on the folded file
	// picks its folder, and ← folds the folder, its count still shown.
	d.Send(key(flatte.KeyLeft))
	d.Send(key(flatte.KeyLeft))
	if sr.sel != routes || !sr.folded(routes) {
		t.Fatalf("←←: pick %d, folded %v", sr.sel, sr.folded(routes))
	}
	d.Send(key(flatte.KeyLeft))
	d.Send(key(flatte.KeyLeft))
	app := rowOfSearch(t, s, searchSection, "app")
	text = frameText(d.Frame())
	if sr.sel != app || !sr.folded(app) || slices.Contains(sr.shown(), main) || !regexp.MustCompile(`▸ app\s+3`).MatchString(text) {
		t.Fatalf("folder: pick %d, folded %v:\n%s", sr.sel, sr.folded(app), text)
	}
	// Enter opens a folded folder again.
	d.Send(key(flatte.KeyEnter))
	if sr.folded(app) {
		t.Fatal("Enter did not open the folder")
	}
	// A new search shows every group.
	clickTarget(t, d, idSearchQuery)
	typeSearch(d, "Handler")
	if len(sr.collapsed) != 0 {
		t.Fatalf("folds kept across searches: %v", sr.collapsed)
	}
}

// A file deep in folders shows its last folder, or none, rather than a
// path cut in the middle; its tooltip has the whole path.
func TestFindInFilesShortensAFilesFolder(t *testing.T) {
	t.Parallel()
	root := realPath(t.TempDir())
	deep := "internal/some/rather/deeply/nested/folder/of/things/routes.go"
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(deep)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, deep), []byte("needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(withState(t)))
	d.Resize(160, 50)
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	typeSearch(d, "needle")
	var line string
	for _, l := range strings.Split(frameText(d.Frame()), "\n") {
		if strings.Contains(l, "▾ routes.go") {
			line = cut(l)
		}
	}
	if !regexp.MustCompile(`▾ routes\.go(\s+…/things)?\s+1\s*$`).MatchString(line) {
		t.Fatalf("file row %q in:\n%s", line, frameText(d.Frame()))
	}
	r := s0(d).searchRow(&s0(d).search, 0, false, false)
	if r.Tooltip != deep {
		t.Fatalf("tooltip %q", r.Tooltip)
	}
}

func s0(d *flatest.Driver[State]) *State { return d.State() }

// The options sit inside the query field and Replace All inside the
// replace field: a click on one is the control's, a click on the text the
// field's.
func TestFindInFilesControlsInsideTheFields(t *testing.T) {
	t.Parallel()
	d, _, _ := searchWorkspace(t)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mSearchPane})
	typeSearch(d, "handler")
	q, c := s.rects[idSearchQuery], s.rects[idSearchCase]
	if c.Y != q.Y || c.X <= q.X || c.X+c.W > q.X+q.W {
		t.Fatalf("Aa at %+v, not inside the query %+v", c, q)
	}
	if r, a := s.rects[idSearchReplace], s.rects[idSearchReplaceAll]; a.Y != r.Y || a.X+a.W > r.X+r.W || a.X <= r.X {
		t.Fatalf("Replace All at %+v, not inside the replace field %+v", a, r)
	}
	clickTarget(t, d, idSearchCase)
	d.Settle()
	if !s.search.opts.Case || s.search.query.Value != "handler" {
		t.Fatalf("Aa: case %v, query %q", s.search.opts.Case, s.search.query.Value)
	}
	clickTarget(t, d, idSearchReplace)
	if s.search.field != idSearchReplace {
		t.Fatalf("a click on the replace text: field %q", s.search.field)
	}
}

// A result's line is cut by its row's room: from its start where the match
// then shows, else from a word before the match.
func TestResultsAreCutByTheirRoom(t *testing.T) {
	t.Parallel()
	const line = "    const { firstOption, secondOption, thirdOption } = await loader.authStore(props.identifier, options);"
	h := search.Hit{Text: line, Match: editor.Match{From: buffer.Pos{Col: strings.Index(line, "authStore")}, To: buffer.Pos{Col: strings.Index(line, "authStore") + len("authStore")}}}
	row := func(h search.Hit, cols int) string {
		node := hitRowFit(kit.ListRow{Plain: true}, h, func(text string, from, to int) []layout.Run {
			return []layout.Run{{Text: text[:from]}, {Text: text[from:to]}, {Text: text[to:]}}
		})
		out, _ := layout.SolveAndCompose(node, cols, 1)
		return strings.TrimSpace(ansi.Strip(out))
	}
	for _, tc := range []struct {
		cols       int
		start, end string
	}{
		{120, "const { firstOption", "options);"},
		{90, "const { firstOption", "…"},
		{60, "…thirdOption }", "…"},
		{45, "…await loader.authStore(", "…"},
		{24, "…loader.authStore(", "…"},
	} {
		got := row(h, tc.cols)
		if !strings.HasPrefix(got, tc.start) || !strings.HasSuffix(got, tc.end) || !strings.Contains(got, "authStore") {
			t.Errorf("%d columns: %q", tc.cols, got)
		}
	}
	// A match near the start keeps the whole line's start, however narrow.
	h = search.Hit{Text: "const authStore = useAuthStore();", Match: editor.Match{From: buffer.Pos{Col: 18}, To: buffer.Pos{Col: 30}}}
	if got := row(h, 60); got != "const authStore = useAuthStore();" {
		t.Errorf("with room: %q", got)
	}
}
