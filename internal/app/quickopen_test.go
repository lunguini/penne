package app

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
)

func quickPaths(s *State) []string {
	var out []string
	for _, h := range s.quick.hits {
		out = append(out, h.path)
	}
	return out
}

func started(t *testing.T) *flatest.Driver[State] {
	t.Helper()
	d := flatest.Start(App(testState(t, copyFixture(t))), 120)
	t.Cleanup(d.Close)
	d.Settle()
	return d
}

func TestQuickOpenFindsAndOpensAFile(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p'))
	if !s.quick.open {
		t.Fatal("⌘P did not open the finder")
	}
	// Empty query: every known file, ignored ones last.
	got := quickPaths(s)
	if len(got) != 6 || got[len(got)-1] != "logo.bin" || !s.quick.hits[len(got)-1].ignored {
		t.Fatalf("empty query lists %v", got)
	}
	if !strings.Contains(frameText(d.Frame()), "Search files, commands") {
		t.Fatalf("panel not drawn:\n%s", frameText(d.Frame()))
	}
	typeText(d, "mgo")
	d.Settle()
	if got := quickPaths(s); len(got) == 0 || got[0] != "cmd/demo/main.go" {
		t.Fatalf("mgo → %v", got)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.quick.open || s.currentFile().path != "cmd/demo/main.go" || !s.currentFile().ready() || s.focused() != PaneEditor {
		t.Fatalf("enter: open=%v file=%q focus=%v", s.quick.open, s.currentFile().path, s.focused())
	}
	if s.tree.CursorID() != "cmd/demo/main.go" {
		t.Fatalf("tree cursor = %q, want the opened file revealed", s.tree.CursorID())
	}
}

func TestQuickOpenEnterBeforeRankingLandsUsesTheTypedQuery(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "notes")
	d.Send(key(flatte.KeyEnter)) // no Settle: the background rank has not landed
	d.Settle()
	if s.currentFile().path != "docs/notes.md" {
		t.Fatalf("opened %q", s.currentFile().path)
	}
}

func TestQuickOpenChoosesTheFileInTheSelectedRow(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, nil)
	projects := t.TempDir()
	d := launch(t, root)
	var files []string
	for _, name := range []string{"one", "two"} {
		project := filepath.Join(projects, name, "parent", "project")
		if err := os.MkdirAll(project, 0o755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(realPath(project), "README.md")
		if err := os.WriteFile(path, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, path)
		d.Send(flatte.MenuEvent{ID: mAddFolder})
		d.Answer(flatte.DialogResult{Paths: []string{project}})
		d.Settle()
	}

	for _, want := range files {
		d.Send(cmdKey('p'))
		if got := strings.Count(frameText(d.Frame()), "project · parent: README.md"); got != 2 {
			t.Fatalf("want two identical labels, got %d:\n%s", got, frameText(d.Frame()))
		}
		d.Send(key(flatte.KeyEnter))
		d.Settle()
		if got := d.State().currentFile().path; got != want {
			t.Fatalf("opened %q, want %q", got, want)
		}
	}
}

func TestQuickOpenRecentFirstAndPreviousFileOnEnter(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "long")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().path != "long.txt" {
		t.Fatalf("opened %q", s.currentFile().path)
	}
	// Recent files lead, most recent first; Enter goes back to the previous one.
	d.Send(cmdKey('p'))
	if got := quickPaths(s); got[0] != "long.txt" || got[1] != "README.md" || s.quick.cursor != 1 {
		t.Fatalf("recent order %v, cursor %d", got[:2], s.quick.cursor)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().path != "README.md" {
		t.Fatalf("enter on empty query opened %q", s.currentFile().path)
	}
	// Edits survive the round trip (open files are kept).
	if s.currentFile().doc.Dirty() {
		t.Fatal("unexpected dirty file")
	}
}

