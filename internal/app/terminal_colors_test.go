package app

import (
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/theme"
	"github.com/lunguini/penne/internal/term"
)

func terminalColorReply(t *testing.T, q *term.Queue, want string) string {
	t.Helper()
	var reply strings.Builder
	for !strings.Contains(reply.String(), want) {
		got := make(chan struct {
			b  []byte
			ok bool
		}, 1)
		go func() {
			b, ok := q.Pop()
			got <- struct {
				b  []byte
				ok bool
			}{b, ok}
		}()
		select {
		case item := <-got:
			if !item.ok {
				t.Fatal("terminal queue closed before its color reply")
				return reply.String()
			}
			reply.Write(item.b)
		case <-time.After(5 * time.Second): // generous: a loaded machine can be slow to schedule the reply
			q.Close()
			<-got
			t.Fatal("terminal did not answer the color query")
			return reply.String()
		}
	}
	return reply.String()
}

// Kept serial: it waits for an asynchronous terminal reply.
func TestTerminalAppearanceUpdatesColorReplies(t *testing.T) {
	d, _ := editing(t, "README.md")
	s := d.State()
	q := term.NewQueue()
	tm := &terminal{screen: term.NewScreen(40, 2, q)}
	t.Cleanup(func() {
		s.terms.list = nil
		tm.screen.Close()
	})
	tm.screen.SetPalette(*defaultTheme.Palette(true))
	tm.screen.Feed([]byte("\x1b]110\a\x1b]111\a"))
	s.terms.list = append(s.terms.list, tm)

	d.Send(flatte.AppearanceEvent{Appearance: flatte.AppearanceLight})
	tm.screen.Feed([]byte("\x1b]10;?\a\x1b]11;?\a\x1b]4;0;?;15;?\a"))

	const want = "\x1b]10;rgb:1f1f/1d1d/1a1a\a\x1b]11;rgb:fefe/fdfd/fbfb\a\x1b]4;0;rgb:2424/2929/2f2f\x1b\\\x1b]4;15;rgb:8585/8e8e/9898\x1b\\"
	if got := terminalColorReply(t, q, want); got != want {
		t.Fatalf("light color replies = %q, want %q", got, want)
	}
}

func TestTerminalColorFGBGDefaultsAndPreservesUserValue(t *testing.T) {
	t.Parallel()
	lookup := func(value string, present bool) func(string) (string, bool) {
		return func(key string) (string, bool) {
			if key == "COLORFGBG" {
				return value, present
			}
			return "", false
		}
	}
	for _, tc := range []struct {
		name       string
		appearance flatte.Appearance
		want       string
	}{
		{"dark", flatte.AppearanceDark, "COLORFGBG=15;0"},
		{"light", flatte.AppearanceLight, "COLORFGBG=0;15"},
		{"unknown", flatte.AppearanceUnknown, "COLORFGBG=15;0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := colorFGBGEnv(tc.appearance, lookup("", false)); len(got) != 1 || got[0] != tc.want {
				t.Fatalf("default env = %v, want [%q]", got, tc.want)
			}
			if got := colorFGBGEnv(tc.appearance, lookup("custom", true)); len(got) != 0 {
				t.Fatalf("user COLORFGBG was overridden: %v", got)
			}
		})
	}
}

func TestTerminalANSIPaletteContrastsWithContent(t *testing.T) {
	t.Parallel()
	for name, p := range map[string]*theme.Palette{"dark": darkPalette(), "light": lightPalette()} {
		for i, c := range p.ANSI {
			if name == "dark" && i == 0 { // black is allowed to blend into a dark background.
				continue
			}
			if r := theme.Contrast(c, p.Content); r < 3 {
				t.Errorf("%s ANSI %d has %.2f:1 contrast on Content", name, i, r)
			}
		}
	}
}
