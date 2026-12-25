package app

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/term"
)

// sideTools are the tools with a pane of their own, by the command whose
// chord calls them.
var sideTools = map[string]struct {
	cmd  string
	pane Pane
}{
	toolFiles:    {mToggleFiles, PaneTree},
	toolAgents:   {mToggleAgents, PaneSessions},
	toolSearch:   {mSearchPane, PaneSearch},
	toolProblems: {mToggleProblems, PaneProblems},
	toolCommit:   {mCommit, PaneCommit},
	toolOutline:  {mToggleOutline, PaneOutline},
	"log":        {mGitLog, PaneGitLog},
}

func withFile(t *testing.T) *flatest.Driver[State] {
	t.Helper()
	d := openWorkspace(t, gitWorkspace(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}, nil), 160)
	d.Resize(160, 45)
	openAll(t, d, "a.txt")
	return d
}

// A tool's command shows it with the keyboard, takes the keyboard to it
// when it shows without, and hides it when it has it, going back to where
// the keyboard was.
func TestToolCommandSummonsThenHides(t *testing.T) {
	t.Parallel()
	for _, tl := range toolTable() {
		if want, ok := sideTools[tl.id]; tl.id != "terminal" && (!ok || want.cmd != tl.cmd) {
			t.Errorf("tool %s is not in this test's table", tl.id)
		}
	}
	for id, tool := range sideTools {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			d := withFile(t)
			s := d.State()
			run := func() { d.Send(flatte.MenuEvent{ID: tool.cmd}); d.Settle(); d.Frame() }
			tl, _ := s.toolFor(id)
			if tl.isOpen(s) { // showing, the keyboard in the editor
				run()
				if !tl.isOpen(s) || s.focused() != tool.pane {
					t.Fatalf("showing: open %v, focus %v", tl.isOpen(s), s.focused())
				}
			} else {
				run()
			}
			if !tl.isOpen(s) || s.focused() != tool.pane {
				t.Fatalf("called: open %v, focus %v", tl.isOpen(s), s.focused())
			}
			run()
			if tl.isOpen(s) || s.focused() != PaneEditor {
				t.Fatalf("called with the keyboard: open %v, focus %v", tl.isOpen(s), s.focused())
			}
			run()
			if !tl.isOpen(s) || s.focused() != tool.pane {
				t.Fatalf("called again: open %v, focus %v", tl.isOpen(s), s.focused())
			}
			s.toggleTool(id, flatte.Effects[State]{}) // its rail button
			if tl.isOpen(s) {
				t.Fatal("the rail button did not hide it")
			}
		})
	}
}

func TestTerminalCommandSummonsThenHides(t *testing.T) {
	t.Parallel()
	d := withFile(t)
	s := d.State()
	_, q := withTerminal(t, d)
	d.Send(flatte.MenuEvent{ID: mToggleFiles}) // from the terminal to Files
	d.Settle()
	chord := flatte.KeyEvent{Key: flatte.KeyF12, Mod: flatte.ModAlt}
	d.Send(chord)
	d.Settle()
	if !s.terms.open || s.focused() != PaneTerminal {
		t.Fatalf("showing: open %v, focus %v", s.terms.open, s.focused())
	}
	d.Send(chord)
	d.Settle()
	if s.terms.open || s.focused() != PaneTree {
		t.Fatalf("with the keyboard: open %v, focus %v", s.terms.open, s.focused())
	}
	d.Send(chord)
	d.Settle()
	if !s.terms.open || s.focused() != PaneTerminal {
		t.Fatalf("hidden: open %v, focus %v", s.terms.open, s.focused())
	}
	if got := queued(q); got != "" {
		t.Fatalf("the program got %q", got)
	}
}

// queued is what waits in q for the program to read.
func queued(q *term.Queue) string {
	q.Close()
	var out []byte
	for {
		p, ok := q.Pop()
		if !ok {
			return string(out)
		}
		out = append(out, p...)
	}
}