func TestQuickOpenKeysAndMouse(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p'))
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyUp))
	if s.quick.cursor != 1 {
		t.Fatalf("cursor = %d", s.quick.cursor)
	}
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyUp)) // clamps at the top
	if s.quick.cursor != 0 {
		t.Fatalf("cursor = %d", s.quick.cursor)
	}
	d.Send(cmdKey('p')) // ⌘P again steps down
	if s.quick.cursor != 1 {
		t.Fatalf("⌘P again: cursor = %d", s.quick.cursor)
	}
	d.Send(flatte.PasteEvent{Text: "READ\nME"})
	d.Settle()
	if s.quick.query.Value != "README" || quickPaths(s)[0] != "README.md" {
		t.Fatalf("paste: %q → %v", s.quick.query.Value, quickPaths(s))
	}
	// Typing never reaches the editor or the tree while the finder is open.
	typeText(d, "zzzz")
	d.Settle()
	if len(s.quick.hits) != 0 || len(s.quick.entries) != 1 || !strings.Contains(frameText(d.Frame()), "Find “READMEzzzz” in Files") {
		t.Fatalf("no-match state: %v\n%s", quickPaths(s), frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEscape))
	if s.quick.open {
		t.Fatal("esc did not close")
	}
	// A click on a row opens it; a click outside closes.
	d.Send(cmdKey('p'))
	x, y := textAt(t, d, "main.go  cmd")
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if s.quick.open || s.currentFile().path != "cmd/demo/main.go" {
		t.Fatalf("row click: open=%v file=%q", s.quick.open, s.currentFile().path)
	}
	d.Send(cmdKey('p'))
	x, y = textAt(t, d, "FILES")
	d.Send(flatte.MouseEvent{X: x, Y: y + 2, Button: flatte.MouseLeft, Action: flatte.MousePress})
	if s.quick.open {
		t.Fatal("outside click did not close")
	}
}

func TestQuickOpenScrollsWithTheCursor(t *testing.T) {
	t.Parallel()
	q := quickOpen{}
	for range 30 {
		q.entries = append(q.entries, quickEntry{})
	}
	q.move(quickRows) // to row 12: just past the window
	if q.cursor != quickRows || q.top != 1 {
		t.Fatalf("cursor %d top %d", q.cursor, q.top)
	}
	q.move(100)
	if q.cursor != 29 || q.top != 30-quickRows {
		t.Fatalf("end: cursor %d top %d", q.cursor, q.top)
	}
	q.move(-100)
	if q.cursor != 0 || q.top != 0 {
		t.Fatalf("start: cursor %d top %d", q.cursor, q.top)
	}
}

func TestQuickOpenFindsCommandsAndRunsThem(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "Files")
	d.Settle()
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "COMMANDS") || !strings.Contains(frame, "Files") || !strings.Contains(frame, s.chord(mToggleFiles)) {
		t.Fatalf("command result or active shortcut missing:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.quick.open || s.toolOn(toolFiles) {
		t.Fatalf("command did not run: launcher open=%v files shown=%v", s.quick.open, s.toolOn(toolFiles))
	}
}

