package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/lunguini/penne/internal/workspace"
)

// Environment variables Penne sets in its terminals: where hooks report,
// and which terminal is reporting. A shell that outlives Penne (a zmx
// session) also gets EnvHookFile, a file the running Penne keeps both in
// (WriteHookFile): its environment still names the Penne that started it.
const (
	EnvHookURL  = "PENNE_HOOK_URL"
	EnvTerminal = "PENNE_TERMINAL"
	EnvHookFile = "PENNE_HOOK_FILE"
	// EnvHookKey is what a waiting hook knows Penne's answer by. The hook
	// compares it and never sends it (see hold.go).
	EnvHookKey = "PENNE_HOOK_KEY"
)

// WindowID names the Penne window whose hooks report to url, for a command
// run in one of its terminals to say where it is from: a hash, so the URL
// (whoever has it can report) is not handed around. "" for no URL.
func WindowID(url string) string {
	if url == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("penne window\n" + url))
	return hex.EncodeToString(sum[:16])
}

// WindowOf is the WindowID of the terminal a process with this environment
// runs in: the hook file's Penne when there is one, as the hooks read it.
func WindowOf(getenv func(string) string) string {
	url := getenv(EnvHookURL)
	if file := getenv(EnvHookFile); file != "" {
		if b, err := os.ReadFile(file); err == nil {
			url, _, _ = strings.Cut(string(b), "\n")
		}
	}
	return WindowID(url)
}

// HookCommand is the hook Penne adds to Claude Code: it posts the event to
// Penne's receiver when run inside a Penne terminal, and does nothing
// anywhere else. It always succeeds, so a closed Penne never gets in the
// agent's way.
const HookCommand = `u="$` + EnvHookURL + `" t="$` + EnvTerminal + `"; [ -r "$` + EnvHookFile + `" ] && { read -r u; read -r t; } < "$` + EnvHookFile + `"; ` +
	`[ -n "$u" ] && curl -s -m 2 -o /dev/null -H 'Content-Type: application/json' -H "` + HeaderTerminal + `: $t" --data-binary @- "$u"; exit 0`

// WaitingHookCommand is the hook for Claude Code's PermissionRequest: it
// reports as HookCommand does and, when Penne says it will answer, waits
// for the user's decision and prints it. It never waits for a Penne that
// did not say so within two seconds, prints nothing that does not carry
// Penne's key, and always succeeds, so without an answer Claude Code's own
// dialog stands.
const WaitingHookCommand = `u="$` + EnvHookURL + `" t="$` + EnvTerminal + `" k="$` + EnvHookKey + `"; ` +
	`[ -r "$` + EnvHookFile + `" ] && { read -r u; read -r t; read -r k; } < "$` + EnvHookFile + `"; ` +
	`[ -n "$u" ] || exit 0; ` +
	`a=$(curl -s -m 2 --noproxy '*' -H 'Content-Type: application/json' -H "` + HeaderTerminal + `: $t" -H "` + HeaderEntrypoint + `: $CLAUDE_CODE_ENTRYPOINT" --data-binary @- "$u"); ` +
	`[ -n "$k" ] && [ "${a%%:*}" = "$k" ] || exit 0; ` +
	`a=$(curl -s -m 3500 --noproxy '*' "$u/${a#*:}"); ` +
	`[ "${a%%:*}" = "$k" ] && printf %s "${a#*:}"; exit 0`

// waitingHookSeconds is longer than Penne holds a hook (holdFor) and than
// the command waits, so that each ends by itself.
const waitingHookSeconds = 3600

// WriteHookFile keeps at path (EnvHookFile) where a terminal's hooks report
// now: the receiver's url, the terminal's id and the key Penne's answers
// carry, readable by the user alone (the url is what lets a report in).
func WriteHookFile(path, url string, terminal int, key string) error {
	err := workspace.WriteAtomic(path, fmt.Appendf(nil, "%s\n%d\n%s\n", url, terminal, key), 0o600, 0o700)
	if err != nil {
		_ = os.Remove(path) // no older Penne's url left to report to
	}
	return err
}

// HookEvents are the Claude Code events Penne listens to.
var HookEvents = []string{
	"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PostToolUseFailure",
	"PermissionRequest", "Notification", "Stop", "StopFailure", "SessionEnd",
	"SubagentStart", "SubagentStop",
}

// SettingsPath is the user's Claude Code settings file.
func SettingsPath() (string, error) { return AdapterOf(Claude).SettingsPath() }

// ours reports a hook command Penne added.
func ours(cmd string) bool { return strings.Contains(cmd, "$"+EnvHookURL) }

// Installed reports whether the settings at path have Penne's hook, and
// whether for every event (an older Penne's has fewer).
func Installed(path string) (some, all bool, err error) {
	return AdapterOf(Claude).Installed(path)
}

// installed is Installed for the given events: all when each has Penne's
// hook as command says it is now (an older Penne's is outdated).
func installed(path string, events []string, command func(event string) string) (some, all bool, err error) {
	s, err := readSettings(path)
	if err != nil {
		return false, false, err
	}
	hooks, _ := s["hooks"].(map[string]any)
	all = true
	for _, ev := range events {
		if hasOurs(hooks[ev]) {
			some = true
		}
		if !hasCommand(hooks[ev], command(ev)) {
			all = false
		}
	}
	return some, all, nil
}

