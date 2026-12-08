// Package zmx runs terminals as zmx sessions (github.com/neurosnap/zmx):
// a shell lives in a session that outlasts the program showing it, so it
// survives a relaunch and any other terminal can attach to it.
package zmx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Prefix starts every session name Penne makes.
const Prefix = "penne-"

// Owned reports a session Penne made (named with Prefix): one Penne may
// end. Any other was made elsewhere and is only attached to.
func Owned(name string) bool { return strings.HasPrefix(name, Prefix) }

// Path is the zmx program on PATH, or "" when it is not installed.
func Path() string {
	p, err := exec.LookPath("zmx")
	if err != nil {
		return ""
	}
	return p
}

// NewName is a fresh session name: Prefix, the project's folder name (only
// letters, digits, '-' and '_'), and a random suffix.
func NewName(project string) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return Prefix + clean(project) + "-" + hex.EncodeToString(b[:])
}

// Argv attaches to session name, creating it running cmd (a shell) when it
// does not exist; labels mark it as Penne's and its project's.
func Argv(zmx, name, project string, cmd []string) []string {
	argv := []string{zmx, "attach", "--labels", "app=penne project=" + clean(project), name}
	return append(argv, cmd...)
}

// Session is a running session as zmx lists it.
type Session struct {
	Name    string
	Pid     int    // its process; a shell's ancestors include it
	Dir     string // the directory it reports ("": none)
	Clients int    // the terminals attached to it now
}

// List is zmx's sessions by name (ended ones left out).
func List(ctx context.Context, zmx string) (map[string]Session, error) {
	out, err := exec.CommandContext(ctx, zmx, "list").Output()
	if err != nil {
		return nil, err
	}
	return parseList(string(out)), nil
}

// parseList reads `zmx list`: a session a line, tab-separated key=value
// fields.
func parseList(out string) map[string]Session {
	sessions := map[string]Session{}
	for _, line := range strings.Split(out, "\n") {
		var s Session
		ended := false
		for _, field := range strings.Split(strings.TrimSpace(line), "\t") {
			k, v, ok := strings.Cut(field, "=")
			if !ok {
				continue
			}
			switch k {
			case "name":
				s.Name = v
			case "pid":
				s.Pid, _ = strconv.Atoi(v)
			case "clients":
				s.Clients, _ = strconv.Atoi(v)
			case "cwd":
				s.Dir = fileURLPath(v)
			case "ended":
				ended = v != ""
			}
		}
		if s.Name != "" && !ended {
			sessions[s.Name] = s
		}
	}
	return sessions
}

// KillUnshared ends session name unless a terminal is still attached to
// it (one elsewhere, after Penne's own has let go): a shared shell is
// left running. It reports whether it ended it.
func KillUnshared(zmx, name string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sessions, err := List(ctx, zmx)
	if err != nil {
		return false, err
	}
	s, ok := sessions[name]
	if !ok {
		return false, nil // already gone
	}
	if s.Clients > 0 {
		return false, nil
	}
	return true, Kill(zmx, name)
}

// Kill ends session name and its shell, giving zmx a few seconds.
func Kill(zmx, name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, zmx, "kill", name).Run()
}

// fileURLPath is a file:// URL's path (file://host/path → /path).
func fileURLPath(u string) string {
	rest, ok := strings.CutPrefix(u, "file://")
	if !ok {
		return u
	}
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		return rest[i:]
	}
	return ""
}

func clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "project"
	}
	return b.String()
}