func TestQuickOpenCommandModeAndReservedSymbolPrefixes(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p', flatte.ModShift))
	d.Settle()
	if !s.quick.open || !strings.Contains(frameText(d.Frame()), "COMMANDS") {
		t.Fatalf("⇧⌘P did not open command mode:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(cmdKey('p'))
	typeText(d, "@main")
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "Open a source file to search its symbols") || strings.Contains(frameText(d.Frame()), "Symbols coming later") {
		t.Fatalf("current-file symbol mode without an open file:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(cmdKey('p'))
	typeText(d, "#main")
	d.Settle()
	if strings.Contains(frameText(d.Frame()), "Symbols coming later") || !strings.Contains(frameText(d.Frame()), "main") {
		t.Fatalf("project symbol mode should find main:\n%s", frameText(d.Frame()))
	}
}

func TestQuickOpenCurrentSymbolsPreviewAndEnter(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	current := s.currentFile()
	wantOriginal := current.doc.Cursor()

	d.Send(cmdKey('p'))
	typeText(d, "@main")
	d.Settle()
	if len(s.quick.entries) != 1 || s.quick.entries[0].kind != quickEntrySymbol || s.quick.entries[0].symbol.Name != "main" {
		t.Fatalf("@main results: %+v", s.quick.entries)
	}
	d.Send(key(flatte.KeyDown))
	if got := current.doc.Cursor(); got.Line != 4 || got.Col != 5 {
		t.Fatalf("preview cursor = %+v, want main at line 5 column 6", got)
	}
	d.Send(key(flatte.KeyEscape))
	if got := current.doc.Cursor(); got != wantOriginal {
		t.Fatalf("Esc restored cursor to %+v, want %+v", got, wantOriginal)
	}

	d.Send(cmdKey('p'))
	typeText(d, "@ma")
	d.Settle()
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.quick.open || s.currentFile().path != "cmd/demo/main.go" || s.focused() != PaneEditor {
		t.Fatalf("Enter did not accept @ symbol: open=%v path=%q focus=%v", s.quick.open, s.currentFile().path, s.focused())
	}
	if got := s.currentFile().doc.Cursor(); got.Line != 4 || got.Col != 5 {
		t.Fatalf("Enter cursor = %+v, want main at line 5 column 6", got)
	}
}

func TestQuickOpenCurrentSymbolsUseTheOpenDocument(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModSuper})
	d.Send(key(flatte.KeyEnter))
	typeText(d, "func Fresh() {}")
	d.Settle()

	d.Send(cmdKey('p'))
	typeText(d, "@")
	d.Settle()
	if len(s.quick.entries) < 2 || s.quick.entries[0].symbol.Name != "main" || s.quick.entries[1].symbol.Name != "Fresh" {
		t.Fatalf("empty @ order from open document: %+v", s.quick.entries)
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(cmdKey('p'))
	typeText(d, "@Fresh")
	d.Settle()
	if len(s.quick.entries) != 1 || s.quick.entries[0].symbol.Name != "Fresh" {
		t.Fatalf("@Fresh did not see the unsaved definition: %+v", s.quick.entries)
	}
}

func TestQuickOpenProjectSymbolsRankAndOpenAt(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{
		"pkg/store.go": "package store\n\ntype Store struct{}\nfunc (s *Store) Lookup() {}\n",
		"pkg/other.go": "package store\nfunc LookupAll() {}\n",
	})
	d := launch(t, root)
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "#lookup")
	d.Settle()
	if len(s.quick.entries) == 0 || s.quick.entries[0].kind != quickEntrySymbol {
		t.Fatalf("#lookup results: %+v", s.quick.entries)
	}
	entry := s.quick.entries[0]
	if entry.symbol.Name != "Lookup" || entry.symbol.Kind != "method" || entry.symbol.Container != "Store" || entry.symbolPath != "pkg/store.go" {
		t.Fatalf("top project symbol = %+v", entry)
	}
	if !strings.Contains(frameText(d.Frame()), "pkg/store.go:4") {
		t.Fatalf("project result does not show its relative path and line:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.quick.open || s.currentFile().path != "pkg/store.go" || !s.currentFile().ready() {
		t.Fatalf("Enter did not open project symbol: open=%v path=%q", s.quick.open, s.currentFile().path)
	}
	if got := s.currentFile().doc.Cursor(); got.Line != 3 || got.Col != entry.symbol.Col {
		t.Fatalf("opened at %+v, want symbol position line=%d col=%d", got, entry.symbol.Line, entry.symbol.Col)
	}
}

func TestQuickOpenProjectSymbolIndexUpdatesChangedFile(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"pkg/data.go": "package pkg\nfunc Before() {}\n"})
	d := launch(t, root)
	d.Advance(treeWatchEvery)
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "#Before")
	d.Settle()
	if len(s.quick.entries) == 0 || s.quick.entries[0].symbol.Name != "Before" {
		t.Fatalf("initial symbol index: %+v", s.quick.entries)
	}
	d.Send(key(flatte.KeyEscape))
	if err := os.WriteFile(filepath.Join(root, "pkg", "data.go"), []byte("package pkg\nfunc After() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Advance(treeWatchEvery)
	d.Send(cmdKey('p'))
	typeText(d, "#After")
	d.Settle()
	if len(s.quick.entries) == 0 || s.quick.entries[0].symbol.Name != "After" {
		t.Fatalf("updated symbol index: %+v", s.quick.entries)
	}
}

func TestQuickOpenCommandPrefixShowsOnlyCommands(t *testing.T) {
	t.Parallel()
	d := started(t)
	d.Send(cmdKey('p'))
	typeText(d, ">New Terminal")
	d.Settle()
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "COMMANDS") || !strings.Contains(frame, "New Terminal") || strings.Contains(frame, "Settings  ") {
		t.Fatalf("> prefix should narrow results to commands:\n%s", frame)
	}
}

