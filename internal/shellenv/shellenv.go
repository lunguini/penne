// Package shellenv brings the login shell's environment into a process
// started without one: an app launched from Finder, the Dock or Spotlight
// gets launchd's minimal environment (PATH=/usr/bin:/bin:/usr/sbin:/sbin),
// so it would not find the user's tools (gopls, git from Homebrew, coding
// agents). Import runs the user's shell as a login, interactive shell —
// which reads the same files a terminal's does — and takes its variables.
package shellenv

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Timeout bounds how long Import waits for the shell.
const Timeout = 3 * time.Second

// marker precedes the environment in the shell's output, so whatever its
// startup files print first is skipped.
const marker = "__PENNE_SHELL_ENV__"

// skipped are variables that describe the shell or terminal that printed
// them, not the user's environment.
var skipped = []string{"PWD", "OLDPWD", "SHLVL", "_", "TERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "TERM_SESSION_ID", "COLORTERM", "COLUMNS", "LINES"}

// Shell is the user's login shell: $SHELL, else the user record's, else
// /bin/zsh.
func Shell() string {
	if sh := os.Getenv("SHELL"); filepath.IsAbs(sh) {
		return sh
	}
	if sh := recordShell(); sh != "" {
		return sh
	}
	return "/bin/zsh"
}

// recordShell is the login shell in the user's directory record (macOS).
func recordShell() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	u, err := user.Current()
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/dscl", ".", "-read", "/Users/"+u.Username, "UserShell").Output()
	if err != nil {
		return ""
	}
	// "UserShell: /bin/zsh"
	_, sh, _ := strings.Cut(strings.TrimSpace(string(out)), ":")
	if sh = strings.TrimSpace(sh); filepath.IsAbs(sh) {
		return sh
	}
	return ""
}

// Read runs shell as a login, interactive shell with no input and returns
// the environment it prints.
func Read(ctx context.Context, shell string) (map[string]string, error) {
	cmd := exec.CommandContext(ctx, shell, "-l", "-i", "-c", "echo "+marker+"; env -0")
	cmd.Stdin = nil                        // /dev/null
	cmd.WaitDelay = 200 * time.Millisecond // a background child holding stdout open
	out, err := cmd.Output()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, fmt.Errorf("%s: %w", shell, ctxErr)
	}
	// Startup files can leave an interactive shell exiting non-zero after
	// it printed the environment: the output decides.
	env, perr := parse(out)
	if perr != nil {
		return nil, fmt.Errorf("%s: %w", shell, errors.Join(perr, err))
	}
	return env, nil
}

// parse reads env -0's NUL-terminated NAME=value entries after the marker
// line.
func parse(out []byte) (map[string]string, error) {
	i := bytes.Index(out, []byte(marker+"\n"))
	if i < 0 {
		return nil, errors.New("no environment printed")
	}
	out = out[i+len(marker)+1:]
	env := map[string]string{}
	for {
		entry, rest, ok := bytes.Cut(out, []byte{0})
		if !ok {
			break // an unterminated tail is not env's
		}
		out = rest
		if name, value, ok := strings.Cut(string(entry), "="); ok && name != "" {
			env[name] = value
		}
	}
	if len(env) == 0 {
		return nil, errors.New("empty environment")
	}
	return env, nil
}

// Changes is what of env differs from the current environment (lookup),
// without the variables that describe the shell or terminal.
func Changes(env map[string]string, lookup func(string) (string, bool)) map[string]string {
	out := map[string]string{}
	for name, value := range env {
		if slices.Contains(skipped, name) {
			continue
		}
		if cur, ok := lookup(name); ok && cur == value {
			continue
		}
		out[name] = value
	}
	return out
}

// ToolDirs are the folders installers put programs in, which an app
// started from the Dock may not have on its PATH, in the order they are
// searched: Go's ($GOBIN, each $GOPATH's bin, ~/go/bin), npm's global
// prefix (~/.npm-global/bin), Homebrew's, cargo's and pipx's
// (~/.local/bin). getenv reads GOBIN and GOPATH; home may be "".
func ToolDirs(home string, getenv func(string) string) []string {
	var dirs []string
	if gobin := getenv("GOBIN"); gobin != "" {
		dirs = append(dirs, gobin)
	}
	for _, root := range filepath.SplitList(getenv("GOPATH")) {
		dirs = append(dirs, filepath.Join(root, "bin"))
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, "go", "bin"), filepath.Join(home, ".npm-global", "bin"))
	}
	if runtime.GOOS != "windows" {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".cargo", "bin"), filepath.Join(home, ".local", "bin"))
	}
	return dirs
}

// FallbackPath is path with ToolDirs appended where missing.
func FallbackPath(path, home string, getenv func(string) string) string {
	dirs := filepath.SplitList(path)
	for _, d := range ToolDirs(home, getenv) {
		if !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return strings.Join(dirs, string(filepath.ListSeparator))
}

// Import sets the process's environment from shell's (see Read), bounded
// by Timeout. When the shell fails or takes too long the environment
// stays, with FallbackPath's folders added to PATH, and the error says
// why.
func Import(shell string) error { return importWithin(shell, Timeout) }

func importWithin(shell string, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	env, err := Read(ctx, shell)
	if err != nil {
		home, _ := os.UserHomeDir()
		return errors.Join(err, os.Setenv("PATH", FallbackPath(os.Getenv("PATH"), home, os.Getenv)))
	}
	var errs []error
	for name, value := range Changes(env, os.LookupEnv) {
		errs = append(errs, os.Setenv(name, value))
	}
	return errors.Join(errs...)
}
