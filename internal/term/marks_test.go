package term

import (
	"fmt"
	"strings"
	"testing"
)

// prompt is what an integrated shell writes around one command: the
// prompt (A … B), the typed command, its output (C) and its end (D).
func prompt(osc, cmd, output string, exit int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\x1b]%s;A\x07$ \x1b]%s;B\x07%s\r\n\x1b]%s;C\x07", osc, osc, cmd, osc)
	b.WriteString(output)
	fmt.Fprintf(&b, "\x1b]%s;D;%d\x07", osc, exit)
	return b.String()
}

func TestShellMarksRecordCommands(t *testing.T) {
	t.Parallel()
	for _, osc := range []string{"133", "633"} {
		s := NewScreen(20, 6, NewQueue())
		s.Feed([]byte(prompt(osc, "ls", "a\r\nb\r\n", 0)))
		s.Feed([]byte(prompt(osc, "false", "", 1)))
		s.Feed([]byte("\x1b]" + osc + ";A\x07$ "))
		cmds := s.Commands()
		if len(cmds) != 3 {
			s.Close()
			t.Fatalf("%s: commands = %+v, want 3", osc, cmds)
		}
		ls, fail, cur := cmds[0], cmds[1], cmds[2]
		if ls.Prompt != (Pos{0, 0}) || !ls.Typed || ls.Input != (Pos{0, 2}) || !ls.Ran || ls.Output != (Pos{1, 0}) || !ls.Succeeded() {
			t.Errorf("%s: ls = %+v", osc, ls)
		}
		if got := s.SpanText(s.OutputSpan(0)); got != "a\nb" {
			t.Errorf("%s: ls output = %q", osc, got)
		}
		if !fail.Failed() || fail.Exit != 1 || fail.Prompt.Line != 3 {
			t.Errorf("%s: false = %+v", osc, fail)
		}
		if !s.OutputSpan(1).Empty() {
			t.Errorf("%s: false wrote nothing, span %+v", osc, s.OutputSpan(1))
		}
		if cur.Ran || cur.Ended || cur.Prompt.Line != 4 {
			t.Errorf("%s: the waiting prompt = %+v", osc, cur)
		}
		if c, i, ok := s.CommandAt(2); !ok || i != 0 || c.Prompt != ls.Prompt {
			t.Errorf("%s: CommandAt(2) = %+v %d %v, want ls", osc, c, i, ok)
		}
		s.Close()
	}
}

func TestITermSetMarkMarksAPrompt(t *testing.T) {
	t.Parallel()
	s := NewScreen(20, 4, NewQueue())
	defer s.Close()
	s.Feed([]byte("out\r\n\x1b]1337;SetMark\x07$ "))
	if cmds := s.Commands(); len(cmds) != 1 || cmds[0].Prompt != (Pos{1, 0}) {
		t.Fatalf("commands = %+v", cmds)
	}
}

func TestPromptOverOlderOnesReplacesThem(t *testing.T) {
	t.Parallel()
	s := NewScreen(20, 4, NewQueue())
	defer s.Close()
	s.Feed([]byte(prompt("133", "ls", "a\r\n", 0)))
	s.Feed([]byte("\x1b]133;A\x07$ "))
	s.Feed([]byte("\r\x1b[K\x1b]133;A\x07$ ")) // the prompt redrawn in place
	if cmds := s.Commands(); len(cmds) != 2 || cmds[1].Prompt != (Pos{2, 0}) || !cmds[0].Succeeded() {
		t.Fatalf("after a redraw: %+v", cmds)
	}
	s.Feed([]byte("\x1b[2A\r\x1b]133;A\x07$ ")) // drawn over the command before
	if cmds := s.Commands(); len(cmds) != 1 || cmds[0].Prompt != (Pos{0, 0}) || cmds[0].Ended {
		t.Fatalf("commands = %+v", cmds)
	}
}

func TestUnendedCommandEndsAtTheNextPrompt(t *testing.T) {
	t.Parallel()
	s := NewScreen(20, 6, NewQueue())
	defer s.Close()
	s.Feed([]byte("\x1b]133;A\x07$ \x1b]133;B\x07sleep\r\n\x1b]133;C\x07^C\r\n\x1b]133;A\x07$ "))
	cmds := s.Commands()
	if len(cmds) != 2 || !cmds[0].Ended || cmds[0].Status || cmds[0].End != (Pos{2, 0}) {
		t.Fatalf("commands = %+v", cmds)
	}
	if got := s.SpanText(s.OutputSpan(0)); got != "^C" {
		t.Fatalf("output = %q", got)
	}
}