func TestQuickOpenFlipsASwitchInPlaceAndCmdEnterShowsIt(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "Line numbers")
	d.Settle()
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "Line numbers  Editor · Display") || !strings.Contains(frame, "On │") || !strings.Contains(frame, "↩ turn off") {
		t.Fatalf("switch setting not listed with its state:\n%s", frame)
	}
	// Enter turns it off and on again, the launcher staying open on it.
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	frame = frameText(d.Frame())
	if !s.quick.open || !s.settings.cfg.Editor.HideLineNumbers || !strings.Contains(frame, "Off │") || !strings.Contains(frame, "↩ turn on") {
		t.Fatalf("Enter did not turn line numbers off in place: open=%v hidden=%v\n%s", s.quick.open, s.settings.cfg.Editor.HideLineNumbers, frame)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if !s.quick.open || s.settings.cfg.Editor.HideLineNumbers {
		t.Fatal("a second Enter did not turn line numbers back on")
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
	d.Settle()
	if s.quick.open || !s.settingsShown() || s.settings.shownGroup() != "editor" || !strings.Contains(frameText(d.Frame()), "Line numbers") {
		t.Fatalf("setting did not open in its Settings group: open=%v page=%v group=%q\n%s", s.quick.open, s.settingsShown(), s.settings.shownGroup(), frameText(d.Frame()))
	}
}

func TestQuickOpenOpensDuplicateSettingNamesInTheChosenGroup(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "Cursor style Terminal")
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "Cursor style") {
		t.Fatal("terminal cursor setting not found")
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	frame := frameText(d.Frame())
	if !s.settingsShown() || s.settings.shownGroup() != "terminal" || !strings.Contains(frame, "The terminal cursor's shape.") || strings.Contains(frame, "The text cursor's shape.") {
		t.Fatalf("setting did not open unambiguously in Terminal: page=%v group=%q\n%s", s.settingsShown(), s.settings.shownGroup(), frame)
	}
}

func TestQuickOpenPathResultsLeadWithFilesAndCommandEnterOpensToTheSide(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "cmd/demo/main.go")
	d.Settle()
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "Files") || !strings.Contains(frame, "main.go  cmd") {
		t.Fatalf("path query should show file results:\n%s", frame)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
	d.Settle()
	if s.quick.open || len(s.panes) < 2 || s.currentFile().path != "cmd/demo/main.go" {
		t.Fatalf("⌘Enter did not open to the side: open=%v panes=%d file=%q", s.quick.open, len(s.panes), s.currentFile().path)
	}
}

func TestQuickLauncherPathQueryGroupsFilesBeforeCommands(t *testing.T) {
	t.Parallel()
	candidates := []quickCandidate{{path: "foo/bar.go", label: "foo/bar.go"}}
	catalog := quickCatalog{commands: []quickCommand{{id: "x", label: "foo/bar.go", text: "foo/bar.go"}}}
	result := rankQuickEntries(candidates, catalog, "foo/bar.go", false)
	if len(result.entries) != 2 || result.entries[0].kind != quickEntryFile || result.entries[1].kind != quickEntryCommand {
		t.Fatalf("path query result order = %+v", result.entries)
	}
}

func TestQuickOpenPlaceChooserKeepsFileOnlySearch(t *testing.T) {
	t.Parallel()
	candidates := []quickCandidate{{path: "@main.go", label: "@main.go"}}
	result := rankQuickEntries(candidates, quickCatalog{}, "@main", true)
	if len(result.entries) != 1 || result.entries[0].kind != quickEntryFile || result.message != "" {
		t.Fatalf("place picker results = %+v, message %q", result.entries, result.message)
	}
}

func TestQuickOpenFindsAgentSessionsAsActions(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	s.agents.sessions["session-42"] = &agent.Session{
		ID: "session-42", Root: s.rootAbs(), Cwd: s.rootAbs(), State: agent.Working, Goal: "Fix syntax coloring",
	}
	d.Send(cmdKey('p'))
	typeText(d, "Fix syntax coloring")
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "AGENT SESSIONS") || !strings.Contains(frameText(d.Frame()), "Fix syntax coloring") {
		t.Fatalf("agent session action not found:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.quick.open || s.focused() != PaneSessions || !s.toolOn(toolAgents) {
		t.Fatalf("agent session action did not open the session pane: open=%v focus=%v hidden=%v", s.quick.open, s.focused(), !s.toolOn(toolAgents))
	}
}

