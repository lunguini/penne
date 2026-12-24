package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/agent"
)

// The Agents pane by keyboard: the arrows select a session and keep its row
// in view, Enter does what a press on it does, and Review Session opens the
// review of the selected one.
func TestAgentsPaneByKeyboard(t *testing.T) {
	t.Parallel()
	base := gitWorkspace(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}, map[string]string{"a.txt": "agent\n", "b.txt": "agent\n"})
	var events []agent.Event
	for i := range 12 {
		events = append(events, hookReport("UserPromptSubmit", fmt.Sprintf("s%02d", i), "", 100-i, "cwd", base, "prompt", fmt.Sprintf("task %02d", i)))
	}
	events = append(events, wroteFile("s11", base, filepath.Join(base, "b.txt"), 101))
	d := openWorkspace(t, base, 160, withReports(t, events...))
	s := d.State()
	d.Resize(160, 24)
	d.Settle()
	s.setTool(toolAgents, true)
	s.focus.Select(int(PaneSessions))
	d.Frame()
	here, elsewhere := s.listedSessions()
	rows := slices.Concat(here, elsewhere)
	if len(rows) != 12 {
		t.Fatalf("%d sessions", len(rows))
	}
	shown := func(sess *agent.Session) {
		t.Helper()
		if s.agents.selected != sess.ID {
			t.Fatalf("selected %q, want %q", s.agents.selected, sess.ID)
		}
		d.Frame()
		view, row := s.rects[idAgentsView], s.rects[agentPrefix+sess.ID]
		if row.H == 0 || row.Y < view.Y || row.Y+row.H > view.Y+view.H {
			t.Fatalf("%s at %+v, the view is %+v", sess.ID, row, view)
		}
	}
	for _, sess := range rows {
		d.Send(key(flatte.KeyDown))
		shown(sess)
	}
	d.Send(key(flatte.KeyDown)) // the last one stays
	shown(rows[11])
	d.Send(key(flatte.KeyHome))
	shown(rows[0])
	d.Send(key(flatte.KeyEnd))
	d.Send(key(flatte.KeyUp))
	shown(rows[10])
	d.Send(key(flatte.KeyEnter))
	if !strings.Contains(s.notice, "runs in a terminal outside Penne") { // as a press says
		t.Fatalf("Enter: %q", s.notice)
	}

	s.selectAgent("s00") // it changed nothing
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'r', Mod: flatte.ModAlt})
	d.Settle()
	if s.shownChanges() != nil || !strings.Contains(s.notice, "has changed no files") {
		t.Fatalf("a review of nothing: %q", s.notice)
	}
	s.selectAgent("s11")
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'r', Mod: flatte.ModAlt})
	d.Settle()
	cl := s.shownChanges()
	if cl == nil || cl.agent != "s11" || len(cl.rows) != 1 || cl.rows[0].Path != "b.txt" || s.focused() != PaneEditor {
		t.Fatalf("the review: %+v, focus %v", cl, s.focused())
	}
}

// With no session selected, Review Session opens the last one that is ready
// with changes; the launcher and the Agents menu have it.
func TestReviewSessionOpensTheLastReady(t *testing.T) {
	t.Parallel()
	base := gitWorkspace(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"}, map[string]string{"a.txt": "agent\n", "b.txt": "agent\n", "c.txt": "agent\n"})
	var events []agent.Event
	for i, name := range []string{"old", "new", "busy"} {
		events = append(events, hookReport("UserPromptSubmit", name, "", 10*i+1, "cwd", base, "prompt", "work "+name),
			wroteFile(name, base, filepath.Join(base, string(rune('a'+i))+".txt"), 10*i+2))
		if name != "busy" {
			events = append(events, hookReport("Stop", name, "", 10*i+3, "cwd", base))
		}
	}
	d := openWorkspace(t, base, 160, withReports(t, events...))
	s := d.State()
	d.Send(cmdKey('p'))
	d.Settle()
	typeText(d, "review session")
	d.Settle()
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if cl := s.shownChanges(); cl == nil || cl.agent != "new" {
		t.Fatalf("the launcher opened %+v (%q)", cl, s.notice)
	}
	found := false
	for _, m := range Menus(s) {
		for _, it := range m.Items {
			found = found || m.Title == "Agents" && it.ID == mReviewSession && !it.Disabled
		}
	}
	if !found {
		t.Fatal("not in the Agents menu")
	}
}
