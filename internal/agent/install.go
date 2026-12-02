package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Environment variables Penne sets in its terminals: where hooks report,
// and which terminal is reporting. A shell that outlives Penne (a zmx
// session) also gets EnvHookFile, a file the running Penne keeps both in
// (WriteHookFile): its environment still names the Penne that started it.
const (
	EnvHookURL  = "PENNE_HOOK_URL"
	EnvTerminal = "PENNE_TERMINAL"
	EnvHookFile = "PENNE_HOOK_FILE"
)

// HookCommand is the hook Penne adds to Claude Code: it posts the event to
// Penne's receiver when run inside a Penne terminal, and does nothing
// anywhere else. It always succeeds, so a closed Penne never gets in the
// agent's way.
const HookCommand = `u="$` + EnvHookURL + `" t="$` + EnvTerminal + `"; [ -r "$` + EnvHookFile + `" ] && { read -r u; read -r t; } < "$` + EnvHookFile + `"; ` +
	`[ -n "$u" ] && curl -s -m 2 -o /dev/null -H 'Content-Type: application/json' -H "` + HeaderTerminal + `: $t" --data-binary @- "$u"; exit 0`

// WriteHookFile keeps at path (EnvHookFile) where a terminal's hooks report
// now: the receiver's url and the terminal's id, readable by the user alone
// (the url is the receiver's key).
func WriteHookFile(path, url string, terminal int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hook-*")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(tmp, "%s\n%d\n", url, terminal)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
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
	return installed(path, HookEvents, HookCommand)
}

// installed is Installed for the given events: all when each has Penne's
// hook as command is now (an older Penne's is outdated).
func installed(path string, events []string, command string) (some, all bool, err error) {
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
		if !hasCommand(hooks[ev], command) {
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
func Install(path string) error { return install(path, HookEvents, hookGroup(), HookCommand) }

// install is Install for the given events, adding group (which runs
// command) to each; an older Penne's hook is replaced.
func install(path string, events []string, group map[string]any, command string) error {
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
		if hasCommand(hooks[ev], command) {
			continue
		}
		gs, _ := hooks[ev].([]any)
		if hooks[ev] != nil && gs == nil {
			return fmt.Errorf("the settings' %s hooks are not a list", ev)
		}
		hooks[ev] = append(withoutOurs(gs), group) // an older Penne's goes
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
	} else if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".settings-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