func TestQuickOpenShowsRecentCommandsWhenEmpty(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	s.menu(mToggleAgents, flatte.Effects[State]{})
	d.Send(cmdKey('p'))
	d.Settle()
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "RECENTLY USED") || !strings.Contains(frame, "Agents") {
		t.Fatalf("empty launcher should include recent commands:\n%s", frame)
	}
}

func TestQuickOpenProjectSymbolsIncludeAddedFolders(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"root.go": "package root\nfunc Root() {}\n"})
	extra := t.TempDir()
	if err := os.WriteFile(filepath.Join(extra, "extra.go"), []byte("package extra\nfunc External() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root)
	d.Send(flatte.MenuEvent{ID: mAddFolder})
	d.Answer(flatte.DialogResult{Paths: []string{extra}})
	d.Settle()
	d.Send(cmdKey('p'))
	typeText(d, "#External")
	d.Settle()
	if len(d.State().quick.entries) == 0 || d.State().quick.entries[0].symbol.Name != "External" || d.State().quick.entries[0].symbolPath != filepath.Join(realPath(extra), "extra.go") {
		t.Fatalf("added-folder symbol results: %+v", d.State().quick.entries)
	}
}

func TestQuickLauncherCatalogCoversRegistryAndSettings(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	catalog := s.quickCatalog()
	here := slices.DeleteFunc(slices.Clone(commands), func(c command) bool { return !s.commandHere(c.id) })
	if len(catalog.commands) != len(here) || len(here) != len(commands)-1-len(workTabCommands) { // Open Folder as Project is the light editor's, the workspace tabs' need windows
		t.Fatalf("catalog has %d commands, registry %d, %d here", len(catalog.commands), len(commands), len(here))
	}
	for _, command := range here {
		found := false
		for _, item := range catalog.commands {
			if item.id == command.id {
				found = true
				if item.shortcut != s.chord(command.id) {
					t.Errorf("%s shortcut = %q, want active keymap %q", command.id, item.shortcut, s.chord(command.id))
				}
				break
			}
		}
		if !found {
			t.Errorf("command %q missing from launcher", command.id)
		}
	}
	var defs []settingDef
	for _, def := range s.settingDefinitions() {
		if launchable(def) {
			defs = append(defs, def)
		}
	}
	if len(catalog.settings) != len(defs) {
		t.Fatalf("catalog has %d settings, Settings defines %d", len(catalog.settings), len(defs))
	}
	for _, def := range defs {
		found := false
		for _, item := range catalog.settings {
			if item.def.key == def.key && item.def.group == def.group {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("setting %s/%s missing from launcher", def.group, def.key)
		}
	}
}

func TestProjectLauncherTerminalGolden(t *testing.T) {
	t.Parallel()
	d := started(t)
	d.Send(cmdKey('p'))
	typeText(d, "#main")
	d.Settle()
	flatest.AssertGoldenFrame(t, "testdata/launcher.golden", d.Frame())
}

func TestHighlightRuns(t *testing.T) {
	t.Parallel()
	st, hl := body, strong
	runs := highlightRuns("main.go", 9, []int{1, 9, 10, 14}, st, hl) // path "cmd/demo/main.go"
	var b strings.Builder
	for _, r := range runs {
		if r.Style.Bold {
			b.WriteString("[" + r.Text + "]")
		} else {
			b.WriteString(r.Text)
		}
	}
	if got := b.String(); got != "[ma]in.[g]o" {
		t.Fatalf("runs = %s", got)
	}
}

// A file told apart by its folder keeps its name's matched letters accented.
func TestQuickRowAccentsAMatchedNameUnderItsFolder(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	h := quickHit{quickCandidate: quickCandidate{label: "src/login/index.vue"}, name: "login/index.vue", pos: []int{10, 12, 14}}
	var name strings.Builder
	for _, r := range s.quickRow(0, h, false, false).Runs {
		if r.Text == "  " { // the folder's own part follows
			break
		}
		if r.Style.Bold {
			name.WriteString("[" + r.Text + "]")
		} else {
			name.WriteString(r.Text)
		}
	}
	if got := name.String(); got != "login/[i]n[d]e[x].vue" {
		t.Fatalf("the name's runs = %s", got)
	}
}

// Symbols follow the language chosen for a file, not its name: a .h file
// set to C++ outlines its class, in the index and in the open file.
func TestSymbolsFollowTheChosenLanguage(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"ui/widget.h": "class Widget {\npublic:\n  void draw();\n};\n"})
	d := launch(t, root)
	s := d.State()
	widget := func(query string) bool {
		d.Send(cmdKey('p'))
		typeText(d, query)
		d.Settle()
		defer d.Send(key(flatte.KeyEscape))
		return slices.ContainsFunc(s.quick.entries, func(e quickEntry) bool { return e.symbol.Name == "Widget" })
	}
	openAll(t, d, "ui/widget.h")
	if lang, _ := s.languageFor("ui/widget.h"); lang == "cpp" || widget("#Widget") || widget("@Widget") {
		t.Fatalf("a .h file reads as %q before any choice, and has the C++ class", lang)
	}
	d.Send(flatte.MenuEvent{ID: mLanguage})
	typeText(d, "C++")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().lang != "cpp" {
		t.Fatalf("language %q, want cpp", s.currentFile().lang)
	}
	if !widget("#Widget") {
		t.Fatalf("the index did not read widget.h as C++: %+v", s.projectSymbols.files)
	}
	if !widget("@Widget") {
		t.Fatal("the open file's symbols did not follow its language")
	}
}

