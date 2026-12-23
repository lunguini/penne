//go:build !windows

package term

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/lunguini/penne/internal/testwait"
)

func noEnv(string) (string, bool) { return "", false }

func TestIntegrateStartsEachShellWithItsScripts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	base := []string{"HISTFILE=/h"}
	for _, c := range []struct {
		argv     []string
		lookup   func(string) (string, bool)
		wantArgv []string
		wantEnv  []string
	}{
		{[]string{"/bin/zsh", "-l"}, noEnv, []string{"/bin/zsh", "-l"}, []string{"ZDOTDIR=" + filepath.Join(dir, "zsh")}},
		{[]string{"/bin/zsh", "-l"}, func(k string) (string, bool) { return "/my/zdot", k == "ZDOTDIR" },
			[]string{"/bin/zsh", "-l"}, []string{"PENNE_ZDOTDIR=/my/zdot", "ZDOTDIR=" + filepath.Join(dir, "zsh")}},
		{[]string{"/opt/homebrew/bin/bash", "-l"}, noEnv, []string{"/opt/homebrew/bin/bash", "--init-file", filepath.Join(dir, "penne.bash")}, []string{"PENNE_BASH_LOGIN=1"}},
		{[]string{"bash"}, noEnv, []string{"bash", "--init-file", filepath.Join(dir, "penne.bash")}, nil},
		{[]string{"/usr/bin/fish", "-l"}, noEnv, []string{"/usr/bin/fish", "-l", "--init-command", "source " + fishQuote(filepath.Join(dir, "penne.fish"))}, nil},
	} {
		argv, env, ok, err := Integrate(dir, c.argv, base, c.lookup)
		if err != nil || !ok {
			t.Fatalf("%v: %v %v", c.argv, ok, err)
		}
		wantEnv := append(append(slices.Clone(base), EnvIntegration+"=1"), c.wantEnv...)
		if !slices.Equal(argv, c.wantArgv) || !slices.Equal(env, wantEnv) {
			t.Errorf("%v: argv %q env %q, want %q %q", c.argv, argv, env, c.wantArgv, wantEnv)
		}
	}
	for _, path := range []string{"zsh/.zshenv", "zsh/penne.zsh", "penne.bash", "penne.fish"} {
		if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
			t.Errorf("%s not written: %v", path, err)
		}
	}
	for _, argv := range [][]string{{"/bin/sh", "-l"}, {"/bin/zsh", "-c", "x"}, {"nu"}, nil} {
		got, env, ok, err := Integrate(dir, argv, base, noEnv)
		if ok || err != nil || !slices.Equal(got, argv) || !slices.Equal(env, base) {
			t.Errorf("%q changed: %q %q %v %v", argv, got, env, ok, err)
		}
	}
}

