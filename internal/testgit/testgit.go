// Package testgit runs git for tests, closed off from the settings of the
// person running them: their signing key, hooks, default branch and name.
package testgit

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// closed is what keeps the user's and the machine's git settings out.
var closed = map[string]string{
	"GIT_CONFIG_GLOBAL":   os.DevNull,
	"GIT_CONFIG_SYSTEM":   os.DevNull,
	"GIT_CONFIG_NOSYSTEM": "1",
	"GIT_TERMINAL_PROMPT": "0",
}

// Isolate closes this process off, for the git the code under test runs: a
// package whose tests reach git calls it in TestMain.
func Isolate() {
	for name, value := range closed {
		if err := os.Setenv(name, value); err != nil {
			panic(err)
		}
	}
}

// Cmd is git in dir with args, closed off, its commits by Penne Test. A date or
// other setting is appended to its Env.
func Cmd(dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	for name, value := range closed {
		if name == "GIT_CONFIG_GLOBAL" && os.Getenv(name) != "" {
			continue // Isolate's, or a test's own
		}
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	cmd.Env = append(cmd.Env, "GIT_EDITOR=true", "GIT_AUTHOR_NAME=Penne Test", "GIT_AUTHOR_EMAIL=penne@example.test", "GIT_COMMITTER_NAME=Penne Test", "GIT_COMMITTER_EMAIL=penne@example.test")
	return cmd
}

// Run runs git in dir and gives all it printed, trimmed; a failure ends the
// test.
func Run(tb testing.TB, dir string, args ...string) string {
	tb.Helper()
	out, err := Cmd(dir, args...).CombinedOutput()
	if err != nil {
		tb.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