func TestEscapeInAWindow(t *testing.T) {
	t.Parallel()
	d := withFile(t)
	s := d.State()
	esc := func() { inWindow(d); d.Send(key(flatte.KeyEscape)) } // the test's own frames have no line height
	esc()
	esc()
	if s.focused() != PaneEditor {
		t.Fatalf("Escape left the editor for %v", s.focused())
	}
	s.currentFile().doc.SelectAll()
	esc()
	if hasSelection(s.currentFile().doc) || s.focused() != PaneEditor {
		t.Fatal("Escape no longer drops the selection")
	}
	for id, tool := range sideTools {
		if tl, _ := s.toolFor(id); !tl.isOpen(s) || s.focused() != tool.pane {
			d.Send(flatte.MenuEvent{ID: tool.cmd})
			d.Settle()
		}
		if s.focused() != tool.pane {
			t.Fatalf("%s: focus %v", id, s.focused())
		}
		for range 3 { // out of a field or a list first
			if s.focused() != PaneEditor {
				esc()
			}
		}
		if tl, _ := s.toolFor(id); s.focused() != PaneEditor || !tl.isOpen(s) {
			t.Errorf("%s: Escape left the focus on %v, open %v", id, s.focused(), tl.isOpen(s))
		}
	}
	_, q := withTerminal(t, d)
	esc()
	if got := queued(q); got != "\x1b" || s.focused() != PaneTerminal {
		t.Fatalf("the terminal's program got %q, focus %v", got, s.focused())
	}
}

// From a tool, Escape goes to the pane showing a file, not to a terminal
// beside it.
func TestEscapeFromAToolPassesTheTerminal(t *testing.T) {
	t.Parallel()
	d := withFile(t)
	s := d.State()
	tm, _ := withTerminal(t, d)
	for _, id := range []string{mToggleFiles, mToggleOutline, mToggleProblems} {
		s.showTerminal(tm)
		d.Send(flatte.MenuEvent{ID: id})
		d.Settle()
		inWindow(d)
		d.Send(key(flatte.KeyEscape))
		d.Settle()
		if s.focused() != PaneEditor || s.currentFile().path != "a.txt" || s.activePane().terminal() != nil {
			t.Fatalf("%s: focus %v, shows %+v", id, s.focused(), s.activePane().shownTab())
		}
	}
}

func TestEscapeInATerminalVersionStillGoesToFiles(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	d.Send(key(flatte.KeyEscape))
	if got := d.State().focused(); got != PaneTree {
		t.Fatalf("focus %v", got)
	}
}

// overlayOpeners shows each overlay's state, without what fills it.
var overlayOpeners = map[overlay]func(*State){
	overlayComment: func(s *State) { s.commentBox = commentBox{open: true, focus: idCommentText} },
	overlaySend:    func(s *State) { s.send = sendSheet{open: true, focus: idSendText} },
	overlayOpinion: func(s *State) {
		s.opinion = opinionSheet{open: true, kinds: make([]agent.Kind, 1), at: idOpinionFocus}
	},
	overlayWaiting:  func(s *State) { s.waiting.open = true },
	overlayBranches: func(s *State) { s.branches.open = true },
	overlaySwitcher: func(s *State) { s.switcher.open = true },
	overlayWorkList: func(s *State) { s.workList.open = true },
	overlayLanguage: func(s *State) { s.language.open = true },
	overlayMover:    func(s *State) { s.mover.open = true },
	overlayIndent:   func(s *State) { s.indent.open = true },
	overlayRefPick:  func(s *State) { s.refPick.open = true },
	overlayQuick:    func(s *State) { s.openQuick() },
	overlayFindWin:  func(s *State) { s.findWin.open = true },
	overlayNavigation: func(s *State) {
		s.openNavigationPopup(navigationLocations, s.navigationAnchor(), []navigationTarget{{path: "a.txt"}}, 1, false)
	},
	overlayRenamePreview: func(s *State) { s.renamePreview = &renamePreviewState{open: true} },
	overlayPrompt:        func(s *State) { s.prompt = prompt{open: true, ask: askWorkspaceName} },
	overlayHierarchy:     func(s *State) { s.hierarchy = &hierarchyPopup{} },
	overlayCommitHistory: func(s *State) { s.commit.histOpen = true },
	overlayLogBranch:     func(s *State) { s.gitLog.tree.menu = branchMenu{anchor: "x"} },
	overlayCrumbs:        func(s *State) { s.crumbs.open = true },
}

