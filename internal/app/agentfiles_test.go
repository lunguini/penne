package app

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
)

// twoProjects is a repository opened with another added to Files, each
// with a change on disk, and two agents' reports: claude changed a file in
// each, codex one in the added folder (the same as claude's there).
func twoProjects(t *testing.T) (*flatest.Driver[State], string, string) {
	t.Helper()
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n", "sub/b.txt": "b\n"}, map[string]string{"sub/b.txt": "B\n"})
	lib := realPath(gitWorkspace(t, map[string]string{"x.txt": "x\n", "y.txt": "y\n"}, map[string]string{"y.txt": "Y\n"}))
	edit := func(k agent.Kind, session, file string, sec int) agent.Event {
		e := hookReport("PostToolUse", session, "", sec, "tool_name", "Edit")
		e.Payload["cwd"] = root
		e.Payload["tool_input"] = map[string]any{"file_path": file}
		e.Agent = k
		return e
	}
	prompt := func(k agent.Kind, session, text string, sec int) agent.Event {
		e := hookReport("UserPromptSubmit", session, "", sec, "prompt", text)
		e.Payload["cwd"] = root
		e.Agent = k
		return e
	}
	reports := withReports(t,
		prompt(agent.Claude, "cl", "port the lexer to the library", 1),
		edit(agent.Claude, "cl", filepath.Join(root, "a.txt"), 2),
		edit(agent.Claude, "cl", filepath.Join(lib, "x.txt"), 3),
		prompt(agent.Codex, "cx", "tidy the library's docs", 4),
		edit(agent.Codex, "cx", filepath.Join(lib, "x.txt"), 5),
	)
	d := launch(t, root, stateAt(withState(t)), reports)
	d.Resize(200, 40)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mAddFolder})
	d.Answer(flatte.DialogResult{Paths: []string{lib}})
	d.Settle()
	d.Advance(gitStatusEvery) // the sections' branches and changes are read
	d.Settle()
	s.expand(rootID)
	s.expand(lib)
	s.expand("sub")
	s.rebuildTree()
	d.Settle()
	return d, root, lib
}

// rowNode is tree row id as drawn.
func rowNode(t *testing.T, s *State, id string) layout.Row {
	t.Helper()
	for _, row := range s.tree.VisibleRows() {
		if row.ID == id {
			n, _ := s.treeRowNode(row, treeRowPrefix, "", true, false).(layout.Row)
			return n
		}
	}
	t.Fatalf("no row %q among %v", id, rowIDs(s))
	return layout.Row{}
}

// icons is the icons a row draws after its title.
func icons(r layout.Row) []layout.IconName {
	var out []layout.IconName
	for _, c := range r.Children[1:] {
		if i, ok := c.(layout.Icon); ok && i.Name != layout.IconBlank {
			out = append(out, i.Name)
		}
	}
	return out
}

// Selecting an agent's card marks, in Files, the files it changed in each
// folder (with its agent's mark) and those another agent changed too; its
// card names the folders of Files its changes are in.
func TestSelectedAgentMarksItsFilesAcrossFolders(t *testing.T) {
	t.Parallel()
	d, _, lib := twoProjects(t)
	s := d.State()
	if s.agents.selected != "" || slices.Contains(icons(rowNode(t, s, "a.txt")), agentMarks[agent.Claude].icon) {
		t.Fatal("files are marked with no agent selected")
	}
	clickText(t, d, "port the lexer to the library", 140, 200, flatte.MouseLeft, 1)
	if s.agents.selected != "cl" {
		t.Fatalf("selected %q", s.agents.selected)
	}
	if fill := s.agentRow(s.agents.sessions["cl"], true).(layout.Col).Box.Fill; fill != layout.FillSelectionInactive && fill != layout.FillSelection {
		t.Fatalf("the selected card's fill %v", fill)
	}
	mark := agentMarks[agent.Claude].icon
	if got := icons(rowNode(t, s, "a.txt")); !slices.Contains(got, mark) || slices.Contains(got, layout.IconWarning) {
		t.Errorf("a.txt marks %v", got)
	}
	if got := icons(rowNode(t, s, lib+"/x.txt")); !slices.Contains(got, layout.IconWarning) {
		t.Errorf("x.txt, changed by both: marks %v", got)
	}
	if got := icons(rowNode(t, s, lib+"/y.txt")); slices.Contains(got, mark) || slices.Contains(got, layout.IconWarning) {
		t.Errorf("y.txt, changed by neither: marks %v", got)
	}
	if got := icons(rowNode(t, s, lib)); slices.Contains(got, mark) {
		t.Errorf("an open folder repeats its rows' mark: %v", got)
	}
	s.tree.Toggle(lib) // folded, it carries the mark
	if got := icons(rowNode(t, s, lib)); !slices.Contains(got, mark) {
		t.Errorf("the folded folder holding its file is not marked: %v", got)
	}
	s.tree.Toggle(lib)
	// Its card names each folder of Files its changes are in.
	text := frameText(d.Frame())
	for _, want := range []string{filepath.Base(s.rootAbs()) + " · main", filepath.Base(lib) + " · main"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the card lacks %q:\n%s", want, text)
		}
	}
	// Another card takes the selection; Escape in Agents clears it.
	clickText(t, d, "tidy the library's docs", 140, 200, flatte.MouseLeft, 1)
	if s.agents.selected != "cx" || slices.Contains(icons(rowNode(t, s, "a.txt")), mark) {
		t.Fatalf("selected %q", s.agents.selected)
	}
	s.focus.Select(int(PaneSessions))
	d.Send(key(flatte.KeyEscape))
	if s.agents.selected != "" {
		t.Fatal("Escape kept the selection")
	}
}

