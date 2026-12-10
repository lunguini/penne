package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
)

// markedTerminal is a focused terminal whose shell marked three commands
// (OSC 133), each with 6 lines of output, the second failing, and a
// prompt waiting: 23 lines, most of them in the scrollback.
func markedTerminal(t *testing.T) (*flatest.Driver[State], *terminal) {
	t.Helper()
	d, _ := editing(t, "README.md")
	tm, _ := withTerminal(t, d)
	var out strings.Builder
	for i, exit := range []int{0, 2, 0} {
		fmt.Fprintf(&out, "\x1b]133;A\x07$ \x1b]133;B\x07cmd%d\r\n\x1b]133;C\x07", i)
		for j := range 6 {
			fmt.Fprintf(&out, "out%d.%d\r\n", i, j)
		}
		fmt.Fprintf(&out, "\x1b]133;D;%d\x07", exit)
	}
	out.WriteString("\x1b]133;A\x07$ ")
	tm.feed([]byte(out.String()))
	d.State().focus.Select(int(PaneTerminal))
	d.Settle()
	return d, tm
}

func cmdArrow(k flatte.Key) flatte.KeyEvent { return flatte.KeyEvent{Key: k, Mod: flatte.ModSuper} }

func TestCommandStepsScrollToEachPrompt(t *testing.T) {
	t.Parallel()
	d, tm := markedTerminal(t)
	cmds := tm.screen.Commands()
	if len(cmds) != 4 {
		t.Fatalf("commands %+v", cmds)
	}
	top := func() int { return tm.screen.At(tm.back, 0, 0).Line }
	for _, want := range []int{2, 1, 0, 0} { // stops at the oldest
		d.Send(cmdArrow(flatte.KeyUp))
		if tm.pickedIndex() != want || top() != min(cmds[want].Prompt.Line, tm.screen.At(0, 0, 0).Line) {
			t.Fatalf("⌘↑: picked %d top %d, want %d at the top", tm.pickedIndex(), top(), want)
		}
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "cmd0") {
		t.Fatalf("the first command is not shown:\n%s", frame)
	}
	d.Send(cmdArrow(flatte.KeyDown))
	if tm.pickedIndex() != 1 {
		t.Fatalf("⌘↓: picked %d", tm.pickedIndex())
	}
	d.Send(cmdArrow(flatte.KeyDown))
	d.Send(cmdArrow(flatte.KeyDown)) // past the newest: back to the live output
	if tm.picked || tm.back != 0 {
		t.Fatalf("after the newest: picked %v back %d", tm.picked, tm.back)
	}
	// Typing to the program forgets the pick.
	d.Send(cmdArrow(flatte.KeyUp))
	d.Send(char('l'))
	if tm.picked || tm.back != 0 {
		t.Fatal("typing kept the pick")
	}
}

func TestCommandGutterMarksPromptsByStatus(t *testing.T) {
	t.Parallel()
	d, tm := markedTerminal(t)
	tm.back = tm.screen.Scrollback() // the oldest lines
	p := d.State().termPalette()
	gutter := commandGutter(tm, &p)
	if len(gutter) != tm.rows() {
		t.Fatalf("gutter of %d rows for %d", len(gutter), tm.rows())
	}
	if !strings.Contains(gutter[0], gutterMark) || strings.TrimSpace(gutter[1]) != "" {
		t.Fatalf("gutter %q: a mark at the prompt only", gutter[:2])
	}
	cmds := tm.screen.Commands()
	if commandColor(cmds[0], &p) != p.Success || commandColor(cmds[1], &p) != p.Danger || commandColor(cmds[3], &p) != p.TextMuted {
		t.Fatal("status colors")
	}
	frame := frameText(d.Frame())
	if !strings.Contains(frame, gutterMark+"$ cmd0") {
		t.Fatalf("no mark before the first prompt:\n%s", frame)
	}
	// A picked command's rows are marked down to its output's end.
	tm.pickCommand(cmds[0])
	gutter = commandGutter(tm, &p)
	for y := range 7 {
		if !strings.Contains(gutter[y], gutterMark) {
			t.Fatalf("picked command's row %d unmarked: %q", y, gutter)
		}
	}
}

// The gutter is Penne's: a click on a command's row there picks it and
// selects its output, which Copy Command Output copies.
func TestGutterClickSelectsACommandsOutput(t *testing.T) {
	t.Parallel()
	d, tm := markedTerminal(t)
	tm.back = tm.screen.Scrollback()
	d.Settle()
	r, ok := d.State().termRect(idTermBody)
	if !ok {
		t.Fatal("no terminal body")
	}
	clickXY(d, r.X, r.Y+3) // the gutter, on cmd0's output
	if tm.pickedIndex() != 0 {
		t.Fatalf("picked %d", tm.pickedIndex())
	}
	want := "out0.0\nout0.1\nout0.2\nout0.3\nout0.4\nout0.5"
	if got := tm.screen.SpanText(tm.sel); got != want {
		t.Fatalf("selection %q, want %q", got, want)
	}
	d.Send(flatte.MenuEvent{ID: mCopyOutput})
	if got := d.State().notice; got != "Copied 6 lines of output" {
		t.Fatalf("notice %q", got)
	}
	// A click on the text still selects text, not output.
	clickXY(d, r.X+3, r.Y+3)
	if !tm.sel.Empty() {
		t.Fatalf("a click in the text selected %q", tm.screen.SpanText(tm.sel))
	}
}

