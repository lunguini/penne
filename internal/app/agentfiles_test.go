package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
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

// icons is the icons a row draws, its chevron's too.
func icons(r layout.Row) []layout.IconName {
	var out []layout.IconName
	for _, c := range r.Children {
		if i, ok := c.(layout.Icon); ok && i.Name != layout.IconBlank {
			out = append(out, i.Name)
		}
		if lead, ok := c.(layout.Row); ok {
			out = append(out, icons(lead)...)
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
	if fill := cardRowOf(s.agentRow(s.agents.sessions["cl"], true)).Box.Fill; fill != layout.FillSelectionRaised && fill != layout.FillSelection {
		t.Fatalf("the selected card's fill %v: on the pane's card a window uses the raised selection", fill)
	}
	if fill := s.agentRow(s.agents.sessions["cl"], false).(layout.Col).Box.Fill; fill != layout.FillSelectionInactive && fill != layout.FillSelection {
		t.Fatalf("a terminal's selected card fill %v", fill)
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
		if !slices.ContainsFunc(s.quick.candidates(), func(c quickCandidate) bool { return c.label == want }) {
			t.Fatalf("go to file lacks %q", want)
		}
	}
	if i := slices.IndexFunc(s.quick.candidates(), func(c quickCandidate) bool { return c.label == root+": a.txt" }); s.quick.candidates()[i].path != "a.txt" {
		t.Fatalf("the workspace's file opens as %q", s.quick.candidates()[i].path)
	}
	s.selectTreeID(lib + "/x.txt")
	d.Send(key(flatte.KeyDown))
	if got := s.termStartDir(); got != lib {
		t.Fatalf("a new terminal starts in %q", got)
	}
}

// filesAgentSurface is Files with a second project added and an agent
// selected that changed files in both, one of them with another agent too.
func filesAgentSurface(t *testing.T) *State {
	t.Helper()
	base := realPath(t.TempDir())
	write := func(dir string, files ...string) {
		for _, f := range files {
			p := filepath.Join(dir, filepath.FromSlash(f))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	root, lib := filepath.Join(base, "penne"), filepath.Join(base, "flatte")
	write(root, "go.mod", "internal/app/tabs.go", "internal/app/view.go", "internal/agent/session.go", "README.md")
	write(lib, "go.mod", "flatui/kit/tabs.go", "flatui/layout/fit.go", "window/draw.go")
	s := testScannedState(t, root, "internal/app/tabs.go")
	tree, err := workspace.ScanContext(t.Context(), lib, 0)
	if err != nil {
		t.Fatal(err)
	}
	prefixPaths(tree.Root.Children, lib)
	s.folders = append(s.folders, &folder{path: lib, name: "flatte", entries: tree.Root, scanned: true})
	s.nameFolders()
	s.rebuildTree()
	for _, id := range []string{rootID, "internal", "internal/app", lib, lib + "/flatui", lib + "/flatui/kit"} {
		s.expand(id)
	}
	s.sections = map[string]sectionInfo{rootID: {branch: "main", changed: 2}, lib: {branch: "tabs-fill", changed: 1}}
	s.gitStates = map[string]vcs.FileState{"internal/app/tabs.go": vcs.FileModified, "internal/app": vcs.FileModified, "internal": vcs.FileModified,
		"internal/app/view.go": vcs.FileModified, rootID: vcs.FileModified,
		lib + "/flatui/kit/tabs.go": vcs.FileModified, lib + "/flatui/kit": vcs.FileModified, lib + "/flatui": vcs.FileModified, lib: vcs.FileModified}
	s.agents.checked, s.agents.installed, s.agents.sessions = true, true, agent.Sessions{}
	s.agents.sessions["cl"] = &agent.Session{ID: "cl", Root: root, Cwd: root, Goal: "fill the tab strip", Activity: "Editing tabs.go", State: agent.Working, Reported: true,
		Files:  []string{filepath.Join(root, "internal/app/tabs.go"), filepath.Join(lib, "flatui/kit/tabs.go")},
		Places: []agent.Place{{Top: root, Branch: "main", Files: 1}, {Top: lib, Branch: "tabs-fill", Files: 1}}}
	s.agents.sessions["cx"] = &agent.Session{ID: "cx", Agent: agent.Codex, Root: root, Cwd: root, Goal: "tidy the view", State: agent.Idle, Reported: true,
		Files:  []string{filepath.Join(root, "internal/app/view.go"), filepath.Join(root, "internal/app/tabs.go")},
		Places: []agent.Place{{Top: root, Branch: "main", Files: 2}}}
	s.selectAgent("cl")
	s.refreshTouches()
	return s
}

// The agent's mark costs a file's name no width: at three levels deep with
// a git letter, a marked name gets the room an unmarked one does (the
// window's proportional "tabs.go" fits it at the snapshot's tree width;
// these test metrics measure text as monospace). A narrowed tree's
// note names the agent in full, wrapping, with Show All beside it.
func TestAMarkedNameKeepsItsWidth(t *testing.T) {
	t.Parallel()
	s := filesAgentSurface(t)
	m := windowMetrics
	scene := func() layout.Scene {
		return layout.LayoutScene(View(s, flatte.RenderContext{Width: 120, Height: 40, Graphical: true}).Root, 120*m.Column, 40*m.Line, m)
	}
	rows := map[string][]layout.PointRect{}
	marks := map[float64]layout.IconName{}
	for _, op := range scene().Ops {
		switch op := op.(type) {
		case layout.TextOp:
			rows[op.Text] = append(rows[op.Text], op.Rect)
		case layout.IconOp:
			marks[op.Rect.Y] = op.Name
		}
	}
	marked, plain := rows["tabs.go"][0], rows["view.go"][0] // both in internal/app, both modified
	if marks[marked.Y] != layout.IconWarning || marks[plain.Y] == layout.IconWarning || marks[plain.Y] == agentMarks[agent.Claude].icon {
		t.Fatalf("marks: tabs.go %d, view.go %d", marks[marked.Y], marks[plain.Y])
	}
	if marked.W != plain.W || marked.X != plain.X {
		t.Fatalf("the marked name's room %+v, the unmarked one's %+v", marked, plain)
	}
	s.agents.sessions["cl"].Goal = "fill the tab strip of every pane in the window"
	s.setNarrow(true)
	sc := scene()
	var note layout.TextOp
	for _, op := range sc.Ops {
		if op, ok := op.(layout.TextOp); ok && strings.HasPrefix(op.Text, "Changed by") {
			note = op
		}
	}
	all, pane := sc.Rects[idTreeShowAll], sc.Rects[idTreePane]
	if !note.Wrap || note.Truncate || !strings.Contains(note.Text, "every pane in the window”") || note.Rect.H < 2*m.Line {
		t.Fatalf("the note %+v", note)
	}
	if all.W == 0 || all.Y < note.Rect.Y+note.Rect.H || all.X+all.W > pane.X+pane.W {
		t.Fatalf("Show All at %+v, the note at %+v, the pane %+v", all, note.Rect, pane)
	}
}

// cardRowOf is a kit.CardRow's row inside its card insets: the node
// with the row's fill and tooltip, its content between two side insets.
func cardRowOf(n layout.Node) layout.Row {
	return n.(layout.Col).Children[1].(layout.Row).Children[1].(layout.Row)
}

// cardRowContent is a kit.CardRow's children, between its side insets.
func cardRowContent(n layout.Node) []layout.Node {
	return cardRowOf(n).Children[1].(layout.Col).Children
}