// Behind an overlay no command runs, by the menu or by its chord, but
// those the overlay names as its own and those of its text field; Close
// Tab closes the overlay.
func TestCommandsStayBehindOverlays(t *testing.T) {
	t.Parallel()
	d := withFile(t)
	openAll(t, d, "b.txt")
	s := d.State()
	fx := flatte.Effects[State]{}
	seen := func() string {
		return fmt.Sprint(tabPaths(s), len(s.panes), s.pane, s.focused(), slices.Sorted(maps.Keys(s.toolsOn)), s.toolsOn, s.terms.open, len(s.terms.list), s.gitLog.open,
			s.settings.cfg.Editor, s.settings.cfg.Appearance, s.docStamp(), s.currentFile().doc.Cursor(), len(s.navigationBack), s.branches.busy != nil, s.diffText)
	}
	for _, o := range overlayTable {
		if o.pass != nil { // TestPeekPassesCommandsOn
			continue
		}
		open := overlayOpeners[o.kind]
		if open == nil {
			if o.kind != overlayDiffOverflow && o.kind != overlaySymbols && o.kind != overlayFont { // of a diff, or the settings page
				t.Errorf("overlay %d has no opener here", o.kind)
			}
			continue
		}
		for _, c := range commands {
			if c.id == mQuit || slices.Contains(o.own, c.id) {
				continue
			}
			open(s)
			if got := s.activeOverlay(); got != o.kind {
				t.Fatalf("overlay %d did not open: %d", o.kind, got)
			}
			before := seen()
			s.menu(c.id, fx)
			want := o.kind
			if c.id == mCloseTab {
				want = overlayNone
			}
			if got := s.activeOverlay(); got != want || seen() != before {
				t.Fatalf("overlay %d, menu %s: overlay %d, want %d\nbefore %s\nafter  %s", o.kind, c.id, got, want, before, seen())
			}
			if o.kind != overlayPrompt {
				s.closeOverlay()
				continue
			}
			for _, b := range s.bindings(c.id) { // a prompt's own keys are Enter, Escape and its field's
				if b.two() || b.tap() || b.first.Key == flatte.KeyEnter || b.first.Key == flatte.KeyEscape {
					continue
				}
				open(s)
				before := seen()
				s.key(b.first, fx)
				want := o.kind
				if c.id == mCloseTab && b.first.Mod.Contains(flatte.ModSuper) {
					want = overlayNone
				}
				if got := s.activeOverlay(); got != want || seen() != before {
					t.Fatalf("prompt, chord %s of %s: overlay %d\nbefore %s\nafter  %s", b.label(), c.id, got, before, seen())
				}
			}
			s.closeOverlay()
		}
	}
}

// The launcher's own commands still turn it to their mode.
func TestLauncherKeepsItsCommands(t *testing.T) {
	t.Parallel()
	d := withFile(t)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mGoToFile})
	d.Send(flatte.MenuEvent{ID: mCommandPalette})
	d.Settle()
	if mode, _ := parseQuickQuery(s.quick.query.Value); s.activeOverlay() != overlayQuick || mode != quickCommands {
		t.Fatalf("overlay %d, query %q", s.activeOverlay(), s.quick.query.Value)
	}
	typeText(d, "outline")
	d.Settle()
	d.Send(key(flatte.KeyEnter)) // and what it picks runs
	d.Settle()
	if s.activeOverlay() != overlayNone || !s.toolOn(toolOutline) || s.focused() != PaneOutline {
		t.Fatalf("overlay %d, outline %v, focus %v", s.activeOverlay(), s.toolOn(toolOutline), s.focused())
	}
}

// In a window the comment box's own chord arrives as its menu command: it
// keeps the comment, as the key does.
func TestCommentChordKeepsBehindItsBox(t *testing.T) {
	t.Parallel()
	d := withFile(t)
	s := d.State()
	overlayOpeners[overlayComment](s)
	s.commentBox.c.Session = "s"
	s.commentBox.text.SetValue("why?")
	s.menu(mComment, flatte.Effects[State]{})
	if s.commentBox.open || len(s.commentsOf("s", nil)) != 1 {
		t.Fatalf("box open %v, comments %v", s.commentBox.open, s.commentsOf("s", nil))
	}
}
