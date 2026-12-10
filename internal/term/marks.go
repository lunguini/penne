package term

import (
	"bytes"
	"strconv"
)

// Command is one command run at a shell prompt, as the shell's integration
// marks it (OSC 133 A/B/C/D, as FinalTerm defined them; VS Code's 633 and
// iTerm2's 1337 SetMark too). Its positions stay on their rows as they
// move into the scrollback and through a reflow.
type Command struct {
	Prompt Pos // where its prompt began (A)
	Input  Pos // where the command typed at it began (B), when Typed
	Output Pos // where its output began (C), when Ran
	End    Pos // where it ended (D), when Ended
	Exit   int // its exit status, when Status

	Typed, Ran, Ended, Status bool
}

// Failed reports a command that ran and ended with a nonzero status.
func (c Command) Failed() bool { return c.Ran && c.Ended && c.Status && c.Exit != 0 }

// Succeeded reports a command that ran and ended with status 0.
func (c Command) Succeeded() bool { return c.Ran && c.Ended && c.Status && c.Exit == 0 }

// Commands are the commands the screen and scrollback still show the
// prompts of, oldest first.
func (s *Screen) Commands() []Command {
	if s.alt {
		return nil
	}
	return s.commands
}

// HasMarks reports whether the shell marks its prompts.
func (s *Screen) HasMarks() bool { return len(s.Commands()) > 0 }

// CommandAt is the command whose prompt or output holds line, and its
// index in Commands.
func (s *Screen) CommandAt(line int) (Command, int, bool) {
	cmds := s.Commands()
	for i := len(cmds) - 1; i >= 0; i-- {
		if cmds[i].Prompt.Line <= line {
			return cmds[i], i, true
		}
	}
	return Command{}, -1, false
}

// OutputSpan is what command i wrote: from where its output began (else
// the line after its prompt) to where it ended (else the next prompt, else
// the cursor). It is empty for a command that wrote nothing.
func (s *Screen) OutputSpan(i int) Span {
	cmds := s.Commands()
	if i < 0 || i >= len(cmds) {
		return Span{}
	}
	c := cmds[i]
	from := Pos{Line: c.Prompt.Line + 1}
	if c.Ran {
		from = c.Output
	}
	var to Pos
	switch {
	case c.Ended:
		to = c.End
	case i+1 < len(cmds):
		to = cmds[i+1].Prompt
	default:
		x, y, _ := s.Cursor()
		to = s.At(0, x, y)
		to.Col = 0 // the line the cursor is on is not output yet
	}
	if to.Col == 0 && to.Line > from.Line { // up to the end of the line before
		cols, _ := s.Size()
		to = Pos{Line: to.Line - 1, Col: cols}
	}
	if !from.Before(to) {
		return Span{}
	}
	from.Line = max(from.Line, s.firstLine)
	return Span{From: from, To: to}
}

// BackFor is how far back a view scrolls to show line at its top
// (clamped: a line on the live screen shows at 0).
func (s *Screen) BackFor(line int) int {
	return min(max(s.firstLine+s.Scrollback()-line, 0), s.Scrollback())
}

// shellMark reads an OSC 133 or 633 string (data begins with the number).
func (s *Screen) shellMark(data []byte) bool {
	_, rest, _ := bytes.Cut(data, []byte{';'})
	kind, arg, _ := bytes.Cut(rest, []byte{';'})
	if len(kind) != 1 {
		return false
	}
	s.mark(kind[0], arg)
	return true
}

// itermMark reads iTerm2's OSC 1337: SetMark marks a prompt.
func (s *Screen) itermMark(data []byte) bool {
	if !bytes.Equal(data, []byte("1337;SetMark")) {
		return false
	}
	s.mark('A', nil)
	return true
}

// mark records mark kind (A, B, C or D, with D's exit status in arg) at
// the cursor.
func (s *Screen) mark(kind byte, arg []byte) {
	if s.alt {
		return
	}
	cursor := s.emu.CursorPosition()
	p := Pos{Line: s.firstLine + s.emu.ScrollbackLen() + cursor.Y, Col: cursor.X}
	n := len(s.commands)
	var last *Command
	if n > 0 {
		last = &s.commands[n-1]
	}
	switch kind {
	case 'A':
		// A prompt drawn over older ones (the screen cleared, a prompt
		// redrawn in place) replaces them.
		for n > 0 && !s.commands[n-1].Prompt.Before(p) {
			n--
		}
		s.commands = s.commands[:n]
		if n > 0 && !s.commands[n-1].Ended {
			c := &s.commands[n-1]
			c.End, c.Ended = Pos{Line: p.Line}, true
		}
		s.commands = append(s.commands, Command{Prompt: p})
	case 'B':
		if last != nil && !last.Ran && !last.Ended {
			last.Input, last.Typed = p, true
		}
	case 'C':
		if last != nil && !last.Ended {
			last.Output, last.Ran = p, true
		}
	case 'D':
		if last == nil || last.Ended {
			return
		}
		last.End, last.Ended = p, true
		code, _, _ := bytes.Cut(arg, []byte{';'})
		if exit, err := strconv.Atoi(string(code)); err == nil {
			last.Exit, last.Status = exit, true
		}
	}
}

// pruneCommands forgets commands whose prompt has scrolled out of the
// history.
func (s *Screen) pruneCommands() {
	i := 0
	for i < len(s.commands) && s.commands[i].Prompt.Line < s.firstLine {
		i++
	}
	if i > 0 {
		s.commands = append(s.commands[:0], s.commands[i:]...)
	}
}

// shiftCommands moves every command's positions by d lines: the history's
// numbering moved under rows that stayed.
func (s *Screen) shiftCommands(d int) {
	for i := range s.commands {
		c := &s.commands[i]
		for _, p := range []*Pos{&c.Prompt, &c.Input, &c.Output, &c.End} {
			p.Line += d
		}
	}
}

// commandPositions are the positions a reflow must follow for the
// commands.
func (s *Screen) commandPositions() []Pos {
	out := make([]Pos, 0, 4*len(s.commands))
	for _, c := range s.commands {
		out = append(out, c.Prompt, c.Input, c.Output, c.End)
	}
	return out
}

// reflowCommands moves the commands through a reflow, dropping one whose
// prompt row was lost; a mark of it that was lost is unset.
func (s *Screen) reflowCommands(r Reflow) {
	out := s.commands[:0]
	for _, c := range s.commands {
		p, ok := r.Map(c.Prompt)
		if !ok || p.Line < s.firstLine {
			continue
		}
		c.Prompt = p
		for _, m := range []struct {
			p   *Pos
			set *bool
		}{{&c.Input, &c.Typed}, {&c.Output, &c.Ran}, {&c.End, &c.Ended}} {
			if !*m.set {
				continue
			}
			q, ok := r.Map(*m.p)
			*m.p, *m.set = q, ok
		}
		out = append(out, c)
	}
	s.commands = out
}
