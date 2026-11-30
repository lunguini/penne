package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/penne/internal/agent"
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
	if !strings.Contains(frameText(d.Frame()), "Search project") {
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
	if len(s.quick.hits) != 0 || !strings.Contains(frameText(d.Frame()), "No matching results") {
		t.Fatalf("no-match state: %v\n%s", quickPaths(s), frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEnter)) // nothing to open: stays open
	if !s.quick.open {
		t.Fatal("enter with no hits closed the finder")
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
	if !strings.Contains(frame, "Commands") || !strings.Contains(frame, "Files") || !strings.Contains(frame, s.chord(mToggleFiles)) {
		t.Fatalf("command result or active shortcut missing:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.quick.open || !s.hideTree {
		t.Fatalf("command did not run: launcher open=%v hideTree=%v", s.quick.open, s.hideTree)
	}
}

func TestQuickOpenCommandModeAndReservedSymbolPrefixes(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p', flatte.ModShift))
	d.Settle()
	if !s.quick.open || !strings.Contains(frameText(d.Frame()), "Commands") {
		t.Fatalf("⇧⌘P did not open command mode:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(cmdKey('p'))
	typeText(d, "@main")
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "Symbols coming later") || strings.Contains(frameText(d.Frame()), "No matching files") {
		t.Fatalf("symbol mode should show only its hint:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(cmdKey('p'))
	typeText(d, "#main")
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "Symbols coming later") || strings.Contains(frameText(d.Frame()), "No matching files") {
		t.Fatalf("type-symbol mode should show only its hint:\n%s", frameText(d.Frame()))
	}
}

func TestQuickOpenCommandPrefixShowsOnlyCommands(t *testing.T) {
	t.Parallel()
	d := started(t)
	d.Send(cmdKey('p'))
	typeText(d, ">New Terminal")
	d.Settle()
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "Commands") || !strings.Contains(frame, "New Terminal") || strings.Contains(frame, "Settings  ") {
		t.Fatalf("> prefix should narrow results to commands:\n%s", frame)
	}
}

func TestQuickOpenFindsASettingAndOpensItInSettings(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "Line numbers")
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "Line numbers") {
		t.Fatalf("setting not found:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEnter))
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
	if !strings.Contains(frameText(d.Frame()), "Actions") || !strings.Contains(frameText(d.Frame()), "Fix syntax coloring") {
		t.Fatalf("agent session action not found:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.quick.open || s.focused() != PaneSessions || s.hideSessions {
		t.Fatalf("agent session action did not open the session pane: open=%v focus=%v hidden=%v", s.quick.open, s.focused(), s.hideSessions)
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
	if !strings.Contains(frame, "Recent Commands") || !strings.Contains(frame, "Agents") {
		t.Fatalf("empty launcher should include recent commands:\n%s", frame)
	}
}

func TestQuickLauncherCatalogCoversRegistryAndSettings(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	catalog := s.quickCatalog()
	if len(catalog.commands) != len(commands) {
		t.Fatalf("catalog has %d commands, registry has %d", len(catalog.commands), len(commands))
	}
	for _, command := range commands {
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
	typeText(d, "terminal")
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