func TestRunningCommandsOutputEndsAtTheCursorLine(t *testing.T) {
	t.Parallel()
	s := NewScreen(20, 6, NewQueue())
	defer s.Close()
	s.Feed([]byte("\x1b]133;A\x07$ \x1b]133;B\x07make\r\n\x1b]133;C\x07one\r\ntwo\r\nthr"))
	if got := s.SpanText(s.OutputSpan(0)); got != "one\ntwo" {
		t.Fatalf("output so far = %q", got)
	}
}

func TestMarksMoveIntoScrollbackAndAreForgottenWithIt(t *testing.T) {
	t.Parallel()
	s := NewScreen(20, 3, NewQueue())
	defer s.Close()
	s.SetScrollback(4)
	s.Feed([]byte(prompt("133", "ls", "a\r\n", 0)))
	first := s.Commands()[0].Prompt
	s.Feed([]byte("1\r\n2\r\n3\r\n"))
	if cmds := s.Commands(); len(cmds) != 1 || cmds[0].Prompt != first || !s.HasLine(first) {
		t.Fatalf("after scrolling: %+v", cmds)
	}
	if got := s.SpanText(s.OutputSpan(0)); got != "a" {
		t.Fatalf("output from the scrollback = %q", got)
	}
	s.Feed([]byte("4\r\n5\r\n6\r\n7\r\n"))
	if cmds := s.Commands(); len(cmds) != 0 {
		t.Fatalf("a prompt out of the history is kept: %+v", cmds)
	}
}

func TestMarksFollowAReflow(t *testing.T) {
	t.Parallel()
	s := NewScreen(10, 4, NewQueue())
	defer s.Close()
	// A long output line wraps; the next prompt is below it.
	s.Feed([]byte(prompt("133", "x", "abcdefghijklmno\r\n", 0)))
	s.Feed([]byte("\x1b]133;A\x07$ "))
	if got := s.Commands()[1].Prompt; got != (Pos{3, 0}) {
		t.Fatalf("second prompt before = %v", got)
	}
	s.Resize(20, 4)
	cmds := s.Commands()
	if len(cmds) != 2 {
		t.Fatalf("after widening: %+v", cmds)
	}
	if got := s.SpanText(s.OutputSpan(0)); got != "abcdefghijklmno" {
		t.Fatalf("output after widening = %q", got)
	}
	if got := cmds[1].Prompt.Line - cmds[0].Prompt.Line; got != 2 {
		t.Fatalf("prompts %v and %v: the output's two rows should be one", cmds[0].Prompt, cmds[1].Prompt)
	}
	s.Resize(5, 6)
	if got := s.SpanText(s.OutputSpan(0)); got != "abcdefghijklmno" {
		t.Fatalf("output after narrowing = %q", got)
	}
}

func TestMarksSurviveAFullScreenProgram(t *testing.T) {
	t.Parallel()
	s := NewScreen(20, 4, NewQueue())
	defer s.Close()
	s.Feed([]byte(prompt("133", "ls", "a\r\n", 0)))
	s.Feed([]byte("\x1b]133;A\x07$ "))
	s.Feed([]byte("\x1b[?1049h\x1b]133;A\x07vim\x1b[?1049l"))
	cmds := s.Commands()
	if len(cmds) != 2 {
		t.Fatalf("after vim: %+v", cmds)
	}
	if got := s.SpanText(s.OutputSpan(0)); got != "a" {
		t.Fatalf("output after vim = %q", got)
	}
	s.Feed([]byte("\x1b[3J"))
	if s.HasMarks() {
		t.Fatal("clearing the scrollback keeps marks")
	}
}

func TestBackForShowsALineAtTheTop(t *testing.T) {
	t.Parallel()
	s := NewScreen(10, 2, NewQueue())
	defer s.Close()
	s.Feed([]byte("0\r\n1\r\n2\r\n3\r\n4"))
	if s.Scrollback() != 3 {
		t.Fatalf("scrollback %d", s.Scrollback())
	}
	for line, want := range map[int]int{0: 3, 1: 2, 3: 0, 4: 0, -5: 3} {
		if got := s.BackFor(line); got != want {
			t.Errorf("BackFor(%d) = %d, want %d", line, got, want)
		}
	}
	if top := s.At(s.BackFor(1), 0, 0).Line; top != 1 {
		t.Errorf("top at BackFor(1) = %d", top)
	}
}
