package app

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/term"
)

// agentInTerminal is a live session of kind running in a process-less
// terminal whose input goes to the returned queue.
func agentInTerminal(t *testing.T, d *flatest.Driver[State], id string, kind agent.Kind) (*terminal, *term.Queue) {
	t.Helper()
	tm, q := withTerminal(t, d)
	s := d.State()
	tm.id = len(s.terms.list) + 100
	s.agents.sessions[id] = &agent.Session{ID: id, Agent: kind, State: agent.Working, Terminal: strconv.Itoa(tm.id), Cwd: s.rootAbs(), Goal: "Fix " + id}
	return tm, q
}

// sendItem chooses the session's item under Send to Agent in target's
// context menu.
func sendItem(t *testing.T, d *flatest.Driver[State], target, session string) {
	t.Helper()
	for _, it := range ContextMenu(d.State(), target) {
		if it.Label != "Send to Agent" {
			continue
		}
		for _, sub := range it.Items {
			if sub.Label == session {
				d.Send(flatte.MenuEvent{ID: sub.ID, Target: target})
				return
			}
		}
		t.Fatalf("no %q under Send to Agent: %+v", session, it.Items)
	}
	t.Fatalf("no Send to Agent on %q: %v", target, labels(d.State(), target))
}

// The shortcut sends the editor's selected lines to Claude Code as a file
// mention, without Enter, and the selection's lines are whole lines.
func TestSendSelectionToClaude(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	_, q := agentInTerminal(t, d, "c1", agent.Claude)
	s := d.State()
	f := s.currentFile()
	f.doc.SetCursor(buffer.Pos{Line: 4}, false)
	f.doc.SetCursor(buffer.Pos{Line: 6}, true) // the start of a line ends the lines before it
	d.Send(flatte.MenuEvent{ID: mSendToAgent})
	if got := readQueue(q, " "); got != "@cmd/demo/main.go#L5-6 " {
		t.Fatalf("typed %q", got)
	}
	if s.agents.sentTo != "c1" || s.focused() != PaneTerminal {
		t.Fatalf("sentTo %q, focus %v", s.agents.sentTo, s.focused())
	}
}

// A file from Files goes to a hidden session's terminal, which comes back
// to show it; a folder is sent as one.
func TestSendFromFilesShowsHiddenTerminal(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	tm, q := agentInTerminal(t, d, "c1", agent.Claude)
	s := d.State()
	s.hideTab(tm)
	if !s.terminalHidden(tm) {
		t.Fatal("terminal not hidden")
	}
	sendItem(t, d, treeRowPrefix+"README.md", "Fix c1")
	if got := readQueue(q, " "); got != "@README.md " {
		t.Fatalf("typed %q", got)
	}
	if s.terminalHidden(tm) {
		t.Fatal("the session's terminal stayed hidden")
	}
	sendItem(t, d, treeRowPrefix+"docs", "Fix c1")
	if got := readQueue(q, " "); got != "@docs/ " {
		t.Fatalf("typed %q", got)
	}
}

// Another agent gets path:lines and, when its program takes bracketed
// pastes, the selected code in a fence.
func TestSendSelectionToCodexFenced(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	tm, q := agentInTerminal(t, d, "x1", agent.Codex)
	tm.feed([]byte("\x1b[?2004h"))
	f := d.State().currentFile()
	f.doc.SetCursor(buffer.Pos{Line: 5, Col: 1}, false)
	f.doc.SetCursor(buffer.Pos{Line: 5, Col: 29}, true)
	sendItem(t, d, paneTarget(d.State(), 0, idEditorBody), "Fix x1")
	want := "\x1b[200~cmd/demo/main.go:6\n```go\nfmt.Println(\"hello, penne\")\n```\n\x1b[201~"
	if got := readQueue(q, "\x1b[201~"); got != want {
		t.Fatalf("typed %q\nwant  %q", got, want)
	}
}

// A problem is sent as its place and message.
func TestSendProblem(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	_, q := agentInTerminal(t, d, "c1", agent.Claude)
	s := d.State()
	s.problems.found("docs/notes.md", "", []lsp.Diagnostic{{Range: lsp.Range{Start: lsp.Position{Line: 0}}, Severity: lsp.SeverityError, Message: "too short"}})
	s.problems.gen++
	d.Settle()
	rows := s.problemRows()
	i := slices.IndexFunc(rows, func(r problemRow) bool { return !r.file && r.path == "docs/notes.md" })
	if i < 0 {
		t.Fatalf("no problem row: %+v", rows)
	}
	sendItem(t, d, problemsRowPrefix+strconv.Itoa(i), "Fix c1")
	if got := readQueue(q, " "); got != "@docs/notes.md#L1: too short " {
		t.Fatalf("typed %q", got)
	}
}

