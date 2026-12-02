package app

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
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
	if s.hideSearch || s.focused() != PaneSearch || s.search.field != idSearchQuery {
		t.Fatalf("not open: hidden %v, focus %v, field %q", s.hideSearch, s.focused(), s.search.field)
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
	s.hideTree, s.hideSearch = true, false
	s.focus.Select(int(PaneSearch))
	s.search.query.InsertText("tabs")
	s.search.include.InsertText("*.go")
	s.search.asked = s.askNow(&s.search)
	search.Run(t.Context(), s.searchFiles(), search.Query{Text: "tabs", Include: []string{"*.go"}}, searchLimit, func(b search.Batch) { s.searchArrived(&s.search, b) })
	s.search.sel = s.search.nextHit(s.search.nextHit(-1, 1), 1)
	return s
}
