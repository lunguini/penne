package app

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/term"
)

// The shell's prompt marks (OSC 133, term.Command): a mark in the gutter
// at each prompt, ⌘↑/⌘↓ to step between commands, and a command's output
// to select or copy. A command is picked by stepping to it, or by a click
// in the gutter or a right click on it; the gutter draws the picked one's
// rows.

// commandItems are the Terminal menu's command actions, on while a
// terminal with prompt marks has focus. Their chords are the menu's only
// while a terminal has focus: a menu bar takes an item's chord even when
// it is off, and ⌘↑ and ⌘↓ are the editor's too.
func (s *State) commandItems() []flatte.MenuItem {
	tm := s.terms.current()
	focused := s.focused() == PaneTerminal
	var items []flatte.MenuItem
	for _, id := range []string{mPrevCommand, mNextCommand, mSelectOutput, mCopyOutput} {
		it := s.commandItem(id)
		it.Disabled = !focused || tm == nil || !tm.screen.HasMarks()
		if !focused {
			it.Keys = nil
		}
		items = append(items, it)
	}
	return items
}

// gutterMark is the gutter's glyph: a thin bar at the cell's left edge.
const gutterMark = "▎"

// picked is the index in its screen's Commands of the command tm has
// picked, or -1.
func (tm *terminal) pickedIndex() int {
	if !tm.picked {
		return -1
	}
	for i, c := range tm.screen.Commands() {
		if c.Prompt == tm.pick {
			return i
		}
	}
	return -1
}

func (tm *terminal) pickCommand(c term.Command) { tm.pick, tm.picked = c.Prompt, true }

// commandTarget is the command a command action acts on: the picked one,
// else the latest that ran (-1: none).
func (tm *terminal) commandTarget() int {
	if i := tm.pickedIndex(); i >= 0 {
		return i
	}
	cmds := tm.screen.Commands()
	for i := len(cmds) - 1; i >= 0; i-- {
		if cmds[i].Ran {
			return i
		}
	}
	return -1
}

// stepCommand picks the command d before (-1) or after (1) the picked
// one and scrolls its prompt to the top; past the newest it returns to the
// live output. With none picked, it starts from the prompt waiting for (or
// running) a command.
func (s *State) stepCommand(d int) {
	tm := s.terms.current()
	if tm == nil || tm.screen.AltScreen() {
		return
	}
	cmds := tm.screen.Commands()
	if len(cmds) == 0 {
		s.notice = "No commands marked: the shell has no prompt marks (Settings ▸ Terminal ▸ Shell integration)"
		return
	}
	live := len(cmds)
	if !cmds[len(cmds)-1].Ended {
		live = len(cmds) - 1 // the prompt now
	}
	from := tm.pickedIndex()
	if from < 0 {
		from = live
	}
	i := from + d
	switch {
	case i < 0:
		i = 0
	case i >= live:
		tm.picked, tm.back = false, 0
		return
	}
	tm.pickCommand(cmds[i])
	tm.back = tm.screen.BackFor(cmds[i].Prompt.Line)
}

// selectOutput selects the target command's output and shows its start.
func (s *State) selectOutput() {
	tm := s.terms.current()
	if tm == nil {
		return
	}
	i := tm.commandTarget()
	sp := tm.screen.OutputSpan(i)
	if sp.Empty() {
		return
	}
	tm.pickCommand(tm.screen.Commands()[i])
	tm.sel, tm.anchor = sp, sp.From
	tm.revealLine(sp.From.Line)
}

// copyOutput copies the target command's output.
func (s *State) copyOutput(fx flatte.Effects[State]) {
	tm := s.terms.current()
	if tm == nil {
		return
	}
	if text := tm.screen.SpanText(tm.screen.OutputSpan(tm.commandTarget())); text != "" {
		fx.SetClipboard(text)
		n := strings.Count(text, "\n") + 1
		s.notice = fmt.Sprintf("Copied %d %s of output", n, pluralWord(n, "line", "lines"))
	}
}

// revealLine scrolls tm so line shows, a third down the view when it was
// out of it.
func (tm *terminal) revealLine(line int) {
	top := tm.screen.At(tm.back, 0, 0).Line
	if line >= top && line < top+tm.rows() {
		return
	}
	tm.back = tm.screen.BackFor(line - tm.rows()/3)
}

// pressGutter picks the command at the gutter row y and selects its
// output; it reports whether a command was there.
func (s *State) pressGutter(tm *terminal, y int) bool {
	_, i, ok := tm.screen.CommandAt(tm.screen.At(tm.back, 0, y).Line)
	if !ok {
		return false
	}
	tm.pickCommand(tm.screen.Commands()[i])
	if sp := tm.screen.OutputSpan(i); !sp.Empty() {
		tm.sel, tm.anchor = sp, sp.From
	}
	return true
}

// pickAt picks the command whose prompt or output is at row y (a right
// click's: the context menu's command actions act on it).
func (tm *terminal) pickAt(y int) {
	if c, _, ok := tm.screen.CommandAt(tm.screen.At(tm.back, 0, y).Line); ok {
		tm.pickCommand(c)
	}
}

// commandGutter is the terminal's left column, one line per row of the
// view: a mark at each prompt in its command's status color, and the
// picked command's rows in the accent. It is nil for a shell without
// prompt marks (the column stays blank padding).
func commandGutter(tm *terminal, p *theme.Palette) []string {
	cmds := tm.screen.Commands()
	if len(cmds) == 0 {
		return nil
	}
	rows := tm.rows()
	top := tm.screen.At(tm.back, 0, 0).Line
	out := make([]string, rows)
	for i := range out {
		out[i] = " "
	}
	paint := func(from, to int, c color.Color) {
		mark := lipgloss.NewStyle().Foreground(c).Render(gutterMark)
		for line := max(from, top); line <= to && line < top+rows; line++ {
			out[line-top] = mark
		}
	}
	picked := tm.pickedIndex()
	for i, c := range cmds {
		if i == picked {
			end := c.Prompt.Line
			if sp := tm.screen.OutputSpan(i); !sp.Empty() {
				end = sp.To.Line
			}
			paint(c.Prompt.Line, end, p.Accent)
			continue
		}
		paint(c.Prompt.Line, c.Prompt.Line, commandColor(c, p))
	}
	return out
}

// withGutter puts each gutter line before its row of screen.
func withGutter(gutter []string, screen string) string {
	rows := strings.Split(screen, "\n")
	for i := range rows {
		if i < len(gutter) {
			rows[i] = gutter[i] + rows[i]
		}
	}
	return strings.Join(rows, "\n")
}

// commandColor is a command's mark: failed, succeeded, running, or
// neither (a prompt nothing ran at, or a status the shell did not say).
func commandColor(c term.Command, p *theme.Palette) color.Color {
	switch {
	case c.Failed():
		return p.Danger
	case c.Succeeded():
		return p.Success
	case c.Ran && !c.Ended:
		return p.Info
	}
	return p.TextMuted
}