// Every key that moves the launcher's cursor previews the symbol it lands
// on: PageDown and ⌘P as well as the arrows.
func TestQuickOpenSymbolPreviewFollowsEveryMove(t *testing.T) {
	t.Parallel()
	source := "package demo\n"
	for i := range 40 {
		source += fmt.Sprintf("func F%02d() {}\n", i)
	}
	root := restoreRoot(t, map[string]string{"demo.go": source})
	d := launch(t, root)
	openAll(t, d, "demo.go")
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "@")
	d.Settle()
	previewed := func(how string) {
		t.Helper()
		entry := s.quick.entries[s.quick.cursor]
		if got := s.currentFile().doc.Cursor().Line; got != entry.symbol.Line {
			t.Fatalf("%s: cursor on line %d, want %s's %d", how, got, entry.symbol.Name, entry.symbol.Line)
		}
	}
	d.Send(key(flatte.KeyPageDown))
	if s.quick.cursor == 0 {
		t.Fatal("PageDown did not move")
	}
	previewed("PageDown")
	d.Send(cmdKey('p'))
	previewed("⌘P")
	d.Send(key(flatte.KeyPageUp))
	previewed("PageUp")
}

// A launch from the app with no workspace to reopen shows the launcher
// before the first frame; it finds the files once the scan is in.
func TestLauncherShownAtLaunchListsTheScannedFiles(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"main.go": "package main\n", "notes.md": "# Notes\n"})
	s := testState(t, root, stateOff())
	s.openQuick()
	d := flatest.Start(App(s), 120)
	t.Cleanup(d.Close)
	d.Settle()
	if !d.State().quick.open {
		t.Fatal("the launcher is not open")
	}
	typeText(d, "notes")
	d.Settle()
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if f := d.State().currentFile(); f == nil || f.path != "notes.md" {
		t.Fatalf("the launcher did not open notes.md: %+v", f)
	}
}

// '#' finds an open file's definitions where its unsaved text has them, not
// where the disk does: the caret lands on the symbol.
func TestQuickOpenProjectSymbolsFollowUnsavedText(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{
		"main.go": "package main\n\nfunc First() {}\n\nfunc Later() {}\n",
	})
	d := launch(t, root)
	openAll(t, d, "main.go")
	s := d.State()
	f := s.currentFile()
	f.doc.SetCursor(buffer.Pos{Line: 2}, false)
	d.Send(key(flatte.KeyEnter))
	typeText(d, strings.Repeat("// note\n", 30))
	d.Settle()
	d.Send(cmdKey('p'))
	typeText(d, "#Later")
	d.Settle()
	if len(s.quick.entries) == 0 || s.quick.entries[0].symbol.Name != "Later" {
		t.Fatalf("#Later: %+v", s.quick.entries)
	}
	if got := s.quick.entries[0].symbol.Line; got != 35 {
		t.Fatalf("Later on line %d, want 35 (the buffer's, not the disk's 4)", got)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if c := s.currentFile().doc.Cursor(); c.Line != 35 || s.currentFile().doc.Text().Line(35) != "func Later() {}" {
		t.Fatalf("caret at %+v on %q", c, s.currentFile().doc.Text().Line(c.Line))
	}
}

