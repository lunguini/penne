package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/penne/internal/buffer"
)

// quickGroups is the launcher's sections in order.
func quickGroups(s *State) []string {
	var groups []string
	for _, e := range s.quick.entries {
		if len(groups) == 0 || groups[len(groups)-1] != e.group {
			groups = append(groups, e.group)
		}
	}
	return groups
}

func TestLauncherEmptyStateListsOpenTabsRecentFilesAndPrefixes(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	openAll(t, d, "long.txt")
	d.Send(cmdKey('p'))
	d.Settle()
	frame := frameText(d.Frame())
	if groups := quickGroups(s); len(groups) < 3 || groups[0] != "Open tabs" || groups[len(groups)-1] != "More files" {
		t.Fatalf("empty launcher sections = %v", groups)
	}
	for _, want := range []string{"OPEN TABS", "long.txt", "README.md", ">  commands", "@  symbols in file", "#  all symbols", ":42  go to line", "calculate"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("empty launcher has no %q:\n%s", want, frame)
		}
	}
	// Enter still goes back to the previous file.
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().path != "README.md" {
		t.Fatalf("Enter on the empty launcher opened %q", s.currentFile().path)
	}
}

func TestLauncherBlendsSectionsAndTabCyclesThem(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "terminal")
	d.Settle()
	groups := quickGroups(s)
	if !slices.Contains(groups, "Commands") || !slices.Contains(groups, "Settings") {
		t.Fatalf("\"terminal\" sections = %v", groups)
	}
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "⇥ next section") {
		t.Fatalf("no section hint:\n%s", frame)
	}
	// A command shows its chord at the row's end.
	if !strings.Contains(frame, "New Terminal") || !strings.Contains(frame, s.chord(mNewTerm)+" │") {
		t.Fatalf("command row without its chord %q:\n%s", s.chord(mNewTerm), frame)
	}
	starts := []int{}
	for i, e := range s.quick.entries {
		if i == 0 || e.group != s.quick.entries[i-1].group {
			starts = append(starts, i)
		}
	}
	for _, want := range append(starts[1:], starts[0]) {
		d.Send(key(flatte.KeyTab))
		if s.quick.cursor != want {
			t.Fatalf("Tab: cursor %d, want section start %d of %v", s.quick.cursor, want, starts)
		}
	}
	d.Send(key(flatte.KeyDown))
	d.Send(flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModShift})
	if s.quick.cursor != starts[len(starts)-1] {
		t.Fatalf("Shift-Tab from the first section: cursor %d, want %d", s.quick.cursor, starts[len(starts)-1])
	}
	if !s.quick.open || s.quick.query.Value != "terminal" {
		t.Fatal("Tab left the launcher or typed into it")
	}
}

func TestLauncherGoesToLineAndColumn(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, ":abc")
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "like :42 or :42:7") {
		t.Fatalf("bad line number not explained:\n%s", frameText(d.Frame()))
	}
	for range 3 {
		d.Send(key(flatte.KeyBackspace))
	}
	typeText(d, "5:3")
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "Go to line 5, column 3  long.txt") {
		t.Fatalf("no line row:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.quick.open || s.focused() != PaneEditor || s.currentFile().doc.Cursor() != (buffer.Pos{Line: 4, Col: 2}) {
		t.Fatalf("go to line: open=%v focus=%v cursor=%v", s.quick.open, s.focused(), s.currentFile().doc.Cursor())
	}
	// Past the end it goes to the last line.
	d.Send(cmdKey('p'))
	typeText(d, ":99999")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got := s.currentFile().doc.Cursor().Line; got != s.currentFile().doc.Lines()-1 {
		t.Fatalf("line past the end: cursor line %d of %d", got, s.currentFile().doc.Lines())
	}
}

func TestLauncherLineNeedsAFile(t *testing.T) {
	t.Parallel()
	d := started(t)
	d.Send(cmdKey('p'))
	typeText(d, ":3")
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "Open a file to go to a line") {
		t.Fatalf("no file, no explanation:\n%s", frameText(d.Frame()))
	}
}

func TestLauncherCalculatesAndCopiesTheResult(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "6*7")
	d.Settle()
	frame := frameText(d.Frame())
	if len(s.quick.entries) == 0 || s.quick.entries[0].kind != quickEntryCalc || !strings.Contains(frame, "= 42  6*7") || !strings.Contains(frame, "↩ copy result") {
		t.Fatalf("no result row first:\n%s", frame)
	}
	// A click on the row copies it, as Enter does.
	x, y := textAt(t, d, "= 42")
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if s.quick.open || s.notice != "Copied 42" {
		t.Fatalf("result click: open=%v notice=%q", s.quick.open, s.notice)
	}
}

func TestLauncherGoesToAHiddenTerminal(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	shown, hidden := fakeTerminal(t), fakeTerminal(t)
	shown.id, hidden.id, hidden.label = 1, 2, "server logs"
	addFakeTerminal(s, shown)
	addFakeTerminal(s, hidden)
	s.terms.open = true
	s.hideTab(hidden)
	s.focus.Select(int(PaneEditor))
	d.Settle()
	d.Send(cmdKey('p'))
	typeText(d, "server logs")
	d.Settle()
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "TERMINALS") || !strings.Contains(frame, "server logs  Terminal · hidden") {
		t.Fatalf("hidden terminal not listed:\n%s", frame)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.quick.open || s.terminalHidden(hidden) || s.terms.current() != hidden || s.focused() != PaneTerminal {
		t.Fatalf("terminal not shown: open=%v hidden=%v focus=%v", s.quick.open, s.terminalHidden(hidden), s.focused())
	}
	if s.launched[0] != "terminal:2" {
		t.Fatalf("launched = %v", s.launched)
	}
}

