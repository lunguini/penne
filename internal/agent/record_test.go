package agent

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func askTexts(s *Session) (out []string) {
	for _, a := range s.Asks {
		out = append(out, a.Text)
	}
	return out
}

func TestSessionKeepsWhatWasAsked(t *testing.T) {
	t.Parallel()
	many := []string{"hi"}
	for i := range 9 {
		many = append(many, fmt.Sprintf("please change part number %d", i))
	}
	for _, c := range []struct {
		prompts, want []string
		main          int
		cut           bool
	}{
		{[]string{"Move billing to auth.\n\nKeep the old API.", "ok"}, []string{"Move billing to auth.\n\nKeep the old API.", "ok"}, 0, false},
		{[]string{"/model opus", "<task-notification>x</task-notification>", " <note> y", "", "fix the flaky checkout test"}, []string{"fix the flaky checkout test"}, 0, false},
		{[]string{"hi", "fix the flaky checkout test"}, []string{"hi", "fix the flaky checkout test"}, 1, false},
		{many, append([]string{many[1]}, many[6:]...), 0, true},
	} {
		ss := Sessions{}
		for i, p := range c.prompts {
			ss.Apply(ev("UserPromptSubmit", i, "prompt", p))
		}
		s := ss["s1"]
		if got := askTexts(s); !slices.Equal(got, c.want) || MainAsk(s.Asks) != c.main || s.AsksCut != c.cut {
			t.Errorf("%q:\nkept %q, main %d, cut %v", c.prompts, got, MainAsk(s.Asks), s.AsksCut)
		}
	}
}

func TestPlainText(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"  a\r\nb\rc\td ":                   "a\nb\nc d",
		"\x1b[31mred\x1b[0m":                "red",
		"\x1b]0;title\x07x\x00\x08y":        "xy",
		"a\u202eb\u2066c\u200bd":            "abcd",
		"👩\u200d💻 ok":                       "👩\u200d💻 ok",
		"bad\xffbyte":                       "badbyte",
		"\x1b]8;;http://x\x07l\x1b]8;;\x07": "l",
	} {
		if got := PlainText(in, 0); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := PlainText(strings.Repeat("é", 50), 10); got != strings.Repeat("é", 9)+"…" {
		t.Errorf("cut: %q", got)
	}
}

// The answer is the session's own last message, and an earlier one once
// the user asks for more.
func TestSessionKeepsTheAnswer(t *testing.T) {
	t.Parallel()
	ss := Sessions{}
	ss.Apply(ev("UserPromptSubmit", 0, "prompt", "fix the flaky checkout test"))
	ss.Apply(ev("Stop", 1, "last_assistant_message", "Fixed.\n\nAll green."))
	s := ss["s1"]
	if s.Answer.Text != "Fixed.\n\nAll green." || s.Answer.Earlier || !s.Answer.At.Equal(t0.Add(time.Second)) {
		t.Fatalf("answer %+v", s.Answer)
	}
	ss.Apply(ev("SubagentStop", 2, "agent_id", "a", "last_assistant_message", "sub"))
	ss.Apply(ev("Stop", 2, "agent_id", "a", "last_assistant_message", "sub"))
	ss.Apply(ev("SubagentStop", 2, "last_assistant_message", "sub"))
	ss.Apply(ev("UserPromptSubmit", 2, "prompt", "<task-notification>done"))
	for _, v := range []any{nil, 3, "", []any{"x"}} {
		ss.Apply(ev("Stop", 3, "last_assistant_message", v))
	}
	ss.Apply(ev("Stop", 3))
	if s.Answer.Text != "Fixed.\n\nAll green." || s.Answer.Earlier {
		t.Fatalf("replaced by %+v", s.Answer)
	}
	ss.Apply(ev("UserPromptSubmit", 4, "prompt", "and the docs"))
	if !s.Answer.Earlier {
		t.Fatal("it passes for the answer to the new request")
	}
	ss.Apply(ev("Stop", 5)) // a turn whose message is not given
	if !s.Answer.Earlier {
		t.Fatal("a turn that said nothing made it the answer")
	}
	ss.Apply(ev("Stop", 6, "last_assistant_message", "Docs too."))
	if s.Answer.Text != "Docs too." || s.Answer.Earlier {
		t.Fatalf("answer %+v", s.Answer)
	}

	g := Sessions{}
	e := ev("AfterAgent", 1, "prompt_response", "Gemini's")
	e.Agent = Gemini
	g.Apply(e)
	if g["s1"].Answer.Text != "Gemini's" {
		t.Fatalf("Gemini CLI: %+v", g["s1"].Answer)
	}
}

func TestRecordSurvivesARestart(t *testing.T) {
	t.Parallel()
	ss := Sessions{}
	ss.Apply(ev("UserPromptSubmit", 0, "prompt", "fix the flaky checkout test"))
	ss.Apply(bash("PostToolUse", 1, "go test ./..."))
	ss.Apply(bash("PostToolUse", 2, "go vet ./..."))
	ss.Apply(ev("Stop", 3, "last_assistant_message", "Fixed."))
	kept := ss.Keep("")
	s := restart(t, ss)["s1"]
	if len(s.Asks) != 1 || s.Answer.Text != "Fixed." || len(s.Checks) != 2 || s.Checks[0].Outcome != OutcomePassed {
		t.Fatalf("restored %+v", s)
	}

	// Going on before the state was read: what it did since comes after.
	live := Sessions{}
	live.Apply(ev("UserPromptSubmit", 10, "prompt", "now the docs please"))
	live.Apply(bash("PostToolUseFailure", 11, "go test ./...", "error", "Exit code 1\nFAIL"))
	live.Apply(edit(12, "/repo/a.go"))
	for range 2 { // and again, as leaving a workspace and coming back does
		live.Restore("", kept)
		s = live["s1"]
		if !slices.Equal(askTexts(s), []string{"fix the flaky checkout test", "now the docs please"}) || s.Answer.Text != "Fixed." || !s.Answer.Earlier {
			t.Fatalf("merged %q, answer %+v", askTexts(s), s.Answer)
		}
		if len(s.Checks) != 2 || s.Checks[0].Command != "go vet ./..." || !s.Checks[0].Outdated || s.Checks[1].Outcome != OutcomeFailed {
			t.Fatalf("merged checks %+v", s.Checks)
		}
	}
}
