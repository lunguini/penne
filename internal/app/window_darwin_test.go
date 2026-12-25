package app

import (
	"github.com/lunguini/penne/internal/vcs"

	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/window"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/extension"
	"github.com/lunguini/penne/internal/localhist"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lspinstall"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/workspace"
)

// TestWindowSnapshotRenders draws the first native frame offscreen in both
// themes: the semantic tree must lay out in points and paint without error,
// and the window must not be blank.
// Kept serial: the snapshot host shares the terminal cell palette.
func TestWindowSnapshotRenders(t *testing.T) {
	for name, th := range map[string]window.Theme{"dark": window.Dark(), "light": window.Light()} {
		t.Run(name, func(t *testing.T) {
			opts := WindowOptions()
			opts.Width, opts.Height, opts.Theme = 120, 30, &th
			a := App(testScannedState(t, copyFixture(t), "cmd/demo/main.go"))
			a.Init = func(*State, flatte.Effects[State]) {}
			img, err := window.Snapshot(a, opts, 1)
			if err != nil {
				t.Fatal(err)
			}
			b := img.Bounds()
			if b.Dx() < 400 || b.Dy() < 200 {
				t.Fatalf("snapshot size %v, want a real window", b)
			}
			if distinctColors(img, 64) < 3 {
				t.Fatal("snapshot is (nearly) blank")
			}
		})
	}
}