func TestLauncherSwitchesBranch(t *testing.T) {
	t.Parallel()
	root := branchWorkspace(t)
	d := openWorkspace(t, root, 140)
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "feature")
	d.Settle()
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "BRANCHES") || !strings.Contains(frame, "feature  Switch branch") {
		t.Fatalf("branch not listed:\n%s", frame)
	}
	for s.quick.entries[s.quick.cursor].kind != quickEntryBranch {
		d.Send(key(flatte.KeyTab))
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.branches.info.Branch != "feature" || appBranchGit(t, root, "symbolic-ref", "--short", "HEAD") != "feature" {
		t.Fatalf("branch after Enter = %q", s.branches.info.Branch)
	}
}

func TestLauncherBlendsProjectSymbols(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "main")
	d.Settle()
	if !slices.Contains(quickGroups(s), "Symbols") || !slices.Contains(quickGroups(s), "Files") {
		t.Fatalf("\"main\" sections = %v", quickGroups(s))
	}
	i := slices.IndexFunc(s.quick.entries, func(e quickEntry) bool { return e.kind == quickEntrySymbol })
	sym := s.quick.entries[i].symbol
	s.moveQuick(i - s.quick.cursor)
	if !strings.Contains(frameText(d.Frame()), "↩ go to definition") {
		t.Fatalf("no symbol hint:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got := s.currentFile().doc.Cursor(); s.currentFile().path != "cmd/demo/main.go" || got.Line != sym.Line {
		t.Fatalf("symbol Enter: file %q cursor %v, want line %d", s.currentFile().path, got, sym.Line)
	}
}

func TestLauncherRanksWhatWasUsedHigher(t *testing.T) {
	t.Parallel()
	catalog := quickCatalog{commands: []quickCommand{
		{id: "a", label: "Toggle Alpha", text: "Toggle Alpha"},
		{id: "b", label: "Toggle Gamma", text: "Toggle Gamma"},
	}}
	if got := rankQuickEntries(nil, catalog, "toggle", false).entries; got[0].commandID != "a" {
		t.Fatalf("without history: %v first", got[0].commandID)
	}
	catalog.launched = []string{quickCommandKey("b"), quickCommandKey("b")}
	if got := rankQuickEntries(nil, catalog, "toggle", false).entries; got[0].commandID != "b" {
		t.Fatalf("with history: %v first", got[0].commandID)
	}
	// The empty launcher lists them, each once.
	got := rankQuickEntries(nil, catalog, "", false).entries
	if len(got) != 1 || got[0].commandID != "b" || got[0].group != "Recently used" {
		t.Fatalf("empty launcher recent = %+v", got)
	}
}

func TestLauncherHistoryIsKeptWithTheWorkspace(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	s.menu(mToggleAgents, flatte.Effects[State]{})
	if w := s.snapshot(); len(w.Launched) == 0 || w.Launched[0] != quickCommandKey(mToggleAgents) {
		t.Fatalf("snapshot launched = %v", w.Launched)
	}
	for range launchedLimit + 5 {
		s.rememberLaunched("x")
	}
	if len(s.launched) != launchedLimit {
		t.Fatalf("history grew to %d", len(s.launched))
	}
}

// The selection starts on the first row shown, and sections stand in the
// order of their best match, so the highlight and ↑/↓ agree with the rank.
func TestLauncherBlendedQueryPicksTheFirstShownRow(t *testing.T) {
	t.Parallel()
	d := started(t)
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "ter")
	d.Settle()
	if len(quickGroups(s)) < 2 || s.quick.cursor != 0 || s.quick.top != 0 {
		t.Fatalf("sections %v, cursor %d, top %d", quickGroups(s), s.quick.cursor, s.quick.top)
	}
	best := map[string]int{}
	var order []string
	for _, e := range s.quick.entries {
		if _, ok := best[e.group]; !ok {
			best[e.group] = e.score
			order = append(order, e.group)
		}
		if e.score > best[e.group] {
			t.Fatalf("%q: a row outranks its section's first", e.group)
		}
	}
	for i := 1; i < len(order); i++ {
		if best[order[i]] > best[order[i-1]] {
			t.Fatalf("section %q (best %d) after %q (best %d)", order[i], best[order[i]], order[i-1], best[order[i-1]])
		}
	}
	// The first row under the first caption is the selected one.
	lines := strings.Split(frameText(d.Frame()), "\n")
	caption := strings.ToUpper(s.quick.entries[0].group)
	for i, l := range lines {
		if strings.Contains(l, caption) {
			if !strings.Contains(lines[i+1], s.quick.entries[0].label) {
				t.Fatalf("first row under %s is %q, want %q", caption, lines[i+1], s.quick.entries[0].label)
			}
			d.Send(key(flatte.KeyDown))
			if s.quick.cursor != 1 || !strings.Contains(strings.Split(frameText(d.Frame()), "\n")[i+2], s.quick.entries[1].label) {
				t.Fatalf("↓ did not move to the second shown row")
			}
			return
		}
	}
	t.Fatalf("no %s caption:\n%s", caption, frameText(d.Frame()))
}