// A session asking for permission gets nothing: a key there answers it.
func TestSendWaitsForPermission(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	_, q := agentInTerminal(t, d, "c1", agent.Claude)
	s := d.State()
	s.agents.sessions["c1"].State = agent.NeedsPermission
	s.focus.Select(int(PaneEditor))
	d.Send(flatte.MenuEvent{ID: mSendToAgent})
	if !strings.Contains(s.notice, "asks for a permission") {
		t.Fatalf("notice %q", s.notice)
	}
	q.Close()
	if b, ok := q.Pop(); ok {
		t.Fatalf("typed %q", b)
	}
}

// Nor does one with a question or a plan open, which may read as working;
// an empty prompt takes it.
func TestSendWaitsForADialog(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	_, q := agentInTerminal(t, d, "c1", agent.Claude)
	s := d.State()
	report := func(name string, kv ...string) {
		s.agentReport(hookReport(name, "c1", "", 1, kv...), flatte.Effects[State]{})
		s.focus.Select(int(PaneEditor))
	}
	report("PreToolUse", "tool_name", "AskUserQuestion")
	if s.agents.sessions["c1"].State != agent.Working {
		t.Fatal("the test is not of a question that reads as working")
	}
	d.Send(flatte.MenuEvent{ID: mSendToAgent})
	if !strings.Contains(s.notice, "asks you a question") {
		t.Fatalf("notice %q", s.notice)
	}
	s.send = sendSheet{to: "c1", madeTo: "c1"}
	if status, can := s.sendStatus(); can || status != "It asks you a question, and typing now would answer that." {
		t.Fatalf("%q, %v", status, can)
	}
	if !slices.Contains(s.sendStops(), idSendTerminal) {
		t.Fatal("no way to the question")
	}
	report("PostToolUse", "tool_name", "AskUserQuestion")
	s.agents.sessions["c1"].State = agent.NeedsInput
	if status, can := s.sendStatus(); !can || status != "" {
		t.Fatalf("an empty prompt: %q, %v", status, can)
	}
	d.Send(flatte.MenuEvent{ID: mSendToAgent})
	if got := readQueue(q, " "); !strings.HasPrefix(got, "@") || !strings.HasSuffix(got, "README.md#L1 ") {
		t.Fatalf("typed %q", got)
	}
}

// From the code's context menu, the line under the right-click is sent
// (the caret moves there, as for the menu's other text commands).
func TestSendLineUnderRightClick(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	_, q := agentInTerminal(t, d, "c1", agent.Claude)
	s := d.State()
	s.activatePane(0)
	s.focus.Select(int(PaneEditor))
	d.Frame()
	x, y, ok := s.paneView(s.pane).cellOf(buffer.Pos{Line: 2, Col: 3})
	if !ok {
		t.Fatal("line 3 is not visible")
	}
	body := s.editorBody
	var id string
	for _, it := range ContextMenu(s, idEditorBody) {
		if it.Label == "Send to Agent" && len(it.Items) == 1 {
			id = it.Items[0].ID
		}
	}
	if id == "" {
		t.Fatalf("no Send to Agent ▸ session: %v", labels(s, idEditorBody))
	}
	d.Send(flatte.MenuEvent{ID: id, Target: idEditorBody, Press: flatte.MouseEvent{X: body.X + x, Y: body.Y + y, Target: idEditorBody, TargetRect: body, Button: flatte.MouseRight, Action: flatte.MousePress}})
	if got := readQueue(q, " "); got != "@cmd/demo/main.go#L3 " {
		t.Fatalf("typed %q", got)
	}
}

// A reference typed into an agent's input never contains a line break
// outside a bracketed snippet: a typed newline is Enter and would submit
// the prompt.
func TestSendNeverTypesEnter(t *testing.T) {
	for _, kind := range []agent.Kind{agent.Claude, agent.Codex} {
		r := agentRef{path: "/p/a\nb.go", from: 3, to: 4, note: "first line\r\nsecond\tline\n", sep: ": "}
		got := r.text(kind, "/p", false)
		if strings.ContainsAny(got, "\r\n") {
			t.Fatalf("%v: typed %q, which holds a line break", kind, got)
		}
		if !strings.Contains(got, "first line second line") {
			t.Fatalf("%v: note not kept on one line: %q", kind, got)
		}
	}
}