// Until the first pass of the index lands, a change to the tree adds to
// what it reads; it does not start it over (a big repository would never
// get its index while folders are expanded).
func TestProjectSymbolIndexFirstPassIsNotRestarted(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.go": "package a\nfunc A() {}\n", "b.go": "package a\nfunc B() {}\n"})
	d := launch(t, root)
	s := d.State()
	fx := flatte.Effects[State]{} // the passes started are not run
	s.startProjectSymbolIndex(fx)
	index := &s.projectSymbols
	generation, pending := index.generation, maps.Clone(index.pending)
	if index.ready || len(pending) != 2 {
		t.Fatalf("the first pass: %+v", index)
	}
	s.syncProjectSymbolIndex(nil, fx)
	s.syncProjectSymbolIndex([]string{"a.go"}, fx)
	if index.generation != generation || index.pending["b.go"] != pending["b.go"] || index.pending["a.go"] == pending["a.go"] {
		t.Fatalf("restarted: generation %d (was %d), pending %v (was %v)", index.generation, generation, index.pending, pending)
	}
}

// A file's path too long for its row is cut in its middle: the folder that
// tells files of one name apart stays.
func TestQuickOpenKeepsTheFolderThatDiffers(t *testing.T) {
	t.Parallel()
	all := []string{"src/a/general/index.vue", "src/a/layout/index.vue", "src/login/modules/index.vue", "src/home/modules/index.vue", "main.go", "src/login/modules/other.vue"}
	for path, want := range map[string]string{
		all[0]: "/general",
		all[1]: "/layout",
		all[2]: "/login/modules",
		all[3]: "/home/modules",
		all[4]: "",
		all[5]: "/modules",
	} {
		dir := parentPath(path)
		if got := dir[len(dir)-keepDiffering(path, all):]; got != want {
			t.Errorf("%s keeps %q, want %q", path, got, want)
		}
	}
	long := "src/layouts/advanced/components/modules/theme-drawer/panels/sections/appearance/"
	root := restoreRoot(t, map[string]string{long + "general/index.vue": "x\n", long + "layout/index.vue": "x\n"})
	d := launch(t, root)
	d.Resize(80, 40)
	d.Send(cmdKey('p'))
	typeText(d, "index.vue")
	d.Settle()
	text := frameText(d.Frame())
	for _, want := range []string{"…/general", "…/layout"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q:\n%s", want, text)
		}
	}
}

// ⌘L takes a compiler's column: Go's counts bytes, a tab as one; others'
// count characters.
func TestCompilerColumn(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		lang, line string
		col, want  int
	}{
		{"go", "\t\treturn x", 3, 2}, {"go", "\té := x", 5, 4}, {"go", "\té := x", 3, 3}, {"typescript", "\té = x", 4, 4},
		{"go", "x", 9, 1}, {"go", "x", 1, 0}, {"go", "x", 0, 0},
	} {
		if got := compilerColumn(c.lang, c.line, c.col); got != c.want {
			t.Errorf("%s %q column %d is byte %d, want %d", c.lang, c.line, c.col, got, c.want)
		}
	}
	d := templating(t, "main.go", "package main\n\nfunc f() {\n\t\treturn\n}\n", 0)
	d.State().settings.cfg.Keymap.Preset = "intellij"
	d.State().resolveKeys()
	d.Send(cmdKey('l'))
	d.Settle()
	typeText(d, "4:3")
	d.Settle()
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got := d.State().currentFile().doc.Cursor(); got != (buffer.Pos{Line: 3, Col: 2}) {
		t.Errorf("4:3 is %v", got)
	}
}