// TestFilesTreeSearchVisualSnapshot writes the search pane in both themes
// when PENNE_TREE_FIND_SNAPSHOTS names an output directory.
func TestFilesTreeSearchVisualSnapshot(t *testing.T) {
	dir := os.Getenv("PENNE_TREE_FIND_SNAPSHOTS")
	if dir == "" {
		t.Skip("set PENNE_TREE_FIND_SNAPSHOTS to a directory to write the snapshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	d, _ := treeFindWorkspace(t)
	s := d.State()
	s.focus.Select(int(PaneTree))
	d.Send(char('/'))
	d.Send(char('i'))
	d.Send(char('m'))
	d.Settle()
	for name, theme := range map[string]window.Theme{"dark": window.Dark(), "light": window.Light()} {
		a := App(s)
		a.Init = func(*State, flatte.Effects[State]) {}
		opts := WindowOptions()
		opts.Width, opts.Height, opts.Theme = 120, 30, &theme
		img, err := window.Snapshot(a, opts, 2)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "tree-find-"+name+".png")
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(file, img); err != nil {
			file.Close()
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// TestWindowSnapshotLiveMarkdownWidths covers a live Markdown tab in a
// normal window and at the minimum width. It stays serial because the
// snapshot host shares the terminal cell palette.
func TestWindowSnapshotLiveMarkdownWidths(t *testing.T) {
	for _, width := range []int{140, 80} {
		for name, th := range map[string]window.Theme{"dark": window.Dark(), "light": window.Light()} {
			t.Run(fmt.Sprintf("%d-%s", width, name), func(t *testing.T) {
				s := testScannedState(t, copyFixture(t), "README.md")
				s.ShowLive(true)
				a := App(s)
				a.Init = func(*State, flatte.Effects[State]) {}
				opts := WindowOptions()
				opts.Width, opts.Theme = width, &th
				img, err := window.Snapshot(a, opts, 2)
				if err != nil {
					t.Fatal(err)
				}
				if s.rects[idEditorBody].W <= 0 || distinctColors(img, 64) < 3 || !s.liveShown() {
					t.Fatalf("live view at width %d did not lay out: %+v", width, s.rects[idEditorBody])
				}
			})
		}
	}
}

// TestWindowStatusFollowsTheColumns keeps the caret's place under the
// left side, starting where it does, and the window's header the height
// of the strip AppKit centers the window buttons in.
func TestWindowStatusFollowsTheColumns(t *testing.T) {
	s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
	a := App(s)
	a.Init = func(*State, flatte.Effects[State]) {}
	opts := WindowOptions()
	if _, err := window.Snapshot(a, opts, 1); err != nil {
		t.Fatal(err)
	}
	caret, side := s.rects[idStatusCaret], s.rects[idSideLeft]
	if caret.W == 0 || caret.X != side.X || caret.W != side.W {
		t.Fatalf("status caret %+v, want the left side's columns %+v", caret, side)
	}
	file, right := s.rects[idStatusFile], s.rects[idSideRight]
	// Within a cell: the bar's points round to cells apart from the panes'.
	if d := file.X + file.W - (right.X + right.W); file.W == 0 || right.W == 0 || d < -1 || d > 1 {
		t.Fatalf("status file info %+v, want it to end with the right side %+v", file, right)
	}
	if opts.TitleBarHeight != 40 {
		t.Fatalf("title bar %d points, want the compact toolbar's 40", opts.TitleBarHeight)
	}
}

func distinctColors(img image.Image, step int) int {
	seen := map[[4]uint32]bool{}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += step / 4 {
		for x := b.Min.X; x < b.Max.X; x += step / 4 {
			r, g, bl, a := img.At(x, y).RGBA()
			seen[[4]uint32{r >> 8, g >> 8, bl >> 8, a >> 8}] = true
		}
	}
	return len(seen)
}

// TestDesignReviewSnapshots writes Penne's surfaces as PNGs, in both
// themes, to compare with Flatte's design system by eye: run with
// PENNE_DESIGN_SNAPSHOTS=<dir> (it skips otherwise), then open the files
// beside the showcase (Flatte: go run ./cmd/flat-design -gui).
//
// Kept serial: the snapshot host shares the terminal cell palette.
func TestDesignReviewSnapshots(t *testing.T) {
	dir := os.Getenv("PENNE_DESIGN_SNAPSHOTS")
	if dir == "" {
		t.Skip("set PENNE_DESIGN_SNAPSHOTS to a directory to write them")
	}
	t.Setenv("SHELL", "/bin/sh")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	surfaces := designSurfaces()
	surfaceThemes := map[string][]string{
		"commit-failed":            {"dark"},
		"crumbs-menu":              {"light"},
		"crumbs-sticky":            {"dark"},
		"find-window":              {"dark"},
		"find-window-narrow":       {"light"},
		"main-imported-theme":      {"light"},
		"move-to":                  {"light"},
		"pull-diff":                {"dark"},
		"pull-review":              {"light"},
		"rename-preview":           {"light"},
		"review-find-diff":         {"dark"},
		"review-finds":             {"light"},
		"review-round":             {"light"},
		"review-round-diff":        {"dark"},
		"settings-extensions":      {"dark"},
		"settings-theme-cyberpunk": {"dark"},
		"surround-popover":         {"dark"},
		"worktree-removed":         {"light"},
	}
	if selected := os.Getenv("PENNE_DESIGN_SURFACES"); selected != "" {
		names := strings.Split(selected, ",")
		surfaces = slices.DeleteFunc(surfaces, func(surface designSurface) bool {
			return !slices.Contains(names, surface.name)
		})
	}
	for _, surface := range surfaces {
		for theme, th := range map[string]window.Theme{"dark": window.Dark(), "light": window.Light()} {
			if themes := surfaceThemes[surface.name]; len(themes) > 0 && !slices.Contains(themes, theme) {
				continue
			}
			t.Run(surface.name+"-"+theme, func(t *testing.T) {
				s := surface.show(t)
				if d := os.Getenv("PENNE_DESIGN_DENSITY"); d != "" { // compact or comfortable: every surface at that density
					s.settings.cfg.Appearance.Density = d
				}
				if pt, err := strconv.ParseFloat(os.Getenv("PENNE_DESIGN_TEXT"), 64); err == nil { // every surface at that interface text size
					s.settings.cfg.Appearance.FontSize = pt
				}
				a := App(s)
				a.Init = func(*State, flatte.Effects[State]) {}
				width := 120
				switch surface.name {
				case "markdown-rendered-narrow", "find-window-narrow":
					width = 80
				case "files-tree": // 1280 points
					width = 163
				case "find-window": // the preview beside the results
					width = 180
				case "git-log", "workspace-tabs": // a log beside its details wants a wide window; the search field in the middle of the header too
					width = 160
				}
				opts := WindowOptions()
				opts.Width, opts.Theme = width, &th
				if os.Getenv("PENNE_DESIGN_SMALLEST") != "" {
					opts.Width, opts.Height = opts.MinWidth, opts.MinHeight
				}
				if s.settings.cfg.Appearance.Theme != "" || s.settings.cfg.Appearance.Density != "" || s.settings.cfg.Appearance.FontSize > 0 { // the frame's theme, as the app runs: no window theme over it
					opts.Theme, opts.Appearance = nil, flatte.AppearanceLight
					if theme == "dark" {
						opts.Appearance = flatte.AppearanceDark
					}
				}
				img, err := window.Snapshot(a, opts, 2)
				if err != nil {
					t.Fatal(err)
				}
				if strings.HasSuffix(surface.name, "-glass") {
					img = glassDesktop(img)
				}
				f, err := os.Create(filepath.Join(dir, surface.name+"-"+theme+".png"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := png.Encode(f, img); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// designSurface is one thing Penne shows: a pane, a page or an overlay, with
// something in it.
type designSurface struct {
	name string
	show func(t *testing.T) *State
}

// showWholePreview puts file disk in the Find window's preview, as reading
// it off the loop would.
func showWholePreview(t *testing.T, s *State, disk string) {
	t.Helper()
	file, err := workspace.ReadPath(disk)
	if err != nil {
		t.Fatal(err)
	}
	p := &s.findWin.preview
	p.note, p.text, p.whole = "", buffer.New(file.Lines), true
	p.colors = syntax.NewColors(p.file.path, p.text)
	jobs := p.colors.Want(p.hit.line, passLines)
	p.colors.Apply(jobs, syntax.RunJobs(p.file.path, jobs, nil))
}

// serversAt is about where the language servers begin on Settings ▸
// Languages, in lines.
const serversAt = 58

// designSurfaces are all of them (TestEverySurfaceIsInTheTable).
func designSurfaces() []designSurface {
	languageServers := func(t *testing.T, query string) *State {
		s := testScannedState(t, copyFixture(t), "README.md")
		s.deps.lspInstalls = lspinstall.NewManager(t.TempDir(), func(string) (string, bool) { return "", false })
		s.openTab(settingsTab, true, flatte.Effects[State]{})
		s.settings.group = "languages"
		s.settings.query.InsertText(query)
		s.installs.list = map[string]serverInfo{
			"gopls":                       {managed: "0.24.0"},
			"clangd":                      {managed: "22.1.0", outdated: true},
			"marksman":                    {path: "/opt/homebrew/bin/marksman"},
			"ty":                          {managed: "1.3.0"},
			"tombi":                       {path: "/opt/homebrew/bin/tombi"},
			"vscode-json-language-server": {},
			"yaml-language-server":        {},
			"pyright-langserver":          {},
			"typescript-language-server":  {},
			"bash-language-server":        {},
		}
		s.installs.running = map[string]*serverJob{"rust-analyzer": {done: 40, total: 100}}
		s.installs.failed = map[string]error{"jdtls": lspinstall.ErrNeedsJava}
		s.focus.Select(int(PaneEditor))
		return s
	}
	findWindow := func(t *testing.T) *State {
		s := findSurface(t)
		s.search = searchState{}
		s.setTool(toolSearch, false)
		s.setTool(toolFiles, true)
		fw := &s.findWin
		fw.open = true
		fw.search.query.InsertText("tabs")
		fw.search.include.InsertText("*.go")
		fw.search.asked, fw.search.sel = s.askNow(&fw.search), -1
		search.Run(t.Context(), s.searchFiles(), search.Query{Text: "tabs", Include: []string{"*.go"}, Context: previewContext}, searchLimit,
			func(b search.Batch) { s.searchArrived(&fw.search, b) })
		fw.search.field = idSearchQuery
		s.moveFindPick(1, flatte.Effects[State]{})
		fw.top = 0 // the frame has no size yet
		sr := &fw.search
		showWholePreview(t, s, sr.rows[sr.fileRowOf(sr.sel)].disk)
		return s
	}
	return []designSurface{
		{"files-tree", func(t *testing.T) *State { return explorerState(t) }},
		{"main", func(t *testing.T) *State { return testScannedState(t, copyFixture(t), "cmd/demo/main.go") }},
		{"workspace-tabs", func(t *testing.T) *State { // one waits for the user, one has unsaved files
			return threeWorkspaces(t).keyWindow().s
		}},
		{"workspace-list", func(t *testing.T) *State { // more tabs than fit, and the list of them all
			sh := shellOf(t, "penne", "vue", "flatte", "smolify", "website", "infrastructure", "notes", "design-system", "shop", "a-workspace-with-a-long-name", "blog", "docs", "playground", "scratch", "tools", "lab")
			waits(sh.windows[sh.order()[7]].s)
			s := sh.keyWindow().s
			s.toggleWorkList()
			return s
		}},
		{"workspace-one", func(t *testing.T) *State { // with the + for another
			return shellOf(t, "penne").keyWindow().s
		}},
		{"markdown-live", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.ShowLive(true)
			return s
		}},
		{"markdown-live-rich", func(t *testing.T) *State {
			root := copyFixture(t)
			doc := "# Penne\n\nA Go IDE with **live** Markdown and `inline code`.\n\n## Install\n\n" +
				"- Download the app\n- Open a folder\n\n```bash\ngo install ./cmd/penne\npenne .\n```\n\n" +
				"### Notes\n\n> Quotes stay quiet.\n\n```\nno language here\n```\n"
			if err := os.WriteFile(filepath.Join(root, "README.md"), []byte(doc), 0o644); err != nil {
				t.Fatal(err)
			}
			s := testScannedState(t, root, "README.md")
			s.ShowLive(true)
			return s
		}},
		{"markdown-live-scrolled", func(t *testing.T) *State { // part way into a picture taller than the view
			root := copyFixture(t)
			if err := os.WriteFile(filepath.Join(root, "tall.png"), tallPNG(t, 300, 900), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "README.md"), []byte(tallWindowDoc()), 0o644); err != nil {
				t.Fatal(err)
			}
			s := testScannedState(t, root, "README.md")
			s.ShowLive(true)
			s.CaretForSnapshot(1 << 20)                         // the last line: out of view
			s.activePane().scroll, s.activePane().frac = 4, 9.5 // the picture's line, 9.5 lines into it
			return s
		}},
		{"markdown-live-narrow", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.ShowLive(true)
			return s
		}},
		{"settings-shortcuts", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.showGroup("keyboard", flatte.Effects[State]{})
			s.focus.Select(int(PaneEditor))
			return s
		}},
		{"settings-keymap-recording", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.settings.cfg.Keymap.Preset = "vscode"
			s.resolveKeys()
			s.syncKeymapChoice()
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.showGroup("keyboard", flatte.Effects[State]{})
			s.focus.Select(int(PaneEditor))
			// ⌘K M was just recorded for Language (Clear has ⌘K), and Save
			// All waits for a second key after ⌘E.
			s.settings.conflict = &shortcutConflict{other: mClearTerm,
				mine: keyBinding{first: cmdKey('k'), then: char('m')}, theirs: keyBinding{first: cmdKey('k')}}
			s.settings.recording = keyShortcutPrefix + mSaveAll
			s.settings.recordWait = recordWait{chordWait: chordWait{on: true, first: cmdKey('e')}, key: keyShortcutPrefix + mSaveAll}
			return s
		}},
		{"review-comments", commentedReview},
		{"review-round", secondRoundPage},
		{"review-round-diff", secondRoundDiff},
		{"review-send", commentedPage},
		{"local-history", localHistorySnapshot},
		{"main-chord-wait", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.chordWait = chordWait{on: true, first: cmdKey('k')}
			return s
		}},
		{"go-to-line", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.ShowLauncherForSnapshot(":6:2")
			return s
		}},
		{"recent-files", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			for _, path := range []string{"long.txt", "docs/notes.md", "cmd/demo/main.go"} {
				s.openTab(path, true, flatte.Effects[State]{})
			}
			s.openQuick()
			return s
		}},
		{"parameter-info", func(t *testing.T) *State { // the signature of the call the caret is in, its active parameter set off
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			f := s.currentFile()
			f.doc.SetCursor(buffer.Pos{Line: 5, Col: len("\tfmt.Println(")}, false)
			label := "func Println(a ...any) (n int, err error)"
			s.docInfo = docInfo{kind: docSignature, open: true, pane: s.pane, path: f.path, caret: f.doc.Cursor(), docAnswer: docAnswer{
				help: &lsp.SignatureHelp{
					Signatures: []lsp.Signature{
						{Label: label, Parameters: []lsp.Parameter{{Label: "a ...any", Start: 13, End: 21}}},
						{Label: "func Fprintln(w io.Writer, a ...any) (n int, err error)", Parameters: []lsp.Parameter{{Label: "w io.Writer", Start: 14, End: 25}}},
					},
				},
				docs: []docText{docTextOf("Println formats using the default formats for its operands and writes to standard output.", true), {}},
			}}
			return s
		}},
		{"inlay-hints", func(t *testing.T) *State { // types after names, parameter names before arguments
			s := hintedSurface(t)
			f := s.currentFile()
			f.inlays.set([]lsp.InlayHint{
				{At: lsp.Position{Line: 12, Character: 6}, Label: "[]string", Kind: lsp.InlayType, PaddingLeft: true},
				{At: lsp.Position{Line: 13, Character: 6}, Label: "int", Kind: lsp.InlayType, PaddingLeft: true},
				{At: lsp.Position{Line: 14, Character: 4}, Label: "string", Kind: lsp.InlayType, PaddingLeft: true},
				{At: lsp.Position{Line: 14, Character: 14}, Label: "name:", Kind: lsp.InlayParameter, PaddingRight: true},
				{At: lsp.Position{Line: 14, Character: 24}, Label: "times:", Kind: lsp.InlayParameter, PaddingRight: true},
				{At: lsp.Position{Line: 15, Character: 13}, Label: "a...:", Kind: lsp.InlayParameter, PaddingRight: true},
			}, f.doc.Text(), 0, f.doc.Lines())
			f.doc.SetCursor(buffer.Pos{Line: 14, Col: 4}, false)
			return s
		}},
		{"name-marks", func(t *testing.T) *State { // count where it is used, beside a hint and a find match
			s := hintedSurface(t)
			f := s.currentFile()
			f.inlays.set([]lsp.InlayHint{{At: lsp.Position{Line: 13, Character: 6}, Label: "int", Kind: lsp.InlayType, PaddingLeft: true}}, f.doc.Text(), 0, f.doc.Lines())
			f.doc.SetCursor(buffer.Pos{Line: 15, Col: 20}, false)
			s.names = nameMarks{file: f.openFile, version: f.doc.Version(), places: []namePlace{{13, 1, 6, true}, {14, 24, 29, false}, {15, 18, 23, false}}}
			return s
		}},
		{"swatches", func(t *testing.T) *State { // before a style's colors, one of them the ground's; the other ways to write one
			root := copyFixture(t)
			src := ".shop {\n  color: #336699;\n  background: rgba(200, 60, 40, 0.5);\n  border-color: red;\n  outline: #1e1e1d;\n  fill: #fdfdfd;\n}\n"
			if err := os.WriteFile(filepath.Join(root, "shop.css"), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			s := testScannedState(t, root, "shop.css")
			f := s.currentFile()
			at := func(line, col int, c color.NRGBA) lsp.Color {
				return lsp.Color{Range: lsp.Range{Start: lsp.Position{Line: uint32(line), Character: uint32(col)}}, Color: c}
			}
			f.extras.colors.lines = swatchLines([]lsp.Color{
				at(1, 9, color.NRGBA{0x33, 0x66, 0x99, 0xff}), at(2, 14, color.NRGBA{200, 60, 40, 0x80}), at(3, 16, color.NRGBA{0xff, 0, 0, 0xff}),
				at(4, 11, color.NRGBA{0x1e, 0x1e, 0x1d, 0xff}), at(5, 8, color.NRGBA{0xfd, 0xfd, 0xfd, 0xff}),
			}, f.doc.Text())
			f.doc.SetCursor(buffer.Pos{Line: 1, Col: 9}, false)
			_, _ = s.openQuickFix(f, colorAsk)
			s.quickFix.pending = false
			for _, title := range []string{"rgb(51, 102, 153)", "hsl(210, 50%, 40%)", "oklch(50.35% 0.1 249.38)"} {
				s.quickFix.actions = append(s.quickFix.actions, fixAction{title: title, code: true})
			}
			return s
		}},
		{"call-hierarchy", func(t *testing.T) *State {
			s := hintedSurface(t)
			f := s.currentFile()
			f.doc.SetCursor(buffer.Pos{Line: 7, Col: 6}, false)
			u := s.fileURI(f.path)
			item := func(name, detail string, line uint32) lsp.HierarchyItem {
				return lsp.HierarchyItem{Name: name, Kind: protocol.SymbolKindFunction, Detail: detail, URI: u, Selection: lsp.Range{Start: lsp.Position{Line: line, Character: 5}}}
			}
			mainNode := &hierarchyNode{item: item("main", "func()", 11), depth: 1, open: true, loaded: true}
			testNode := &hierarchyNode{item: item("TestGreet", "func(t *testing.T)", 3), depth: 1}
			testNode.item.URI = s.fileURI("cmd/demo/main_test.go")
			root := &hierarchyNode{item: item("greet", "func(name string, times int) string", 7), open: true, loaded: true, children: []*hierarchyNode{mainNode, testNode}}
			s.hierarchy = &hierarchyPopup{kind: hierarchyCalls, pane: s.pane, anchor: f.doc.Cursor(), nodes: []*hierarchyNode{root}}
			return s
		}},
		{"refactor-this", func(t *testing.T) *State {
			s := hintedSurface(t)
			f := s.currentFile()
			f.doc.SetCursor(buffer.Pos{Line: 14, Col: 8}, false)
			f.doc.SetCursor(buffer.Pos{Line: 14, Col: 30}, true)
			s.quickFix = quickFix{open: true, path: f.path, pane: s.pane, version: f.doc.Version(), caret: f.doc.Cursor(), ask: refactorAsks[mRefactorThis], actions: []fixAction{
				{title: "Extract function", icon: layout.IconHammer}, {title: "Extract variable", icon: layout.IconHammer},
				{title: "Inline call to greet", icon: layout.IconHammer}, {title: "Move to a new file", icon: layout.IconHammer, disabled: "select a declaration"},
			}}
			return s
		}},
		{"quick-doc", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			f := s.currentFile()
			f.doc.SetCursor(buffer.Pos{Line: 5, Col: len("\tfmt.Pr")}, false)
			s.docInfo = docInfo{kind: docDocumentation, open: true, pane: s.pane, path: f.path, caret: f.doc.Cursor(), docAnswer: docAnswer{docs: []docText{docTextOf(
				"```go\nfunc fmt.Println(a ...any) (n int, err error)\n```\n\n---\n\nPrintln formats using the default formats for its operands and writes to standard output. "+
					"Spaces are always added between operands and a newline is appended.\n\nIt returns the number of bytes written and any **write error** encountered.\n\n"+
					"[`fmt.Println` on pkg.go.dev](https://pkg.go.dev/fmt#Println)", true)}}}
			return s
		}},
		{"rename", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			f := s.currentFile()
			f.doc.SetCursor(buffer.Pos{Line: 5, Col: len("\tfmt.Pr")}, false)
			_, at, _ := wordUnderCaret(f.doc)
			p := prompt{open: true, path: f.path, name: at}
			p.query.InsertText("Println")
			p.query.SelectAll()
			s.prompt = p
			s.focus.Select(int(PaneEditor))
			return s
		}},
		{"settings-appearance", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.focus.Select(int(PaneEditor))
			return s
		}},
		{"settings-glass", func(t *testing.T) *State { // Translucency at Strong, over a worst-case desktop (glassDesktop)
			s := testScannedState(t, copyFixture(t), "README.md")
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.settings.cfg.Appearance.Translucency = config.TranslucencyStrong
			s.focus.Select(int(PaneEditor))
			return s
		}},
		{"settings-glass-off", func(t *testing.T) *State { // Translucency Off (the default): the slider at its first stop, on the opaque window
			s := testScannedState(t, copyFixture(t), "README.md")
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.focus.Select(int(PaneEditor))
			return s
		}},
		{"main-gruvbox", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.settings.cfg.Appearance.Theme = "gruvbox"
			return s
		}},
		{"light-editor", func(t *testing.T) *State { // two files opened on their own, the second shown
			root := copyFixture(t)
			s := NewLightLoaded(filepath.Join(root, "README.md"), filepath.Join(root, "cmd", "demo", "main.go"))
			applyTestDeps(t, s)
			return s
		}},
		{"main-neon", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.settings.cfg.Appearance.Theme = "neon"
			return s
		}},
		{"launcher-neon", func(t *testing.T) *State { // the launcher switching themes, in Neon
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.settings.cfg.Appearance.Theme = "neon"
			s.ShowLauncherForSnapshot("theme")
			return s
		}},
		{"main-solarized", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.settings.cfg.Appearance.Theme = "solarized"
			return s
		}},
		{"config-files", func(t *testing.T) *State {
			// The configuration formats, with the Dockerfile open: its colors, and the tree's icons for the others.
			root := copyFixture(t)
			for _, f := range []struct{ sample, file string }{{"kinds.dockerfile", "Dockerfile"}, {"kinds.env", ".env"}, {"kinds.tf", "main.tf"}, {"kinds.nginx", "nginx.conf"}} {
				b, err := os.ReadFile(filepath.Join("..", "syntax", "testdata", f.sample))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, f.file), b, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			return testScannedState(t, root, "Dockerfile")
		}},
		{"settings-dropdown", func(t *testing.T) *State { // Appearance: a segmented choice taken by a press, the theme's dropdown open
			s := testScannedState(t, copyFixture(t), "README.md")
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.focus.Select(int(PaneEditor))
			s.takeChoice(keyMode, flatte.Effects[State]{})
			s.syncThemeChoice()
			s.settings.themeChoice.Open()
			return s
		}},
		{"settings-theme-catppuccin", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.settings.cfg.Appearance.Theme = "catppuccin"
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.focus.Select(int(PaneEditor))
			s.syncThemeChoice()
			s.settings.themeChoice.Open()
			return s
		}},
		{"settings-theme-cyberpunk", func(t *testing.T) *State { // Settings ▸ Appearance in Cyberpunk, chosen
			s := testScannedState(t, copyFixture(t), "README.md")
			s.settings.cfg.Appearance.Theme = "cyberpunk"
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.focus.Select(int(PaneEditor))
			s.syncThemeChoice()
			return s
		}},
		{"settings-languages-servers", func(t *testing.T) *State {
			// Settings ▸ Languages' servers in each state, three of them a
			// Vue project's, one install under way in the status bar.
			s := testScannedState(t, copyFixture(t), "README.md")
			s.deps.lspInstalls = lspinstall.NewManager(t.TempDir(), func(string) (string, bool) { return "", false })
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.settings.group = "languages"
			s.installs.list = map[string]serverInfo{
				"gopls":    {managed: "0.24.0"},
				"clangd":   {managed: "22.1.0", outdated: true},
				"marksman": {path: "/opt/homebrew/bin/marksman"},

				"vue-language-server":           {managed: "3.4.4", node: "node"},
				"typescript-language-server":    {path: "/opt/homebrew/bin/typescript-language-server", node: "node"},
				"vscode-eslint-language-server": {managed: "4.10.0", node: "node"},
			}
			s.settings.cfg.ServersOff = []string{"marksman"}
			s.servers.services = map[serviceKey]*languageService{}
			for id, name := range map[string]string{"vue": lsp.VueServer, "typescript": serverTS, "_eslint": serverESLint} {
				key := serviceKey{root: s.rootAbs(), lang: id}
				s.servers.services[key] = &languageService{key: key, server: name, ready: id != "_eslint", service: lsp.NewAbsent()}
			}
			s.installs.running = map[string]*serverJob{"rust-analyzer": {done: 40, total: 100}}
			s.installs.failed = map[string]error{"jdtls": lspinstall.ErrNeedsJava}
			s.focus.Select(int(PaneEditor))
			s.settings.scroll.at = serversAt
			return s
		}},
		{"settings-extensions", func(t *testing.T) *State {
			// Settings ▸ Extensions: an installed VS Code pack, a Zed theme
			// turned off, and an Open VSX search's results.
			s := testScannedState(t, copyFixture(t), "README.md")
			zed, err := extension.Import(filepath.Join("..", "extension", "testdata", "zed", "harbor.json"))
			if err != nil {
				t.Fatal(err)
			}
			snapshotPacks(t, s, importedHarbor(t), zed)
			s.settings.cfg.DisabledExtensions = []string{zed.ID}
			s.setTool(toolAgents, false) // room for the cards
			var found struct{ Extensions []extension.Listing }
			b, err := os.ReadFile(filepath.Join("..", "extension", "testdata", "openvsx", "search.json"))
			if err == nil {
				err = json.Unmarshal(b, &found)
			}
			if err != nil {
				t.Fatal(err)
			}
			s.settings.exts.query.InsertText("harbor")
			s.settings.exts.searched, s.settings.exts.results = "harbor", found.Extensions
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.settings.group = "extensions"
			s.focus.Select(int(PaneEditor))
			return s
		}},
		{"main-imported-theme", func(t *testing.T) *State { // a TextMate theme, imported and chosen
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			tm, err := extension.Import(filepath.Join("..", "extension", "testdata", "textmate", "Harbor.tmTheme"))
			if err != nil {
				t.Fatal(err)
			}
			snapshotPacks(t, s, tm)
			s.settings.cfg.Appearance.Theme = "textmate.harbor-paper/harbor-paper"
			return s
		}},
		{"settings-languages-python", func(t *testing.T) *State { return languageServers(t, "python server") }},
		{"settings-languages-yaml", func(t *testing.T) *State { return languageServers(t, "yaml schema") }},
		{"settings-editor", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.settings.group = "editor"
			s.focus.Select(int(PaneEditor))
			return s
		}},
		{"settings-editor-changed", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.settings.group = "editor"
			s.settings.cfg.Editor.SoftWrap = true
			s.settings.cfg.Appearance.CodeFontSize = 15
			s.settings.field = keyCodeFont
			s.setTool(toolAgents, false) // room for the controls beside their text
			s.focus.Select(int(PaneEditor))
			return s
		}},
		{"problems", func(t *testing.T) *State { // the indicator over a file with problems, the Problems window beside it
			root := copyFixture(t)
			src := "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc main() {\n\tname := greeting()\n\tfmt.Println(\"hello, penne\")\n\tif err != nil {\n\t\tos.Exit(1)\n\t}\n}\n"
			if err := os.WriteFile(filepath.Join(root, "cmd/demo/main.go"), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			s := testScannedState(t, root, "cmd/demo/main.go")
			at := func(line, from, to uint32) lsp.Range {
				return lsp.Range{Start: lsp.Position{Line: line, Character: from}, End: lsp.Position{Line: line, Character: to}}
			}
			f := s.currentFile()
			f.diagnostics.set([]lsp.Diagnostic{
				{Range: at(8, 1, 5), Severity: lsp.SeverityError, Message: "declared and not used: name", Source: "compiler", Code: "UnusedVar"},
				{Range: at(8, 9, 17), Severity: lsp.SeverityError, Message: "undefined: greeting", Source: "compiler", Code: "UndeclaredName"},
				{Range: at(10, 4, 7), Severity: lsp.SeverityError, Message: "undefined: err", Source: "compiler", Code: "UndeclaredName"},
				{Range: at(4, 1, 5), Severity: lsp.SeverityWarning, Message: "\"os\" imported and not used", Source: "unusedimports"},
			}, f.doc.Text(), 1)
			s.problems.found("internal/store/store.go", "golangci-lint", []lsp.Diagnostic{
				{Range: at(41, 2, 9), Severity: lsp.SeverityWarning, Message: "Error return value of `rows.Close` is not checked", Source: "errcheck"},
				{Range: at(87, 0, 4), Severity: lsp.SeverityInformation, Message: "exported function Open should have comment or be unexported", Source: "revive", Code: "exported"},
				{Range: at(120, 6, 12), Severity: lsp.SeverityHint, Message: "should use strings.EqualFold instead", Source: "gosimple", Code: "S1029"},
			})
			s.problems.found("web/app.ts", "eslint", []lsp.Diagnostic{
				{Range: at(12, 4, 20), Severity: lsp.SeverityError, Message: "'handler' is assigned a value but never used.", Source: "eslint", Code: "no-unused-vars"},
			})
			s.setTool(toolProblems, true)
			s.problems.sel = s.problemRows()[2].key
			s.focus.Select(int(PaneProblems))
			return s
		}},
		{"agents", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			root := s.rootAbs()
			s.agents.checked, s.agents.installed, s.agents.sessions = true, true, agent.Sessions{}
			s.agents.sessions["a"] = &agent.Session{ID: "a", Root: root, Cwd: root, Goal: "port the terminal tabs", Doing: "Running the app tests", State: agent.Working, Reported: true,
				Places: []agent.Place{{Top: root, Branch: "main", Files: 3, Outside: true}}}
			s.agents.sessions["b"] = &agent.Session{ID: "b", Root: root, Cwd: root, Goal: "fix the split bug", Activity: "Editing splitdrag.go", State: agent.Done, Reported: true,
				Places: []agent.Place{{Top: root, Branch: "fix/split", Files: 1, Outside: true}}}
			s.setTool(toolAgents, true)
			s.agents.selected = "b"
			return s
		}},
		{"agents-terminals", func(t *testing.T) *State { // shown, hidden, in a zmx session no terminal shows, outside Penne
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.deps.zmxPath = func() string { return "/opt/zmx" }
			root := s.rootAbs()
			s.agents.checked, s.agents.installed, s.agents.sessions = true, true, agent.Sessions{}
			p := s.ensureTerminalLeaf()
			for i := range 2 {
				tm := &terminal{id: i, screen: term.NewScreen(80, 10, term.NewQueue())}
				t.Cleanup(tm.screen.Close)
				s.terms.list = append(s.terms.list, tm)
				s.panes[p].tabs = append(s.panes[p].tabs, paneTab{terminal: tm})
			}
			s.panes[p].shown = 0
			s.showTerminal(s.terms.list[0])
			s.terms.open = true
			s.hideTab(s.terms.list[1])
			at := func(branch string) []agent.Place {
				return []agent.Place{{Top: root, Branch: branch, Files: 2, Outside: true}}
			}
			s.agents.sessions["a"] = &agent.Session{ID: "a", Root: root, Cwd: root, Goal: "port the terminal tabs", Doing: "Running the app tests", State: agent.Working, Reported: true, Terminal: "0", Places: at("main")}
			s.agents.sessions["b"] = &agent.Session{ID: "b", Root: root, Cwd: root, Goal: "fix the split bug", Activity: "Editing splitdrag.go", State: agent.Idle, Reported: true, Terminal: "1", Places: at("fix/split")}
			s.agents.sessions["c"] = &agent.Session{ID: "c", Root: root, Cwd: root, Label: "lexer-speedup", State: agent.Working, Listed: true, Zmx: "work", Places: at("lexer")}
			s.agents.sessions["d"] = &agent.Session{ID: "d", Root: root, Cwd: root, Label: "docs-pass", State: agent.NeedsInput, Listed: true, Places: at("docs")}
			s.focus.Select(int(PaneSessions))
			return s
		}},
		{"files-agent", filesAgentSurface},
		{"find-in-files", func(t *testing.T) *State {
			s := findSurface(t)
			s.search.opts.Case = true // an option on, as it shows in the field
			return s
		}},
		{"find-window", findWindow},
		{"find-window-narrow", findWindow},
		{"find-window-files", func(t *testing.T) *State {
			s := findSurface(t)
			s.search = searchState{}
			s.setTool(toolSearch, false)
			s.setTool(toolFiles, true)
			fw := &s.findWin
			fw.open, fw.files = true, true
			fw.search.query.InsertText("tabs")
			fw.search.field = idSearchQuery
			fw.names, _ = matchNames(t.Context(), s.searchFiles(), "tabs", searchLimit)
			fw.namesFor = "tabs"
			if len(fw.names) == 0 {
				t.Fatal("no names match")
			}
			s.followFindPreview(flatte.Effects[State]{})
			showWholePreview(t, s, fw.names[0].Path)
			return s
		}},
		{"find-in-files-replace", func(t *testing.T) *State {
			s := findSurface(t)
			sr := &s.search
			sr.searcher, _ = editor.NewSearcher("tabs", sr.opts)
			sr.repl.InsertText("panes")
			sr.replacing, sr.field = true, idSearchReplace
			sr.toggleExcluded(len(sr.rows) - 1)
			return s
		}},
		{"files-agent-narrow", func(t *testing.T) *State {
			s := filesAgentSurface(t)
			s.setNarrow(true)
			return s
		}},
		{"agents-kinds", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			root := s.rootAbs()
			s.agents.checked, s.agents.installed, s.agents.sessions = true, true, agent.Sessions{}
			s.agents.setHookStatus(agent.Codex, hookStatus{installed: true, checked: true})
			s.agents.setHookStatus(agent.Gemini, hookStatus{installed: true, checked: true})
			place := func(branch string, files int) []agent.Place {
				return []agent.Place{{Top: root, Branch: branch, Files: files, Outside: true}}
			}
			s.agents.sessions["c"] = &agent.Session{ID: "c", Root: root, Cwd: root, Goal: "port the terminal tabs", Doing: "Running the app tests", State: agent.Working, Reported: true, Places: place("main", 3)}
			s.agents.sessions["x"] = &agent.Session{ID: "x", Agent: agent.Codex, Root: root, Cwd: root, Goal: "speed up the lexer", Activity: "Running go test ./...", Tool: "Bash", State: agent.NeedsPermission, Reported: true, Places: place("codex/lexer", 2)}
			s.agents.sessions["g"] = &agent.Session{ID: "g", Agent: agent.Gemini, Root: root, Cwd: root, Goal: "explain the build", Activity: "Reading Makefile", State: agent.Idle, Reported: true, Places: place("main", 0)}
			s.agents.sessions["e"] = &agent.Session{ID: "e", Agent: agent.Codex, Root: root, Cwd: root, Goal: "fix the split bug", State: agent.Done, Reported: true, Places: place("fix/split", 1)}
			return s
		}},
		{"waiting", waitingSnapshot},
		{"agents-connect", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.agents.checked, s.agents.sessions = true, agent.Sessions{}
			return s
		}},
		{"main-islands", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.settings.cfg.Appearance.Theme = "islands"
			return s
		}},
		{"settings-theme-search", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.settings.cfg.Appearance.Theme = "islands"
			s.syncThemeChoice()
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.focus.Select(int(PaneEditor))
			s.settings.themeChoice.Open()
			s.settings.themeChoice.Edit(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'a'})
			return s
		}},
		{"terminal-tabs", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			p := s.ensureTerminalLeaf()
			for range 2 {
				q := term.NewQueue()
				tm := &terminal{screen: term.NewScreen(80, 10, q)}
				t.Cleanup(tm.screen.Close)
				s.terms.list = append(s.terms.list, tm)
				s.panes[p].tabs = append(s.panes[p].tabs, paneTab{terminal: tm})
			}
			s.panes[p].shown = 0
			s.showTerminal(s.terms.list[0])
			s.terms.open = true
			return s
		}},
		{"terminal-find", func(t *testing.T) *State { // prompt marks in the gutter (ok, failed, waiting) and the find bar's matches
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			tm := fakeTerminal(t)
			p := addFakeTerminal(s, tm)
			s.panes[p].shown = len(s.panes[p].tabs) - 1
			s.showTerminal(tm)
			s.terms.open = true
			s.focus.Select(int(PaneTerminal))
			mark := "\x1b]133;%s\x07"
			out := fmt.Sprintf(mark, "A") + "~/penne $ " + fmt.Sprintf(mark, "B") + "go test ./internal/term\r\n" + fmt.Sprintf(mark, "C") +
				"ok  \tgithub.com/lunguini/penne/internal/term\t0.512s\r\n" + fmt.Sprintf(mark, "D;0") +
				fmt.Sprintf(mark, "A") + "~/penne $ " + fmt.Sprintf(mark, "B") + "go vet ./internal/term\r\n" + fmt.Sprintf(mark, "C") +
				"internal/term/screen.go:42:2: unreachable code\r\n" + fmt.Sprintf(mark, "D;1") +
				fmt.Sprintf(mark, "A") + "~/penne $ "
			tm.feed([]byte(out))
			f := &tm.find
			f.open, f.focused, f.at = true, true, idFindQuery
			f.query.InsertText("term")
			searcher, err := editor.NewSearcher("term", f.opts)
			if err != nil {
				t.Fatal(err)
			}
			found, err := searchTranscript(t.Context(), tm.screen.Transcript(), searcher)
			if err != nil {
				t.Fatal(err)
			}
			f.matches, f.current = found.spans, len(found.spans)-1
			return s
		}},
		{"rails", func(t *testing.T) *State { // the terminal docked on the right; Commit held over the left bar, its drop line under Files
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			tm := fakeTerminal(t)
			addFakeTerminal(s, tm)
			s.showTerminal(tm)
			s.terms.open = true
			s.moveToolTo("terminal", groupRightTop, 0)
			s.railDrag = railDrag{id: "commit", hold: pointerHold{held: true, moved: true}, over: true, to: groupLeftTop, slot: 1, x: 2, y: 6}
			return s
		}},
		{"file-types", func(t *testing.T) *State {
			root := copyFixture(t)
			if err := os.Mkdir(filepath.Join(root, "kinds"), 0o755); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"README.md", "CHANGES.md", "LICENSE", "Dockerfile", "Makefile", ".gitignore", "go.mod", "go.sum",
				"main.go", "app.js", "index.ts", "tool.py", "lib.rs", "data.json", "config.yaml", "logo.png", "build.sh", "notes.txt", "archive.zip"} {
				if err := os.WriteFile(filepath.Join(root, "kinds", name), []byte("// "+name+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			s := testScannedState(t, root, "kinds/main.go")
			for _, tab := range []string{"kinds/README.md", "kinds/config.yaml", "kinds/lib.rs", "kinds/main.go"} {
				s.openTab(tab, true, flatte.Effects[State]{})
			}
			return s
		}},
		{"completion", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.focus.Select(int(PaneEditor))
			f := s.currentFile()
			f.doc.SetCursor(buffer.Pos{Line: 5, Col: len(f.doc.Line(5))}, false)
			f.doc.Newline()
			f.doc.Insert("fmt.Pr")
			cur := f.doc.Cursor()
			s.completion = completion{open: true, path: f.path, pane: s.pane, seq: 1, start: buffer.Pos{Line: cur.Line, Col: cur.Col - 2}, asked: cur, prefix: "Pr"}
			items := []completionItem{
				{label: "Println", detail: "func fmt.Println(a ...any) (n int, err error)", kind: kindFunction, md: true,
					doc: "Println formats using the default formats for its operands and writes to standard output. Spaces are always added between operands and a newline is appended.\n\nIt returns the number of bytes written and any write error encountered.\n\n```go\nfmt.Println(\"hello\", 42)\n```"},
				{label: "Printf", detail: "func(format string, a ...any) (n int, err error)", kind: kindFunction},
				{label: "Print", detail: "func(a ...any) (n int, err error)", kind: kindFunction,
					doc: "Print formats using the default formats for its operands and writes to standard output. Spaces are added between operands when neither is a string."},
				{label: "Sprint", detail: "func(a ...any) string", kind: kindFunction},
				{label: "Stringer", detail: "interface", kind: kindType},
				{label: "printer", kind: kindText},
			}
			snapshotCompletion(t, s, completionList{items: items})
			return s
		}},
		{"postfix-completion", func(t *testing.T) *State {
			root := copyFixture(t)
			src := "package main\n\nimport \"os\"\n\nfunc clean(p string) error {\n\tos.Remove(p).e\n\treturn nil\n}\n"
			if err := os.WriteFile(filepath.Join(root, "cmd/demo/main.go"), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			s := testScannedState(t, root, "cmd/demo/main.go")
			s.focus.Select(int(PaneEditor))
			f := s.currentFile()
			f.doc.SetCursor(buffer.Pos{Line: 5, Col: len(f.doc.Line(5))}, false)
			cur := f.doc.Cursor()
			s.completion = completion{open: true, path: f.path, pane: s.pane, seq: 1, start: buffer.Pos{Line: cur.Line, Col: cur.Col - 1}, asked: cur, prefix: "e"}
			l, err := askSources(t.Context(), []completionSource{s.postfixSource(f.openFile, cur)}, completionRequest{text: f.doc.Text(), pos: cur})
			if err != nil || len(l.items) == 0 {
				t.Fatalf("no postfix items: %v", err)
			}
			snapshotCompletion(t, s, l)
			return s
		}},
		{"class-completion", func(t *testing.T) *State { // Tailwind's classes, a color's swatch in the mark's place
			root := copyFixture(t)
			if err := os.WriteFile(filepath.Join(root, "box.tsx"), []byte("export const box = <div className=\"bg-e\">hi</div>\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			s := testScannedState(t, root, "box.tsx")
			s.focus.Select(int(PaneEditor))
			f := s.currentFile()
			cur := buffer.Pos{Col: strings.Index(f.doc.Line(0), "bg-e") + len("bg-e")}
			f.doc.SetCursor(cur, false)
			var l completionList
			for _, c := range []struct{ label, color string }{{"bg-emerald-50", "#ecfdf5"}, {"bg-emerald-500", "#00bc7d"}, {"bg-emerald-950", "#002c22"}, {"bg-emerald-500/50", "#00bc7d80"}, {"bg-ellipse", ""}} {
				it := completionItem{label: c.label, server: true, edit: textEdit{from: buffer.Pos{Col: cur.Col - len("bg-e")}, to: cur, text: c.label}}
				if v, ok := extension.ParseColor(c.color); ok {
					it.kind, it.swatch = kindColor, v
				}
				l.items = append(l.items, it)
			}
			s.completion = completion{open: true, path: f.path, pane: s.pane, seq: 1, start: buffer.Pos{Col: cur.Col - len("bg-e")}, back: len("bg-"), joins: "-", asked: cur, prefix: "bg-e"}
			snapshotCompletion(t, s, l)
			return s
		}},
		{"markdown-link-completion", func(t *testing.T) *State {
			root := copyFixture(t)
			for name, text := range map[string]string{
				"docs/guide.md":    "# Guide\n\nStart with the [setup notes](",
				"docs/setup.md":    "# Setup\n",
				"docs/faq.md":      "# FAQ\n",
				"docs/img/map.png": "png",
			} {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			s := testScannedState(t, root, "docs/guide.md")
			s.ShowLive(true)
			s.focus.Select(int(PaneEditor))
			f := s.currentFile()
			f.doc.SetCursor(buffer.Pos{Line: 2, Col: len(f.doc.Line(2))}, false)
			f.doc.Insert("se")
			cur := f.doc.Cursor()
			s.completion = completion{open: true, path: f.path, pane: s.pane, seq: 1, start: buffer.Pos{Line: cur.Line, Col: completionStart(f.path, f.doc.Text(), cur, f.decoration())}, asked: cur}
			l, err := askSources(t.Context(), s.completionSources(f.openFile, cur), completionRequest{text: f.doc.Text(), pos: cur, manual: true})
			if err != nil {
				t.Fatal(err)
			}
			snapshotCompletion(t, s, l)
			return s
		}},
		{"snippet", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.focus.Select(int(PaneEditor))
			f := s.currentFile()
			f.doc.SetCursor(buffer.Pos{Line: 5, Col: len(f.doc.Line(5))}, false)
			f.doc.Newline()
			start := f.doc.Cursor()
			text, stops := parseSnippet("fmt.Printf(${1:format}, ${2:a ...any})$0")
			f.doc.Insert(text)
			s.startSnippet(f, start, text, stops)
			f.doc.Insert(`"%d items\n"`)
			s.moveSnippet(1)
			return s
		}},
		{"find", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.openFind(false, flatte.Effects[State]{})
			s.find.query.InsertText("func")
			return s
		}},
		{"quick-open", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.ShowLauncherForSnapshot("main")
			if s.quick.rankedQ != "main" || len(s.quick.hits) == 0 || s.quick.hits[0].path != "cmd/demo/main.go" {
				t.Fatalf("launcher results for main: %v", quickPaths(s))
			}
			return s
		}},
		{"launcher-empty", func(t *testing.T) *State { // the command center as it opens: recent files and suggestions
			s := testScannedState(t, copyFixture(t), "README.md")
			for _, path := range []string{"long.txt", "cmd/demo/main.go"} {
				s.openTab(path, true, flatte.Effects[State]{})
			}
			s.ShowLauncherForSnapshot("")
			return s
		}},
		{"branch-popover", func(t *testing.T) *State { // the title bar's branch control, open
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.branches.info = vcs.BranchState{Top: s.root, Branch: "feature/islands", Commit: "abc1234",
				Local: []vcs.Branch{{Name: "feature/islands", Current: true, Ahead: 2, Upstream: "origin/feature/islands"}, {Name: "main", Behind: 3, Upstream: "origin/main"},
					{Name: "fix/split-drag"}, {Name: "spike/lsp-inlay"}},
				Remote: []vcs.Branch{{Name: "origin/main"}, {Name: "origin/feature/islands"}, {Name: "origin/release/0.4"}}, Remotes: []string{"origin"}}
			s.branches.open, s.branches.sub = true, -1
			s.branches.cursor = 1
			return s
		}},
		{"workspace-switcher", func(t *testing.T) *State { // the title bar's workspace control, open
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.branches.info = vcs.BranchState{Top: s.root, Branch: "main", Commit: "abc1234", Local: []vcs.Branch{{Name: "main", Current: true}}}
			s.space.name = "Penne"
			s.switcher = switcher{open: true, list: []restore.Info{
				{ID: "ws-1", Name: "Lunguini", Root: "/Users/me/Projects/penne", Folders: []string{"/Users/me/Projects/flatte", "/Users/me/Projects/smolify"}},
				{ID: "/Users/me/Projects/flatte", Root: "/Users/me/Projects/flatte"},
				{ID: "/Users/me/Projects/clients/acme/services/internal-tools/billing", Root: "/Users/me/Projects/clients/acme/services/internal-tools/billing"},
				{ID: "/Users/me/Projects/notes/team.penne-workspace", Name: "Team notes", Root: "/Users/me/Projects/notes", File: "/Users/me/Projects/notes/team.penne-workspace"},
			}}
			s.switcher.cursor = 1
			return s
		}},
		{"branch-submenu", func(t *testing.T) *State { // a branch's actions beside its row
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.branches.info = vcs.BranchState{Top: s.root, Branch: "feature/islands", Commit: "abc1234",
				Local: []vcs.Branch{{Name: "feature/islands", Current: true, Ahead: 2, Upstream: "origin/feature/islands"}, {Name: "main", Behind: 3, Upstream: "origin/main"},
					{Name: "fix/split-drag"}, {Name: "spike/lsp-inlay"}},
				Remote: []vcs.Branch{{Name: "origin/main"}, {Name: "origin/feature/islands"}, {Name: "origin/release/0.4"}}, Remotes: []string{"origin"}}
			s.branches.open = true
			s.branches.cursor = 1
			s.openBranchSub(1)
			return s
		}},
		{"launcher-blend", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			tm := fakeTerminal(t)
			tm.id, tm.label = 1, "dev server"
			addFakeTerminal(s, tm)
			s.hideTab(tm)
			s.launched = []string{quickCommandKey(mNewTerm)}
			s.ShowLauncherForSnapshot("ter")
			return s
		}},
		{"diff", func(t *testing.T) *State {
			root := gitWorkspace(t, map[string]string{"a.txt": numbered(300, nil)},
				map[string]string{"a.txt": numbered(300, map[int]string{5: "c1", 50: "c2", 100: "c3"})})
			d := openWorkspace(t, root, 140)
			openForDiff(t, d, "a.txt")
			return d.State()
		}},
		{"commit", commitSnapshot},
		{"commit-failed", commitFailedSnapshot},
		{"worktree-removed", removedWorktreeSnapshot},
		{"agent-review", agentReviewSnapshot},
		{"review-page", reviewPageSnapshot},
		{"review-finds", reviewNeedlesSnapshot},
		{"review-find-diff", reviewNeedleSnapshot},
		{"review-opinion", opinionSnapshot},
		{"review-opinion-dialog", opinionDialogSnapshot},
		{"branch-review", branchReviewSnapshot},
		{"pull-review", pullReviewSnapshot},
		{"pull-diff", pullDiffSnapshot},
		{"review-whole", wholeReviewSnapshot},
		{"review-committed", reviewCommittedSnapshot},
		{"review-brief", reviewBriefSnapshot},
		{"git-log", gitLogSnapshot},
		{"blame", blameSnapshot},
		{"change-marks", changeMarksSnapshot},
		{"merge", mergeSnapshot},
		{"welcome", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.onboard.recent = []restore.Info{{ID: "/Users/me/Projects/penne", Root: "/Users/me/Projects/penne"}, {ID: "ws-1", Name: "Lunguini", Root: "/Users/me/Projects/flatte", Folders: []string{"/Users/me/Projects/penne"}}}
			s.onboard.agents = []agent.Kind{agent.Claude, agent.Codex}
			s.showWelcome()
			return s
		}},
		{"new-tab", func(t *testing.T) *State {
			s := testState(t, t.TempDir())
			s.noFolder, s.newTab = true, true
			s.onboard.recent = []restore.Info{{ID: "/Users/me/Projects/penne", Root: "/Users/me/Projects/penne"}, {ID: "ws-1", Name: "Lunguini", Root: "/Users/me/Projects/flatte", Folders: []string{"/Users/me/Projects/penne"}}, {ID: "/Users/me/Projects/smolify", Root: "/Users/me/Projects/smolify"}}
			s.focus.Select(int(PaneEditor))
			return s
		}},
		{"surround-popover", func(t *testing.T) *State {
			root := restoreRoot(t, map[string]string{"main.go": "package main\nfunc f() {\n\twork()\n}\n"})
			s := testScannedState(t, root, "main.go")
			s.currentFile().doc.Select(buffer.Pos{Line: 2, Col: 1}, buffer.Pos{Line: 2, Col: 7})
			s.openSurroundWith(flatte.Effects[State]{})
			return s
		}},
		{"move-preview", func(t *testing.T) *State { // no file open; a server at work, and asking
			d, _, _ := openWeb(t)
			s := d.State()
			typeRename(t, d, "src/cart.ts", "basket.ts")
			waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
			svc := s.servicesHere()[0]
			svc.busy, svc.works = true, []lsp.Progress{{Title: "Indexing", Percent: 40}}
			svc.questions = []lsp.ServerMessage{{Text: "Reload the workspace?", Actions: []string{"Reload", "Later"}, Choose: func(string) {}}}
			return s
		}},
		{"move-to", func(t *testing.T) *State {
			d, _, _ := openWeb(t)
			openAll(t, d, "src/main.ts")
			d.Send(flatte.MenuEvent{ID: actMovePath + actSep + "src/cart.ts"})
			waitFor(t, d, "the folders", func(s *State) bool { return s.mover.open && s.mover.folders != nil })
			typeText(d, "src/p")
			return d.State()
		}},
		{"rename-preview", func(t *testing.T) *State {
			root := restoreRoot(t, map[string]string{"src/main.go": "package main\nfunc f() {\n\twork()\n}\n", "other/other.go": "package main\nfunc g() { work() }\n"})
			s := testScannedState(t, root, "src/main.go")
			f := s.currentFile()
			p := &renamePreviewState{open: true, root: s.rootAbs(), pane: s.pane, origin: f.openFile, originVersion: f.doc.Version(), oldName: "work", newName: "run"}
			p.files = []renamePreviewFile{
				{path: "src/main.go", open: f.openFile, version: f.doc.Version(), occurrences: []renamePreviewOccurrence{{edit: lsp.TextEdit{NewText: "run"}, line: 2, from: buffer.Pos{Line: 2, Col: 1}, to: buffer.Pos{Line: 2, Col: 5}, oldLine: "\twork()", newLine: "\trun()", included: true}}},
				{path: "other/other.go", occurrences: []renamePreviewOccurrence{{edit: lsp.TextEdit{NewText: "run"}, line: 1, from: buffer.Pos{Line: 1, Col: 11}, to: buffer.Pos{Line: 1, Col: 15}, oldLine: "func g() { work() }", newLine: "func g() { run() }", included: true}}},
			}
			p.rows = []renamePreviewRow{{file: 0, occurrence: -1}, {file: 0, occurrence: 0}, {file: 1, occurrence: -1}, {file: 1, occurrence: 0}}
			s.renamePreview = p
			return s
		}},
		{"editing-guides", func(t *testing.T) *State { // indent guides, the caret's block stronger, and a pair just closed by typing its opener
			root := copyFixture(t)
			src := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfor i := range 3 {\n\t\tif i%2 == 0 {\n\t\t\tfmt.Println(\"even\", i)\n\n\t\t\tfmt.Println\n\t\t}\n\t}\n}\n"
			if err := os.WriteFile(filepath.Join(root, "cmd/demo/main.go"), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			s := testScannedState(t, root, "cmd/demo/main.go")
			f := s.currentFile()
			f.doc.SetCursor(buffer.Pos{Line: 9, Col: len("\t\t\tfmt.Println")}, false)
			s.afterEdit(s.typeRune(f.openFile, f.doc, '('), flatte.Effects[State]{})
			return s
		}},
		{"large-file", func(t *testing.T) *State { // large-file mode: the bar over the code, no colors, guides or wrapping
			root := copyFixture(t)
			src := "package main\n\nvar table = []int{" + strings.Repeat("1, 2, 3, 4, ", largeLineChars/12+20) + "}\n\nfunc main() {\n\tfor range table {\n\t\tprintln(\"x\")\n\t}\n}\n"
			if err := os.WriteFile(filepath.Join(root, "cmd/demo/main.go"), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			return testScannedState(t, root, "cmd/demo/main.go")
		}},
		{"crumbs-sticky", crumbsSnapshot(false)}, // breadcrumbs, and the headers pinned over code scrolled into a method
		{"crumbs-menu", crumbsSnapshot(true)},    // a breadcrumb's sibling list
		{"outline", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.setTool(toolOutline, true)
			return s
		}},
		{"language-picker", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.openLanguage()
			return s
		}},
		{"indentation-picker", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			s.openIndent()
			return s
		}},
		{"branch-picker", func(t *testing.T) *State { // the branch to review
			s := testScannedState(t, copyFixture(t), "README.md")
			s.branches.info = vcs.BranchState{Top: s.root, Branch: "main", Commit: "abc1234"}
			for i := range 14 {
				s.branches.info.Local = append(s.branches.info.Local, vcs.Branch{Name: "feature/a-longer-branch-name-" + strconv.Itoa(i)})
			}
			s.openRefPick("")
			return s
		}},
		{"font-picker", func(t *testing.T) *State {
			s := testScannedState(t, copyFixture(t), "README.md")
			s.openTab(settingsTab, true, flatte.Effects[State]{})
			s.showGroup("appearance", flatte.Effects[State]{})
			s.focus.Select(int(PaneEditor))
			for i := range 14 {
				s.settings.fonts.families = append(s.settings.fonts.families, window.FontFamily{Name: "Family " + strconv.Itoa(i), Monospace: i%2 == 0})
			}
			s.openFontPicker(keyFont, flatte.Effects[State]{})
			return s
		}},
		{"locations", func(t *testing.T) *State { // the places a name goes to
			s := testScannedState(t, copyFixture(t), "cmd/demo/main.go")
			var targets []navigationTarget
			for i := range 14 {
				targets = append(targets, navigationTarget{path: "cmd/demo/file" + strconv.Itoa(i) + ".go"})
			}
			s.openNavigationPopup(navigationLocations, s.navigationAnchor(), targets, len(targets), false)
			return s
		}},
		{"diff-options", func(t *testing.T) *State {
			s := commitSnapshot(t)
			s.shownDiff().diffOverflow = true
			return s
		}},
		{"diff-symbols", func(t *testing.T) *State {
			s := commitSnapshot(t)
			s.openDiffSymbols(s.shownDiff())
			return s
		}},
		{"commit-messages", func(t *testing.T) *State { // the recent ones
			s := commitSnapshot(t)
			for i := range 14 {
				s.commit.history = append(s.commit.history, "Say what the parser could not read, part "+strconv.Itoa(i))
			}
			s.commit.histOpen = true
			return s
		}},
		{"log-branch-menu", func(t *testing.T) *State {
			s := gitLogSnapshot(t)
			key := "refs/heads/feature"
			s.gitLog.tree.menu.show(logRefPrefix+key, s.logRefItems(key))
			return s
		}},
	}
}