// Two Penne windows (or instances) starting shells at once both write the
// scripts without tripping on each other; once written, a missing one is
// written again.
func TestShellFilesWrittenAtOnceAndAgainWhenGone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() { errs[i] = writeShellFiles(dir) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	gone := filepath.Join(dir, "penne.bash")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if err := writeShellFiles(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(gone); err != nil {
		t.Fatal("a removed script is not written again")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp*")); len(left) != 0 {
		t.Fatalf("left behind %v", left)
	}
}

func TestFishQuote(t *testing.T) {
	t.Parallel()
	if got := fishQuote(`/a b/it's\x`); got != `'/a b/it\'s\\x'` {
		t.Fatalf("got %s", got)
	}
}

// A real shell, started with the integration in a terminal, marks its
// prompts and commands, and still reads the user's own startup file. A bash
// before 4.4 (macOS's /bin/bash is 3.2) has no PS0, so nothing marks where a
// command's output starts; its end and status still are.
func TestIntegratedShellsMarkCommands(t *testing.T) { // not parallel: real PTYs
	for _, c := range []struct{ shell, rc, line string }{
		{"zsh", ".zshrc", "export PENNE_RC=yes\nPS1='%# '\n"},
		{"bash", ".bash_profile", "export PENNE_RC=yes\nPS1='$ '\n"},
		{"/bin/bash", ".bash_profile", "export PENNE_RC=yes\nPS1='$ '\n"},
		{"fish", ".config/fish/config.fish", "set -gx PENNE_RC yes\nfunction fish_prompt; printf '> '; end\n"},
	} {
		t.Run(c.shell, func(t *testing.T) {
			path, err := exec.LookPath(c.shell)
			if err != nil {
				t.Skipf("no %s", c.shell)
			}
			marksOutput := true
			if filepath.Base(path) == "bash" {
				marksOutput = exec.Command(path, "-c", "((BASH_VERSINFO[0] * 100 + BASH_VERSINFO[1] >= 404))").Run() == nil
			}
			home, dir := t.TempDir(), t.TempDir()
			rc := filepath.Join(home, c.rc)
			if err := os.MkdirAll(filepath.Dir(rc), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(rc, []byte(c.line), 0o600); err != nil {
				t.Fatal(err)
			}
			env := []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "XDG_DATA_HOME=" + filepath.Join(home, ".data"), "HISTFILE=" + filepath.Join(home, "hist")}
			argv, env, ok, err := Integrate(dir, []string{path, "-l"}, env, noEnv)
			if err != nil || !ok {
				t.Fatal(ok, err)
			}
			in := NewQueue()
			p, err := Start(Spec{Argv: argv, Dir: home, Env: env, Cols: 80, Rows: 24}, in)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { // the shell writes its history as it ends: wait, then its folder goes
				p.Close()
				testwait.Recv(t, p.Exited(), "the shell to end")
			}()
			s := NewScreen(80, 24, in)
			defer s.Close()
			sh := runShell(t, p, s)
			sh.until("the first prompt's mark", func() bool { return len(s.Commands()) >= 1 })
			in.Push([]byte("echo rc=$PENNE_RC\r"))
			sh.until("the command's end and the next prompt", func() bool {
				cmds := s.Commands()
				return len(cmds) >= 2 && cmds[len(cmds)-2].Ended
			})
			cmds := s.Commands()
			echo := len(cmds) - 2
			if c := cmds[echo]; c.Ran != marksOutput || !c.Status || c.Exit != 0 {
				t.Fatalf("echo: %+v\nscreen:\n%s", c, s.Text())
			}
			if got := s.SpanText(s.OutputSpan(echo)); marksOutput && got != "rc=yes" || !strings.Contains(s.Text(), "\nrc=yes") {
				t.Fatalf("echo's output = %q (the user's file must run)\nscreen:\n%s", got, s.Text())
			}
			in.Push([]byte("false\r"))
			sh.until("false's end", func() bool {
				cmds := s.Commands()
				if len(cmds) < 3 {
					return false
				}
				c := cmds[len(cmds)-2]
				return c.Ran == marksOutput && c.Ended && c.Status && c.Exit != 0
			})
		})
	}
}

type shellRun struct {
	t   *testing.T
	s   *Screen
	out chan []byte
}

// runShell reads p's output for the test, which feeds it to s.
func runShell(t *testing.T, p *Proc, s *Screen) shellRun {
	out := make(chan []byte, 64)
	go func() {
		defer close(out)
		buf := make([]byte, 4096)
		for {
			n, err := p.Read(buf)
			if n > 0 {
				out <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				return
			}
		}
	}()
	return shellRun{t: t, s: s, out: out}
}

// until feeds output to the screen until cond holds.
func (r shellRun) until(what string, cond func() bool) {
	r.t.Helper()
	var seen strings.Builder
	for !cond() {
		b, ok := testwait.RecvOK(r.out)
		if !ok || b == nil {
			r.t.Fatalf("waiting for %s: output ended or timed out; output %q\ncommands %+v", what, seen.String(), r.s.Commands())
		}
		seen.Write(b)
		r.s.Feed(b)
	}
}