func hasOurs(groups any) bool { return hasHook(groups, ours) }

// hasCommand reports Penne's hook as command is now among groups.
func hasCommand(groups any, command string) bool {
	return hasHook(groups, func(c string) bool { return c == command })
}

func hasHook(groups any, match func(string) bool) bool {
	gs, _ := groups.([]any)
	for _, g := range gs {
		gm, _ := g.(map[string]any)
		hs, _ := gm["hooks"].([]any)
		for _, h := range hs {
			hm, _ := h.(map[string]any)
			if c, _ := hm["command"].(string); match(c) {
				return true
			}
		}
	}
	return false
}

// Install adds Penne's hook to the settings at path for every event that
// lacks it, keeping everything else. The file's previous version is kept
// beside it (.penne-backup); a file that is not valid JSON is left alone.
func Install(path string) error { return AdapterOf(Claude).Install(path) }

// install is Install for the given events, adding to each its group (which
// runs its command); an older Penne's hook is replaced.
func install(path string, events []string, group func(event string) map[string]any, command func(event string) string) error {
	s, err := readSettings(path)
	if err != nil {
		return err
	}

	hooks, ok := s["hooks"].(map[string]any)
	if !ok {
		if s["hooks"] != nil {
			return errors.New("the settings' hooks are not an object")
		}
		hooks = map[string]any{}
		s["hooks"] = hooks
	}
	for _, ev := range events {
		if hasCommand(hooks[ev], command(ev)) {
			continue
		}
		gs, _ := hooks[ev].([]any)
		if hooks[ev] != nil && gs == nil {
			return fmt.Errorf("the settings' %s hooks are not a list", ev)
		}
		hooks[ev] = append(withoutOurs(gs), group(ev)) // an older Penne's goes
	}
	return writeSettings(path, s)
}

// Uninstall removes Penne's hook from the settings at path, and groups and
// events it leaves empty.
func Uninstall(path string) error {
	s, err := readSettings(path)
	if err != nil {
		return err
	}
	hooks, _ := s["hooks"].(map[string]any)
	if hooks == nil {
		return nil
	}
	for ev, groups := range hooks {
		gs, ok := groups.([]any)
		if !ok {
			continue
		}
		keep := withoutOurs(gs)
		if len(keep) == 0 {
			delete(hooks, ev)
		} else {
			hooks[ev] = keep
		}
	}
	if len(hooks) == 0 {
		delete(s, "hooks")
	}
	return writeSettings(path, s)
}

// withoutOurs is groups with Penne's hooks taken out, and the groups that
// held nothing else.
func withoutOurs(groups []any) []any {
	var keep []any
	for _, g := range groups {
		gm, ok := g.(map[string]any)
		if !ok {
			keep = append(keep, g)
			continue
		}
		hs, _ := gm["hooks"].([]any)
		var left []any
		for _, h := range hs {
			hm, _ := h.(map[string]any)
			if c, _ := hm["command"].(string); !ours(c) {
				left = append(left, h)
			}
		}
		if len(left) > 0 || hs == nil {
			gm["hooks"] = left
			keep = append(keep, gm)
		}
	}
	return keep
}

// hasAnyOurs reports whether the settings at path have Penne's hook for
// any event.
func hasAnyOurs(path string) (bool, error) {
	s, err := readSettings(path)
	if err != nil {
		return false, err
	}
	hooks, _ := s["hooks"].(map[string]any)
	for _, groups := range hooks {
		if hasOurs(groups) {
			return true, nil
		}
	}
	return false, nil
}

// readSettings reads a settings file; a missing one is empty.
func readSettings(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	s := map[string]any{}
	if len(bytes.TrimSpace(b)) == 0 {
		return s, nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber() // as written: large integers keep every digit
	err = dec.Decode(&s)
	if err == nil {
		if _, more := dec.Token(); more != io.EOF {
			err = errors.New("more follows the settings")
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%s is not valid JSON, so Penne left it alone: %w", filepath.Base(path), err)
	}
	return s, nil
}

// writeSettings replaces the file at path (what it links to, for a link)
// with s (indented JSON), keeping the file's mode, and its version without
// Penne's hook as path.penne-backup. The replacement is atomic (a rename).
func writeSettings(path string, s map[string]any) error {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(s); err != nil {
		return err
	}
	b := out.Bytes()
	hooked, err := hasAnyOurs(path)
	if err != nil {
		return err
	}
	backup := path + ".penne-backup"
	if _, err := os.Lstat(path); err == nil {
		if path, err = filepath.EvalSymlinks(path); err != nil {
			return err // a link to nothing: not Penne's to replace
		}
	}
	mode := fs.FileMode(0o644)
	if old, err := os.ReadFile(path); err == nil {
		if fi, err := os.Stat(path); err == nil {
			mode = fi.Mode().Perm()
		}
		if !hooked {
			if err := os.WriteFile(backup, old, mode); err != nil {
				return err
			}
		}
	}
	return workspace.WriteAtomic(path, b, mode, 0o755)
}