// localHistorySnapshot is a file's local history over the diff of a
// version against it, a change picked to revert.
func localHistorySnapshot(t *testing.T) *State {
	root := copyFixture(t)
	path := "cmd/demo/main.go"
	now := "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc main() {\n\tname := \"penne\"\n\tif len(os.Args) > 1 {\n\t\tname = os.Args[1]\n\t}\n\tfmt.Println(greet(name))\n}\n\nfunc greet(name string) string {\n\treturn \"hello, \" + name\n}\n"
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(path)), []byte(now), 0o644); err != nil {
		t.Fatal(err)
	}
	s := testScannedState(t, root, path)
	at := time.Date(2026, 12, 10, 14, 32, 5, 0, time.Local)
	entry := func(label string, ago time.Duration) localhist.Entry {
		return localhist.Entry{Time: at.Add(-ago), Path: path, Label: label, Hash: strings.Repeat("a", 64)}
	}
	versions := []keptVersion{
		{entry: entry("Agent: add a name argument", 0), added: 6, removed: 1},
		{entry: entry("Saved", 4*time.Minute), added: 1, removed: 1},
		{entry: entry("Before Rename hello → greet", 9*time.Minute)},
		{entry: entry("Changed outside Penne", 26*time.Minute), added: 2, removed: 2},
		{entry: entry("Opened", 3*time.Hour), first: true},
	}
	key := localKey(path, 0, 0, false)
	s.histories = map[string]*historyList{key: {path: path, local: true, versions: versions}}
	s.histories[key].list.SetCount(len(versions))
	s.histories[key].list.Select(3)
	s.openTab(historyPrefix+key, true, flatte.Effects[State]{})
	f := s.files[path]
	work := f.doc.Text().LinesRange(nil, 0, f.doc.Lines())
	base := []string{"package main", "", "import \"fmt\"", "", "func main() {", "\tfmt.Println(hello(\"penne\"))", "}", "", "func hello(name string) string {", "\treturn \"hello, \" + name", "}"}
	rev := localRev(versions[3].entry)
	dv := &diffView{path: path, rev: rev, base: vcs.Base{Lines: base, Rev: rev}, work: work, computed: true, from: f, ver: f.doc.Version()}
	dv.ops = diff.Tidy(base, diff.Lines(base, work))
	dv.removed, dv.added = diffStats(dv.ops)
	dv.pairs, dv.rpairs = diff.Pairs(dv.ops), map[int]int{}
	for a, b := range dv.pairs {
		dv.rpairs[b] = a
	}
	dv.pickA, dv.pickB = map[int]bool{8: true}, map[int]bool{15: true} // hello → greet, picked
	s.diffs[diffKey(path, rev)] = dv
	s.splitEditor(dropBottom)
	s.openTab(diffTab(diffKey(path, rev)), false, flatte.Effects[State]{})
	return s
}