func TestSelectOutputDefaultsToTheLatestCommand(t *testing.T) {
	t.Parallel()
	d, tm := markedTerminal(t)
	d.Send(flatte.MenuEvent{ID: mSelectOutput})
	if got := tm.screen.SpanText(tm.sel); !strings.HasPrefix(got, "out2.0") || tm.pickedIndex() != 2 {
		t.Fatalf("selected %q, picked %d", got, tm.pickedIndex())
	}
}

// The context menu's command actions act on the command right-clicked.
func TestContextMenuActsOnTheCommandRightClicked(t *testing.T) {
	t.Parallel()
	d, tm := markedTerminal(t)
	tm.back = tm.screen.Scrollback()
	d.Settle()
	s := d.State()
	r, _ := s.termRect(idTermBody)
	press := flatte.MouseEvent{X: r.X + 4, Y: r.Y + 8, Target: idTermBody, TargetRect: r, Button: flatte.MouseRight, Action: flatte.MousePress}
	var ids []string
	for _, it := range ContextMenuAt(s, idTermBody, press) {
		ids = append(ids, it.ID)
	}
	if got := strings.Join(ids, " "); !strings.Contains(got, mSelectOutput+" "+mCopyOutput) {
		t.Fatalf("menu %s", got)
	}
	d.Send(flatte.MenuEvent{ID: mSelectOutput, Target: idTermBody, Press: press})
	if tm.pickedIndex() != 1 || !strings.HasPrefix(tm.screen.SpanText(tm.sel), "out1.0") {
		t.Fatalf("picked %d, selected %q: want cmd1's output (row 8 is in it)", tm.pickedIndex(), tm.screen.SpanText(tm.sel))
	}
}

// The command items' chords are the menu's only in a terminal: ⌘↑ in the
// editor still goes to the file's start.
func TestCommandChordsLeaveTheEditorAlone(t *testing.T) {
	t.Parallel()
	d, _ := markedTerminal(t)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mTerminalFocus}) // to the editor
	if s.focused() != PaneEditor {
		t.Fatalf("focus %v", s.focused())
	}
	doc := s.currentFile().doc
	doc.SetCursor(buffer.Pos{Line: 2}, false)
	d.Send(cmdArrow(flatte.KeyUp))
	if got := doc.Cursor(); got.Line != 0 {
		t.Fatalf("⌘↑ in the editor: caret on line %d", got.Line)
	}
	for _, it := range s.commandItems() {
		if len(it.Keys) != 0 || !it.Disabled {
			t.Fatalf("%s in the editor: keys %v, disabled %v", it.ID, it.Keys, it.Disabled)
		}
	}
}

func TestCommandItemsNeedMarks(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	tm, _ := withTerminal(t, d)
	d.State().focus.Select(int(PaneTerminal))
	for _, it := range d.State().commandItems() {
		if !it.Disabled {
			t.Fatalf("%s is on without marks", it.ID)
		}
	}
	tm.feed([]byte("\x1b]133;A\x07$ "))
	for _, it := range d.State().commandItems() {
		if it.Disabled {
			t.Fatalf("%s is off with marks", it.ID)
		}
	}
}

// The pick follows a reflow.
func TestPickedCommandFollowsAReflow(t *testing.T) {
	t.Parallel()
	d, tm := markedTerminal(t)
	d.Send(cmdArrow(flatte.KeyUp))
	before := tm.pickedIndex()
	tm.resizeScreen(30, 6)
	if tm.pickedIndex() != before {
		t.Fatalf("picked %d after a reflow, want %d", tm.pickedIndex(), before)
	}
}

// New terminals start their shell with the prompt marks, unless the
// setting is off.
func TestNewTerminalsStartWithShellIntegration(t *testing.T) {
	t.Parallel()
	runs, start := fakeStart(t)
	d := launch(t, t.TempDir(), start)
	s := d.State()
	s.settings.cfg.Terminal.Shell = "/bin/bash"
	d.Send(flatte.MenuEvent{ID: mNewTerm})
	if got := *runs; len(got) != 1 || !slices.Contains(got[0], "--init-file") {
		t.Fatalf("started %v, want bash with Penne's init file", got)
	}
	s.settings.cfg.Terminal.NoShellIntegration = true
	d.Send(flatte.MenuEvent{ID: mNewTerm})
	if got := *runs; len(got) != 2 || slices.Contains(got[1], "--init-file") || got[1][len(got[1])-1] != "-l" {
		t.Fatalf("started %v, want a plain login bash", got[1])
	}
}