// With an agent selected, Files can show only its files, and Changed Files
// lists only its changes; showing all again brings the rest back.
func TestFilesNarrowToTheSelectedAgent(t *testing.T) {
	t.Parallel()
	d, root, lib := twoProjects(t)
	s := d.State()
	if s.rects[idTreeNarrow].W != 0 {
		t.Fatal("a narrowing action with no agent selected")
	}
	clickText(t, d, "port the lexer to the library", 140, 200, flatte.MouseLeft, 1)
	d.Frame()
	r := s.rects[idTreeNarrow]
	if r.W == 0 {
		t.Fatal("no narrowing action for the selected agent")
	}
	clickXY(d, r.X, r.Y)
	if !s.agents.narrow {
		t.Fatal("not narrowed")
	}
	for _, id := range []string{"a.txt", lib + "/x.txt"} {
		if !hasRow(s, id) {
			t.Errorf("narrowed, %s is gone: %v", id, rowIDs(s))
		}
	}
	for _, id := range []string{"sub/b.txt", "sub", lib + "/y.txt"} {
		if hasRow(s, id) {
			t.Errorf("narrowed, %s shows: %v", id, rowIDs(s))
		}
	}
	d.Send(flatte.MenuEvent{ID: mChangedFiles})
	d.Settle()
	if cl := s.shownChanges(); cl == nil || cl.session != "cl" {
		t.Fatalf("changed files are not the agent's: %+v", cl)
	}
	d.Frame()
	r = s.rects[idTreeNarrow]
	clickXY(d, r.X, r.Y)
	if s.agents.narrow || !hasRow(s, lib+"/y.txt") || !hasRow(s, "sub") {
		t.Fatalf("shown all again: narrow %v, rows %v", s.agents.narrow, rowIDs(s))
	}
	_ = root
}

// Each folder's section names its branch and how many of its files changed.
func TestSectionsNameTheirBranchAndChanges(t *testing.T) {
	t.Parallel()
	d, _, lib := twoProjects(t)
	s := d.State()
	for _, id := range []string{rootID, lib} {
		row := rowNode(t, s, id)
		var texts []string
		for _, c := range row.Children {
			if l, ok := c.(layout.Label); ok {
				texts = append(texts, l.Text)
			}
		}
		if !slices.Contains(texts, "main") || !slices.Contains(texts, "1") {
			t.Errorf("section %s: %v", id, texts)
		}
	}
}

// With several folders in Files, Go to File names every result's folder,
// the workspace's own included; a new terminal starts in the project
// selected in Files.
func TestEveryRootIsNamedInGoToFile(t *testing.T) {
	t.Parallel()
	d, _, lib := twoProjects(t)
	s := d.State()
	s.openQuick()
	root := filepath.Base(s.rootAbs())
	for _, want := range []string{root + ": a.txt", filepath.Base(lib) + ": x.txt"} {
		if !slices.ContainsFunc(s.quick.candidates, func(c quickCandidate) bool { return c.label == want }) {
			t.Fatalf("go to file lacks %q", want)
		}
	}
	if i := slices.IndexFunc(s.quick.candidates, func(c quickCandidate) bool { return c.label == root+": a.txt" }); s.quick.candidates[i].path != "a.txt" {
		t.Fatalf("the workspace's file opens as %q", s.quick.candidates[i].path)
	}
	s.selectTreeID(lib + "/x.txt")
	d.Send(key(flatte.KeyDown))
	if got := s.termStartDir(); got != lib {
		t.Fatalf("a new terminal starts in %q", got)
	}
}