// snapshotPacks installs packs and applies them, as the startup read
// would (snapshots run no Init).
func snapshotPacks(t *testing.T, s *State, packs ...extension.Built) {
	t.Helper()
	dir, err := s.deps.extensionsDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range packs {
		if _, err := extension.Install(dir, b); err != nil {
			t.Fatal(err)
		}
	}
	read, err := readPacks(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.settings.exts.packs, s.settings.exts.loaded = read, true
	s.packsChanged()
}

// snapshotCompletion lands l as the popup's answer, ranked by the word
// asked for, with the selected item's side panel ready.
func snapshotCompletion(t *testing.T, s *State, l completionList) {
	c := &s.completion
	c.ranking = noRanking
	s.completionAnswered(c.seq, completionAnswer{list: l, start: c.start.Col, joins: c.joins, word: c.prefix, hits: rankCompletion(l.items, c.prefix, nil)}, nil, flatte.Effects[State]{})
	if c.cursor < len(c.hits) {
		item := c.hits[c.cursor].Index
		c.panel = completionPanelOf(t.Context(), c.items[item])
		c.panel.item, c.panel.ready = item, true
	}
}

// hintedSurface is the fixture with a Go file worth hints and a
// hierarchy, open.
func hintedSurface(t *testing.T) *State {
	t.Helper()
	root := copyFixture(t)
	src := "package main\n\nimport (\n\t\"fmt\"\n\t\"strings\"\n)\n\nfunc greet(name string, times int) string {\n\treturn strings.Repeat(\"hi \"+name+\" \", times)\n}\n\n" +
		"func main() {\n\twords := strings.Fields(\"hello penne\")\n\tcount := len(words)\n\tmsg := greet(words[0], count)\n\tfmt.Println(msg, count)\n}\n"
	if err := os.WriteFile(filepath.Join(root, "cmd/demo/main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return testScannedState(t, root, "cmd/demo/main.go")
}

// crumbsSnapshot is a Python file scrolled into a long method, its caret in
// it: the breadcrumb bar and the pinned headers; with menu, the sibling list
// of the method's segment open.
func crumbsSnapshot(menu bool) func(t *testing.T) *State {
	return func(t *testing.T) *State {
		root := copyFixture(t)
		var b strings.Builder
		b.WriteString("class OrderBook:\n    def __init__(self):\n        self.orders = []\n\n    def settle(self, day):\n        total = 0\n")
		for i := range 60 {
			fmt.Fprintf(&b, "        total += self.orders[%d].price * day.rate\n", i)
		}
		b.WriteString("        return total\n\n    def cancel(self, order):\n        self.orders.remove(order)\n\ndef main():\n    OrderBook().settle(1)\n")
		if err := os.WriteFile(filepath.Join(root, "book.py"), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		s := testScannedState(t, root, "book.py")
		s.loadStructureSync()
		f := s.currentFile()
		f.doc.SetCursor(buffer.Pos{Line: 30, Col: 8}, false)
		f.scroll = 24
		s.focus.Select(int(PaneEditor))
		if menu {
			s.openCrumbs(s.pane, 2) // settle, among the class's methods
		}
		return s
	}
}

// glassDesktop is a translucent window's snapshot over a worst-case desktop
// (black, white and grey bands, and a saturated one), as the blur would show
// it if it passed the desktop through unchanged: the real material's tint
// only helps, and no real wallpaper is drawn here.
func glassDesktop(img image.Image) image.Image {
	b := img.Bounds()
	out := image.NewRGBA(b)
	bands := []color.RGBA{{0, 0, 0, 0xff}, {0xff, 0xff, 0xff, 0xff}, {0x80, 0x80, 0x80, 0xff}, {0xe0, 0x40, 0x20, 0xff}}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			out.Set(x, y, bands[((x+y)/160)%len(bands)])
		}
	}
	draw.Draw(out, b, img, b.Min, draw.Over)
	return out
}
