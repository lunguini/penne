package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/testgit"
	"github.com/lunguini/penne/internal/workspace"
	"github.com/lunguini/penne/internal/zmx"
)

const (
	defaultAppRandomSeed  int64 = 20261224
	defaultAppRandomSteps int   = 96
	maxAppRandomSteps     int   = 1_000_000
	maxAppRandomTerminals int   = 4
)

type appRandomKind uint8

const (
	appRandomEvents appRandomKind = iota
	appRandomText
	appRandomMouse
	appRandomResize
	appRandomDiskChange
	appRandomLateClose
	appRandomSettle
)

type appRandomAction struct {
	kind   appRandomKind
	events []flatte.Event
	text   string
	path   string
	width  int
	height int
	x      int
	y      int
	x2     int
	y2     int
	button flatte.MouseButton
	mod    flatte.Mod
	wheel  float64
	drag   bool
	hover  bool
}

type appRandomResult struct {
	failure  string
	actions  []appRandomAction
	events   int
	scripted int
}

// TestRandomAppInputs runs a short deterministic app-level random walk in
// every normal test run. Set PENNE_APP_RANDOM_DURATION to a duration and
// PENNE_APP_RANDOM_SEED to an integer to run a long, reproducible walk.
func TestRandomAppInputs(t *testing.T) {
	seed := defaultAppRandomSeed
	if raw := os.Getenv("PENNE_APP_RANDOM_SEED"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 0, 64)
		if err != nil {
			t.Fatalf("PENNE_APP_RANDOM_SEED %q: %v", raw, err)
		}
		seed = parsed
	}
	duration := time.Duration(0)
	if raw := os.Getenv("PENNE_APP_RANDOM_DURATION"); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed <= 0 {
			t.Fatalf("PENNE_APP_RANDOM_DURATION %q must be a positive Go duration", raw)
		}
		duration = parsed
	}
	steps := defaultAppRandomSteps
	if duration > 0 {
		steps = maxAppRandomSteps
	}

	result := runRandomApp(t, seed, nil, steps, duration)
	if result.failure != "" {
		t.Logf("random app failure (seed %d, %d driver events), before minimizing: %q", seed, result.events, result.failure)
		minimized := minimizeAppRandomActions(t, seed, result.actions)
		t.Fatalf("random app failure (seed %d, %d driver events): %s\nminimized Go sequence (paste into a test in package app):\nseed := int64(%d)\nsteps := []appRandomAction{\n%s}\nresult := runRandomApp(t, seed, steps, len(steps), 0)\nif result.failure != \"\" { t.Fatal(result.failure) }", seed, result.events, result.failure, seed, formatAppRandomActions(minimized))
	}
	t.Logf("random app run seed=%d scripted-actions=%d random-actions=%d driver-events=%d duration=%s", seed, result.scripted, len(result.actions), result.events, duration)
}

// runRandomApp starts a new isolated workspace, exercises every registered
// command menu item and binding, then runs the supplied sequence or generates
// one from seed until steps or duration is reached.
func runRandomApp(tb testing.TB, seed int64, actions []appRandomAction, steps int, duration time.Duration) (result appRandomResult) {
	defer func() {
		if p := recover(); p != nil {
			result.failure = fmt.Sprintf("panic: %v\n%s", p, debug.Stack())
		}
	}()

	root := tb.TempDir()
	home := filepath.Join(root, ".test-home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		result.failure = "create isolated HOME: " + err.Error()
		return result
	}
	tb.Setenv("HOME", home)
	tb.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	tb.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	tb.Setenv("GIT_TERMINAL_PROMPT", "0")
	tb.Setenv("GIT_PAGER", "cat")
	tb.Setenv("GIT_ALLOW_PROTOCOL", "file")
	if err := appRandomWorkspace(root); err != nil {
		result.failure = "build isolated workspace: " + err.Error()
		return result
	}

	var caught []string
	var saveViolations []string
	sessions := []agent.Listed{
		{SessionID: "fake-agent-a", Cwd: root, Name: "fixture working", Pid: 81001, Status: "busy", State: "working", StartedAt: 1},
		{SessionID: "fake-agent-b", Cwd: root, Name: "fixture waiting", Pid: 81002, Status: "waiting", WaitingFor: "approval", State: "blocked", StartedAt: 2},
		{SessionID: "fake-agent-c", Cwd: root, Name: "fixture idle", Pid: 81003, Status: "idle", State: "done", StartedAt: 3},
	}
	option := func(d *deps) {
		d.configPath = func() (string, error) { return filepath.Join(root, ".test-state", "settings.json"), nil }
		d.stateDir = func() (string, error) { return filepath.Join(root, ".test-state"), nil }
		d.settingsPath = func() (string, error) { return filepath.Join(root, ".test-state", "claude.json"), nil }
		d.agentHooksPath = func(k agent.Kind) (string, error) {
			return filepath.Join(root, ".test-state", string(k)+"-hooks.json"), nil
		}
		d.panicLogDir = func() (string, error) { return filepath.Join(root, ".test-state", "logs"), nil }
		d.extensionsDir = func() (string, error) { return filepath.Join(root, ".test-extensions"), nil }
		d.homeDir = func() (string, error) { return home, nil }
		d.panicked = func(p flatte.Panic) { caught = append(caught, fmt.Sprintf("%v\n%s", p, p.Stack)) }
		d.startTerm = func([]string, string, []string, int, int, *term.Queue) (term.Process, error) {
			return nil, errors.New("random app test: terminal process disabled")
		}
		d.zmxPath = func() string { return "" }
		d.listSessions = func(context.Context, string) (map[string]zmx.Session, error) {
			return map[string]zmx.Session{}, nil
		}
		d.killSession = func(string, string) (bool, error) { return false, nil }
		d.listAgents = func(context.Context, string) ([]agent.Listed, error) {
			return append([]agent.Listed(nil), sessions...), nil
		}
		d.findProgram = func(name string) bool { return name == "claude" }
		d.processParents = func(context.Context) map[int]int { return nil }
		d.fetchMarkdownImage = func(context.Context, string) (image.Image, error) {
			return nil, errors.New("random app test: remote images disabled")
		}
		d.openURL, d.revealPath = nil, nil
		d.openVSX, d.lspInstalls = nil, nil
		d.lspServer = func(string) (lsp.Server, bool) { return lsp.Server{}, false }
		d.lspFind = func(string) (string, bool) { return "", false }
		d.lint = func(context.Context, string, string, ...string) ([]byte, error) {
			return nil, errors.New("random app test: external linters disabled")
		}
		d.newWorktree = func(context.Context, string) (string, string, error) {
			return "", "", errors.New("random app test: worktrees disabled")
		}
	}
	s := testState(tb, root, option)
	baseSave := s.deps.savePath
	s.deps.savePath = func(path, contents string, version workspace.Version, target workspace.FileTarget) (workspace.Saved, error) {
		clean := ""
		for rel, f := range s.files {
			if realPath(filepath.Join(root, filepath.FromSlash(rel))) == realPath(path) && f.ready() && !f.doc.Dirty() {
				clean = rel
				break
			}
		}
		was, readErr := os.ReadFile(path)
		saved, err := baseSave(path, contents, version, target)
		// A change across files (Revert, Undo, Replace All) writes them as they are asked to be.
		change := bytes.Contains(debug.Stack(), []byte("app.diskWriter."))
		if clean != "" && !change && err == nil && readErr == nil && string(was) != contents {
			saveViolations = append(saveViolations, clean) // writing the same text again is no harm
		}
		return saved, err
	}

	d := flatest.StartWith(App(s), flatest.Options{Width: 80, Height: 24, Graphical: true})
	defer func() {
		d.Close()
		closed := make(map[*term.Screen]bool)
		for _, tm := range s.terms.list {
			if tm != nil && tm.screen != nil && !closed[tm.screen] {
				closed[tm.screen] = true
				tm.screen.Close()
			}
		}
	}()
	width, height := 80, 24
	var lastFrame flatte.Frame
	var lastPanes string
	check := func(where string) error {
		if len(caught) > 0 {
			return fmt.Errorf("caught app panic after %s: %s", where, caught[0])
		}
		if len(saveViolations) > 0 {
			return fmt.Errorf("a save changed file %q, which had no edits, after %s", saveViolations[0], where)
		}
		currentPanes := appRandomPaneState(s)
		if err := appRandomInvariants(s, lastFrame, width, height, where); err != nil {
			return fmt.Errorf("%w; panes before: %s; after: %s", err, lastPanes, currentPanes)
		}
		lastPanes = currentPanes
		return nil
	}
	send := func(ev flatte.Event, where string) error {
		beforePath, beforeText, hadBefore := appRandomCurrentText(s)
		var frame flatte.Frame
		if size, ok := ev.(flatte.ResizeEvent); ok {
			width, height = size.Width, size.Height
			frame = d.Resize(size.Width, size.Height)
		} else {
			frame = d.Send(ev)
		}
		lastFrame = frame
		result.events++
		if err := check(where); err != nil {
			return err
		}
		if hadBefore && s.currentFile().ready() && s.currentFile().path == beforePath && s.currentFile().doc.Text().String() != beforeText && s.activeOverlay() == overlayNone {
			if err := appRandomUndoRedo(d, s, beforePath, check, &lastFrame, &result.events); err != nil {
				return fmt.Errorf("undo/redo after %s: %w", where, err)
			}
		}
		return nil
	}
	answerDialogs := func(where string) error {
		for {
			_, ok := d.Dialog()
			if !ok {
				return nil
			}
			var p string
			lastFrame, p = appRandomFrameCall(func() flatte.Frame { return d.Answer(flatte.DialogResult{}) })
			if p != "" {
				return fmt.Errorf("panic cancelling dialog after %s: %s", where, p)
			}
			result.events++
			if err := check(where + " dialog cancellation"); err != nil {
				return err
			}
		}
	}
	step := func(a appRandomAction, label string) error {
		// One that something off the loop asked for is before all else, as in
		// a window.
		if err := answerDialogs("before " + label); err != nil {
			return err
		}
		switch a.kind {
		case appRandomEvents:
			for i, ev := range a.events {
				if err := send(ev, fmt.Sprintf("%s event %d/%d", label, i+1, len(a.events))); err != nil {
					return err
				}
				if err := answerDialogs(label); err != nil {
					return err
				}
			}
		case appRandomText:
			events := appRandomTextEvents(a.text)
			for i, ev := range events {
				if err := send(ev, fmt.Sprintf("%s key %d/%d", label, i+1, len(events))); err != nil {
					return err
				}
				if err := answerDialogs(label); err != nil {
					return err
				}
			}
		case appRandomMouse:
			if err := dispatchRandomMouse(d, a, send); err != nil {
				return fmt.Errorf("%s: %w", label, err)
			}
		case appRandomResize:
			if err := send(flatte.ResizeEvent{Width: a.width, Height: a.height}, label); err != nil {
				return err
			}
		case appRandomDiskChange:
			path, err := appRandomPath(root, a.path)
			if err != nil {
				return err
			}
			// The app may have renamed or trashed its folder meanwhile.
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return fmt.Errorf("change fixture file %q: %w", a.path, err)
			}
			if err := os.WriteFile(path, []byte(a.text), 0o644); err != nil {
				return fmt.Errorf("change fixture file %q: %w", a.path, err)
			}
			var p string
			lastFrame, p = appRandomFrameCall(func() flatte.Frame { return d.Advance(3 * time.Second) })
			result.events++
			if p != "" {
				return fmt.Errorf("panic while landing disk change: %s", p)
			}
			if err := check(label + " disk change"); err != nil {
				return err
			}
		case appRandomLateClose:
			path, err := appRandomPath(root, a.path)
			if err != nil {
				return err
			}
			if err := os.WriteFile(path, []byte(a.text), 0o644); err != nil {
				return fmt.Errorf("write late-load fixture %q: %w", a.path, err)
			}
			if err := send(flatte.MenuEvent{ID: mOpen}, label+" open"); err != nil {
				return err
			}
			dialog, ok := d.Dialog()
			if !ok || dialog.Open == nil {
				return fmt.Errorf("Open did not request the isolated file dialog (another is up: %v %+v; overlay %d, notice %q)", ok, dialog.Alert, d.State().activeOverlay(), d.State().notice)
			}
			var p string
			lastFrame, p = appRandomFrameCall(func() flatte.Frame { return d.Answer(flatte.DialogResult{Paths: []string{path}}) })
			if p != "" {
				return fmt.Errorf("panic choosing late-load file: %s", p)
			}
			result.events++
			if err := check(label + " chosen file"); err != nil {
				return err
			}
			if err := send(flatte.MenuEvent{ID: mCloseTab}, label+" close before load"); err != nil {
				return err
			}
			if appRandomTabOpen(s, root, path) {
				return fmt.Errorf("late-load tab %q stayed open before its async result landed", a.path)
			}
			lastFrame, p = appRandomFrameCall(d.Settle)
			if p != "" {
				return fmt.Errorf("panic landing closed-tab load: %s", p)
			}
			result.events++
			if err := check(label + " late load"); err != nil {
				return err
			}
		case appRandomSettle:
			var p string
			lastFrame, p = appRandomFrameCall(d.Settle)
			if p != "" {
				return fmt.Errorf("panic settling async results: %s", p)
			}
			result.events++
			if err := check(label + " async settle"); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown random action kind %d", a.kind)
		}
		if s.activeOverlay() != overlayNone {
			before := s.activeOverlay()
			for range 4 { // a context menu open over it, from a click before, takes one for each of its levels
				if s.activeOverlay() == overlayNone {
					break
				}
				if err := send(key(flatte.KeyEscape), label+" Escape active overlay"); err != nil {
					return err
				}
			}
			if s.activeOverlay() != overlayNone {
				return fmt.Errorf("overlay %v: %v open after Escape from %s", before, s.activeOverlay(), label)
			}
		}
		if err := answerDialogs(label); err != nil {
			return err
		}
		if len(s.terms.list) <= maxAppRandomTerminals {
			return nil
		}
		for len(s.terms.list) > maxAppRandomTerminals { // each holds a screen's memory
			s.closeTerminal(0, true)
		}
		var p string
		if lastFrame, p = appRandomFrameCall(d.Settle); p != "" {
			return fmt.Errorf("panic closing a terminal after %s: %s", label, p)
		}
		return check(label + " terminal closed")
	}

	lastFrame, result.failure = appRandomFrameCall(d.Settle)
	if result.failure != "" {
		result.failure = "panic at initial settle: " + result.failure
		return result
	}
	result.events++
	if err := check("initial settle"); err != nil {
		result.failure = err.Error()
		return result
	}
	for _, rel := range []string{"main.go", "README.md", "empty.txt", "binary.bin", "conflict.txt", "stash.txt", "Card.vue", "view.tsx"} {
		path, err := appRandomPath(root, rel)
		if err != nil {
			result.failure = err.Error()
			return result
		}
		if err := send(flatte.MenuEvent{ID: mOpen}, "open "+rel); err != nil {
			result.failure = err.Error()
			return result
		}
		// The dialog result is host input, kept synthetic by flatest.
		if _, ok := d.Dialog(); !ok {
			result.failure = "Open did not request a fixture file dialog for " + rel
			return result
		}
		lastFrame, result.failure = appRandomFrameCall(func() flatte.Frame { return d.Answer(flatte.DialogResult{Paths: []string{path}}) })
		if result.failure != "" {
			result.failure = "panic opening fixture " + rel + ": " + result.failure
			return result
		}
		result.events++
		if err := check("choose fixture " + rel); err != nil {
			result.failure = err.Error()
			return result
		}
		lastFrame, result.failure = appRandomFrameCall(d.Settle)
		if result.failure != "" {
			result.failure = "panic loading fixture " + rel + ": " + result.failure
			return result
		}
		result.events++
		if err := check("open fixture " + rel); err != nil {
			result.failure = err.Error()
			return result
		}
	}
	for _, size := range []flatte.ResizeEvent{{Width: 20, Height: 5}, {Width: 250, Height: 80}, {Width: 20, Height: 5}} {
		if err := send(size, fmt.Sprintf("required resize %dx%d", size.Width, size.Height)); err != nil {
			result.failure = err.Error()
			return result
		}
	}

	// Each registered action is called from a menu event and each current
	// binding is delivered as the actual key sequence used by the app.
	for _, c := range commands {
		if c.id == mQuit {
			continue
		}
		a := appRandomAction{kind: appRandomEvents, events: []flatte.Event{flatte.MenuEvent{ID: c.id}}}
		if err := step(a, "menu command "+c.id); err != nil {
			result.failure = err.Error()
			result.actions = append(result.actions, a)
			return result
		}
	}
	for _, c := range commands {
		if c.id == mQuit {
			continue
		}
		for _, binding := range s.bindings(c.id) {
			events := []flatte.Event{binding.first}
			if binding.two() {
				events = append(events, binding.then)
			}
			a := appRandomAction{kind: appRandomEvents, events: events}
			if err := step(a, "binding "+c.id+" "+binding.format()); err != nil {
				result.failure = err.Error()
				result.actions = append(result.actions, a)
				return result
			}
		}
	}
	if err := check("registered command coverage"); err != nil {
		result.failure = err.Error()
		return result
	}
	for i, a := range appRandomPrelude(seed, d, s) {
		result.scripted++
		if err := step(a, fmt.Sprintf("required input %d %s", i, appRandomActionCode(a))); err != nil {
			result.failure = err.Error()
			return result
		}
	}

	rng := rand.New(rand.NewSource(seed))
	if duration > 0 {
		deadline := time.Now().Add(duration)
		for len(result.actions) < steps && time.Now().Before(deadline) {
			a := nextAppRandomAction(rng, d, root, len(result.actions), s)
			result.actions = append(result.actions, a)
			if err := step(a, fmt.Sprintf("seed %d action %d %s", seed, len(result.actions)-1, appRandomActionCode(a))); err != nil {
				result.failure = err.Error()
				return result
			}
		}
	} else if actions == nil {
		for range steps {
			a := nextAppRandomAction(rng, d, root, len(result.actions), s)
			result.actions = append(result.actions, a)
			if err := step(a, fmt.Sprintf("seed %d action %d %s", seed, len(result.actions)-1, appRandomActionCode(a))); err != nil {
				result.failure = err.Error()
				return result
			}
		}
	} else {
		for i, a := range actions {
			result.actions = append(result.actions, a)
			if err := step(a, fmt.Sprintf("replay seed %d action %d %s", seed, i, appRandomActionCode(a))); err != nil {
				result.failure = err.Error()
				return result
			}
		}
	}
	if err := send(flatte.ResizeEvent{Width: 80, Height: 24}, "resize after command coverage"); err != nil {
		result.failure = err.Error()
		return result
	}
	for _, binding := range s.bindings(mQuit) {
		events := []flatte.Event{binding.first}
		if binding.two() {
			events = append(events, binding.then)
		}
		if err := step(appRandomAction{kind: appRandomEvents, events: events}, "binding "+mQuit+" "+binding.format()); err != nil {
			result.failure = err.Error()
			return result
		}
	}
	if err := step(appRandomAction{kind: appRandomEvents, events: []flatte.Event{flatte.MenuEvent{ID: mQuit}}}, "menu command "+mQuit); err != nil {
		result.failure = err.Error()
		return result
	}
	lastFrame, result.failure = appRandomFrameCall(d.Settle)
	if result.failure != "" {
		result.failure = "panic at final settle: " + result.failure
		return result
	}
	result.events++
	if err := check("final settle"); err != nil {
		result.failure = err.Error()
		return result
	}
	return result
}

func appRandomWorkspace(root string) error {
	files := map[string][]byte{
		"main.go":       []byte("package main\n\nfunc main() { println(\"seed\") }\n"),
		"README.md":     []byte("# Fixture λ\n\n| 名前 | Value |\n| --- | ---: |\n| 猫 | 42 |\n| 🧪 | 9001 |\n\n" + strings.Repeat("long-line-界-", 90) + "\n"),
		"empty.txt":     nil,
		"binary.bin":    {0x00, 0xff, 0xfe, 0x41, 0x00, 0x80},
		"conflict.txt":  []byte("base\n"),
		"stash.txt":     []byte("base stash content\n"),
		"late.md":       []byte("Late result fixture.\n"),
		".editorconfig": []byte("root = true\n[*.{vue,tsx}]\nindent_style = space\nindent_size = 2\n"),
		"Card.vue":      []byte("<script setup lang=\"ts\">\nconst emit = defineEmits<{ pick: [id: string] }>();\nfunction choose() {\n  emit('pick', `猫${1}`);\n}\n</script>\n\n<template>\n  <div class=\"card\">\n    <NTag v-if=\"a > b\" @pick=\"choose\">{{ x }}</NTag>\n  </div>\n</template>\n\n<style scoped>\n.card { color: red; }\n</style>\n"),
		"view.tsx":      []byte("export function View<T>(p: { a: T }) {\n  return (\n    <ul>\n      <li key=\"λ\">{p.a > 1 ? <b>x</b> : null}</li>\n    </ul>\n  );\n}\n"),
	}
	for rel, contents := range files {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, contents, 0o644); err != nil {
			return err
		}
	}
	if err := appRandomGit(root, "init", "-q", "-b", "main"); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"config", "user.name", "Random App Test"},
		{"config", "user.email", "random-app-test@localhost"},
		{"add", "main.go", "README.md", "empty.txt", "binary.bin", "conflict.txt", "stash.txt", "late.md", "Card.vue", "view.tsx", ".editorconfig"},
		{"commit", "-qm", "fixture baseline"},
	} {
		if err := appRandomGit(root, args...); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(root, "stash.txt"), []byte("stashed edit\n"), 0o644); err != nil {
		return err
	}
	if err := appRandomGit(root, "stash", "push", "-m", "random app fixture", "--", "stash.txt"); err != nil {
		return err
	}
	if err := appRandomGit(root, "checkout", "-qb", "other"); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(root, "conflict.txt"), []byte("theirs\n"), 0o644); err != nil {
		return err
	}
	if err := appRandomGit(root, "add", "conflict.txt"); err != nil {
		return err
	}
	if err := appRandomGit(root, "commit", "-qm", "other side"); err != nil {
		return err
	}
	if err := appRandomGit(root, "checkout", "-q", "main"); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(root, "conflict.txt"), []byte("ours\n"), 0o644); err != nil {
		return err
	}
	if err := appRandomGit(root, "add", "conflict.txt"); err != nil {
		return err
	}
	if err := appRandomGit(root, "commit", "-qm", "main side"); err != nil {
		return err
	}
	if err := appRandomGit(root, "merge", "--no-edit", "other"); err == nil {
		return errors.New("fixture merge unexpectedly had no conflict")
	}
	conflict, err := os.ReadFile(filepath.Join(root, "conflict.txt"))
	if err != nil || !strings.Contains(string(conflict), "<<<<<<<") {
		return fmt.Errorf("fixture merge failed without conflict markers: %q, %s", conflict, fmt.Sprint(err))
	}
	stash, err := appRandomGitOutput(root, "stash", "list")
	if err != nil || strings.TrimSpace(stash) == "" {
		return fmt.Errorf("fixture stash was not created: %q, %s", stash, fmt.Sprint(err))
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\n// uncommitted fixture edit λ\nfunc main() { println(\"changed\") }\n"), 0o644); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(root, ".git", "info"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte("/.test-state/\n/.test-home/\n/.test-extensions/\n"), 0o644); err != nil {
		return err
	}
	return nil
}

func appRandomGit(root string, args ...string) error {
	_, err := appRandomGitOutput(root, args...)
	return err
}

func appRandomGitOutput(root string, args ...string) (string, error) {
	output, err := testgit.Cmd(root, args...).CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("git %v: %w: %s", args, err, strings.TrimSpace(string(output)))
	}
	return string(output), nil
}

func appRandomPrelude(seed int64, d *flatest.Driver[State], s *State) []appRandomAction {
	r := rand.New(rand.NewSource(seed ^ 0x5eed))
	hitX, hitY := appRandomPoint(r, d, true)
	randomX, randomY := appRandomPoint(r, d, false)
	dragX, dragY := appRandomPoint(r, d, false)
	files := appRandomOpenFiles(s)
	var diskPath string
	for _, path := range files {
		if path == "README.md" {
			diskPath = path
			break
		}
	}
	if diskPath == "" && len(files) > 0 {
		diskPath = files[0]
	}
	actions := []appRandomAction{
		{kind: appRandomText, text: "λ猫🧪"},
		{kind: appRandomEvents, events: []flatte.Event{
			flatte.KeyEvent{Key: flatte.KeyUp, Mod: flatte.ModShift},
			flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModAlt},
			flatte.KeyEvent{Key: flatte.KeyLeft, Mod: flatte.ModCtrl},
			flatte.KeyEvent{Key: flatte.KeyRight, Mod: flatte.ModSuper},
			key(flatte.KeyEscape), key(flatte.KeyTab),
		}},
		{kind: appRandomMouse, x: hitX, y: hitY, button: flatte.MouseLeft},
		{kind: appRandomMouse, x: randomX, y: randomY, button: flatte.MouseRight},
		{kind: appRandomMouse, x: hitX, y: hitY, x2: dragX, y2: dragY, button: flatte.MouseLeft, drag: true},
		{kind: appRandomMouse, x: hitX, y: hitY, button: flatte.MouseWheelDown, wheel: 1},
		{kind: appRandomMouse, x: hitX, y: hitY, hover: true},
		{kind: appRandomMouse, x: randomX, y: randomY, hover: true},
		{kind: appRandomEvents, events: []flatte.Event{
			flatte.FocusEvent{Focused: false}, flatte.FocusEvent{Focused: true},
			flatte.PasteEvent{Text: "paste 🐈\nλ"},
		}},
		{kind: appRandomEvents, events: []flatte.Event{flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'j', Mod: flatte.ModSuper}}},
		{kind: appRandomEvents, events: []flatte.Event{flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: '4', Mod: flatte.ModAlt}}},
		{kind: appRandomEvents, events: []flatte.Event{flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'w', Mod: flatte.ModSuper}}},
	}
	if diskPath != "" {
		actions = append(actions, appRandomAction{kind: appRandomDiskChange, path: diskPath, text: "external disk edit from fixed prelude λ\n"})
	}
	actions = append(actions,
		appRandomAction{kind: appRandomLateClose, path: "late-prelude.md", text: "late async markdown λ\n"},
		appRandomAction{kind: appRandomSettle},
	)
	return actions
}

func appRandomPath(root, rel string) (string, error) {
	path := filepath.Join(root, filepath.FromSlash(rel))
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	relPath, err := filepath.Rel(absRoot, absPath)
	if err != nil || relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("random app path escapes fixture root: %q", rel)
	}
	return path, nil
}

func nextAppRandomAction(r *rand.Rand, d *flatest.Driver[State], root string, serial int, s *State) appRandomAction {
	switch n := r.Intn(100); {
	case n < 28:
		texts := []string{"λ", "猫", "👩‍💻", "x := 1", "// fuzz", "界_42", "\t", "\n", "é", "🧪", "<div>", "</", "<λ-b x=\"1\">", "{", "(", "\"", "`", "/**\n", "<template>\n", "\n\n  "}
		text := texts[r.Intn(len(texts))]
		if r.Intn(3) == 0 {
			text += strconv.Itoa(r.Intn(10_000))
		}
		return appRandomAction{kind: appRandomText, text: text}
	case n < 43:
		bindings := make([]keyBinding, 0)
		for _, c := range commands {
			if c.id != mQuit {
				bindings = append(bindings, s.bindings(c.id)...)
			}
		}
		if len(bindings) > 0 {
			b := bindings[r.Intn(len(bindings))]
			events := []flatte.Event{b.first}
			if b.two() {
				events = append(events, b.then)
			}
			return appRandomAction{kind: appRandomEvents, events: events}
		}
		return appRandomAction{kind: appRandomEvents, events: []flatte.Event{key(flatte.KeyTab)}}
	case n < 55:
		arrows := []flatte.Key{flatte.KeyUp, flatte.KeyDown, flatte.KeyLeft, flatte.KeyRight}
		mods := []flatte.Mod{0, flatte.ModShift, flatte.ModAlt, flatte.ModCtrl, flatte.ModSuper, flatte.ModCtrl | flatte.ModShift}
		return appRandomAction{kind: appRandomEvents, events: []flatte.Event{flatte.KeyEvent{Key: arrows[r.Intn(len(arrows))], Mod: mods[r.Intn(len(mods))]}}}
	case n < 64:
		keys := []flatte.Key{flatte.KeyEscape, flatte.KeyTab, flatte.KeyBackspace, flatte.KeyEnter, flatte.KeyHome, flatte.KeyEnd, flatte.KeyPageUp, flatte.KeyPageDown}
		return appRandomAction{kind: appRandomEvents, events: []flatte.Event{key(keys[r.Intn(len(keys))])}}
	case n < 72:
		choices := make([]string, 0, len(commands)-1)
		for _, c := range commands {
			if c.id != mQuit {
				choices = append(choices, c.id)
			}
		}
		return appRandomAction{kind: appRandomEvents, events: []flatte.Event{flatte.MenuEvent{ID: choices[r.Intn(len(choices))]}}}
	case n < 83:
		w, h := d.State().frameW, d.State().frameH
		x, y := appRandomPoint(r, d, r.Intn(3) != 0)
		button := []flatte.MouseButton{flatte.MouseLeft, flatte.MouseMiddle, flatte.MouseRight}[r.Intn(3)]
		return appRandomAction{kind: appRandomMouse, x: x, y: y, x2: r.Intn(max(w, 1)), y2: r.Intn(max(h, 1)), button: button, mod: []flatte.Mod{0, flatte.ModShift, flatte.ModAlt, flatte.ModCtrl}[r.Intn(4)], drag: r.Intn(3) == 0, hover: r.Intn(5) == 0}
	case n < 89:
		w, h := d.State().frameW, d.State().frameH
		x, y := appRandomPoint(r, d, r.Intn(2) == 0)
		button := []flatte.MouseButton{flatte.MouseWheelUp, flatte.MouseWheelDown}[r.Intn(2)]
		wheel := float64(1)
		if button == flatte.MouseWheelUp {
			wheel = -1
		}
		return appRandomAction{kind: appRandomMouse, x: x, y: y, button: button, wheel: wheel * float64(1+r.Intn(2)), x2: max(w, 1), y2: max(h, 1)}
	case n < 92:
		w, h := 20+r.Intn(231), 5+r.Intn(76)
		if r.Intn(4) == 0 {
			w, h = 20, 5
		} else if r.Intn(4) == 0 {
			w, h = 250, 80
		}
		return appRandomAction{kind: appRandomResize, width: w, height: h}
	case n < 95:
		return appRandomAction{kind: appRandomEvents, events: []flatte.Event{flatte.FocusEvent{Focused: r.Intn(2) == 0}}}
	case n < 97:
		texts := []string{"paste λ\n猫", "界🧪", "plain text", "x\ty\nz"}
		return appRandomAction{kind: appRandomEvents, events: []flatte.Event{flatte.PasteEvent{Text: texts[r.Intn(len(texts))]}}}
	case n < 98:
		files := appRandomOpenFiles(d.State())
		if len(files) == 0 {
			return appRandomAction{kind: appRandomSettle}
		}
		return appRandomAction{kind: appRandomDiskChange, path: files[r.Intn(len(files))], text: fmt.Sprintf("external disk edit %d λ\n", r.Intn(100_000))}
	case n < 99:
		return appRandomAction{kind: appRandomLateClose, path: fmt.Sprintf("late-%03d.md", serial), text: "late async markdown λ\n"}
	default:
		return appRandomAction{kind: appRandomSettle}
	}
}

func appRandomTextEvents(text string) []flatte.Event {
	events := make([]flatte.Event, 0, len(text))
	for _, r := range text {
		switch r {
		case '\n':
			events = append(events, key(flatte.KeyEnter))
		case '\t':
			events = append(events, key(flatte.KeyTab))
		default:
			events = append(events, char(r))
		}
	}
	return events
}

func appRandomPoint(r *rand.Rand, d *flatest.Driver[State], hitRegion bool) (int, int) {
	s := d.State()
	w, h := max(s.frameW, 1), max(s.frameH, 1)
	if !hitRegion {
		return r.Intn(w), r.Intn(h)
	}
	comp := frameLayout(d)
	ids := make([]string, 0, len(comp.Rects))
	for id, rect := range comp.Rects {
		if id != "" && rect.W > 0 && rect.H > 0 {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for range 32 {
		if len(ids) == 0 {
			break
		}
		rect := comp.Rects[ids[r.Intn(len(ids))]]
		x, y := rect.X+r.Intn(rect.W), rect.Y+r.Intn(rect.H)
		if id, _ := comp.HitTest(x, y); id != "" {
			return x, y
		}
	}
	for range 32 {
		x, y := r.Intn(w), r.Intn(h)
		if id, _ := comp.HitTest(x, y); id != "" {
			return x, y
		}
	}
	return r.Intn(w), r.Intn(h)
}

func dispatchRandomMouse(d *flatest.Driver[State], a appRandomAction, send func(flatte.Event, string) error) error {
	eventAt := func(x, y int, button flatte.MouseButton, action flatte.MouseAction, mod flatte.Mod, scroll float64) error {
		comp := frameLayout(d)
		target, rect := comp.HitTest(x, y)
		return send(flatte.MouseEvent{X: x, Y: y, Button: button, Action: action, Mod: mod, Scroll: scroll, Target: target, TargetRect: rect}, "mouse event")
	}
	if a.button == flatte.MouseWheelUp || a.button == flatte.MouseWheelDown {
		return eventAt(a.x, a.y, a.button, flatte.MousePress, a.mod, a.wheel)
	}
	if a.hover {
		return eventAt(a.x, a.y, flatte.MouseNone, flatte.MouseMotion, a.mod, 0)
	}
	if !a.drag {
		if err := eventAt(a.x, a.y, a.button, flatte.MousePress, a.mod, 0); err != nil {
			return err
		}
		return eventAt(a.x, a.y, a.button, flatte.MouseRelease, a.mod, 0)
	}
	if err := eventAt(a.x, a.y, a.button, flatte.MousePress, a.mod, 0); err != nil {
		return err
	}
	if err := eventAt(a.x2, a.y2, a.button, flatte.MouseMotion, a.mod, 0); err != nil {
		return err
	}
	return eventAt(a.x2, a.y2, a.button, flatte.MouseRelease, a.mod, 0)
}

func appRandomInvariants(s *State, frame flatte.Frame, width, height int, where string) error {
	content := frame.Content
	if frame.Root != nil {
		_, comp := flatte.ComposeFrame(frame, width, height)
		content = comp.Frame
	}
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	if len(lines) > height {
		return fmt.Errorf("frame has %d rows for %d-row screen after %s", len(lines), height, where)
	}
	for i, line := range lines {
		if cells := ansi.StringWidth(line); cells > width {
			return fmt.Errorf("frame row %d has %d columns for %d-column screen after %s", i, cells, width, where)
		}
	}
	if len(s.panes) == 0 || s.pane < 0 || s.pane >= len(s.panes) {
		return fmt.Errorf("active pane %d of %d after %s", s.pane, len(s.panes), where)
	}
	for paneIndex := range s.panes {
		p := &s.panes[paneIndex]
		if i := slices.IndexFunc(p.tabs, func(t paneTab) bool { return t.terminal == nil && t.path == "" }); i >= 0 {
			return fmt.Errorf("pane %d has a tab of nothing at %d after %s", paneIndex, i, where)
		}
		if len(p.tabs) == 0 {
			if p.shown != -1 {
				return fmt.Errorf("pane %d has active tab index %d with no tabs after %s", paneIndex, p.shown, where)
			}
		} else if (p.shown < 0 || p.shown >= len(p.tabs)) && !appRandomHiddenTerminalPane(s, paneIndex, p) {
			tabs := make([]string, len(p.tabs))
			for i, tab := range p.tabs {
				if tab.terminal != nil {
					tabs[i] = "terminal"
				} else {
					tabs[i] = tab.path
				}
			}
			return fmt.Errorf("pane %d active tab index %d of %d after %s (tabs %q, active pane %d, focus %d, terminals open %t)", paneIndex, p.shown, len(p.tabs), where, tabs, s.pane, s.focused(), s.terms.open)
		}
		for _, tab := range p.tabs {
			if tab.terminal != nil || tab.path == "" || isPage(tab.path) {
				continue
			}
			f := s.files[tab.path]
			if f == nil || !f.ready() {
				continue
			}
			v := f.doc.View(p.viewID)
			if v == nil {
				return fmt.Errorf("pane %d file tab %q has no view after %s", paneIndex, tab.path, where)
			}
			if err := appRandomCheckView(tab.path, v, f.doc.Text(), where); err != nil {
				return err
			}
			// A hidden tab's kept position may be past a text that got shorter
			// since: placeShown brings it back in as the tab shows.
		}
		if p.posOf != "" {
			if f := s.files[p.posOf]; f != nil && f.ready() {
				if err := appRandomCheckScroll(p.posOf, p.viewPos, f.doc.Text(), fmt.Sprintf("%s pane %d active view", where, paneIndex)); err != nil {
					return err
				}
			}
		}
	}
	paths := make([]string, 0, len(s.files))
	for path := range s.files {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		f := s.files[path]
		if f == nil || !f.ready() {
			continue
		}
		if v := f.doc.View(editor.UnshownView); v != nil {
			if err := appRandomCheckView(path, v, f.doc.Text(), where); err != nil {
				return err
			}
		}
	}
	if msg := strings.ToLower(s.notice); strings.Contains(msg, "invariant") || strings.Contains(msg, "internal error") || strings.Contains(msg, "impossible state") {
		return fmt.Errorf("internal invariant error notice %q after %s", s.notice, where)
	}
	return nil
}

func appRandomHiddenTerminalPane(s *State, index int, p *paneState) bool {
	if index == s.pane || s.terms.open || p.shown != -1 || p.hidden == nil || !p.terminalOnly() {
		return false
	}
	return slices.ContainsFunc(p.tabs, func(tab paneTab) bool { return tab.terminal == p.hidden })
}

func appRandomPaneState(s *State) string {
	var panes []string
	for i, p := range s.panes {
		tabs := make([]string, len(p.tabs))
		for j, tab := range p.tabs {
			if tab.terminal != nil {
				tabs[j] = fmt.Sprintf("term:%d", tab.terminal.id)
			} else {
				tabs[j] = tab.path
			}
		}
		panes = append(panes, fmt.Sprintf("%d=%d:%q pos=%s %+v hidden=%t", i, p.shown, tabs, p.posOf, p.viewPos, p.hidden != nil))
	}
	return fmt.Sprintf("active=%d focus=%d terms=%t [%s]", s.pane, s.focused(), s.terms.open, strings.Join(panes, " "))
}

func appRandomCheckView(path string, v *editor.View, text buffer.Text, where string) error {
	sels, primary := v.Sels()
	if len(sels) == 0 || primary < 0 || primary >= len(sels) {
		return fmt.Errorf("file %q has %d selections and primary %d after %s", path, len(sels), primary, where)
	}
	for i, sel := range sels {
		if text.Clamp(sel.Anchor) != sel.Anchor || text.Clamp(sel.Cursor) != sel.Cursor {
			return fmt.Errorf("file %q selection %d (%+v to %+v) is outside %d lines after %s", path, i, sel.Anchor, sel.Cursor, text.Lines(), where)
		}
	}
	return nil
}

func appRandomCheckScroll(path string, pos viewPos, text buffer.Text, where string) error {
	if pos.scroll < 0 || pos.scroll >= text.Lines() || pos.left < 0 || pos.col < 0 || pos.frac < 0 || pos.frac >= 1 || math.IsNaN(pos.frac) {
		return fmt.Errorf("file %q scroll %+v is outside %d lines after %s", path, pos, text.Lines(), where)
	}
	if clamped := text.Clamp(buffer.Pos{Line: pos.scroll, Col: pos.col}); clamped != (buffer.Pos{Line: pos.scroll, Col: pos.col}) {
		return fmt.Errorf("file %q scroll column %d on line %d is outside text after %s", path, pos.col, pos.scroll, where)
	}
	return nil
}

func appRandomCurrentText(s *State) (string, string, bool) {
	f := s.currentFile().openFile
	if f == nil || !f.ready() {
		return "", "", false
	}
	return f.path, f.doc.Text().String(), true
}

func appRandomUndoRedo(d *flatest.Driver[State], s *State, path string, check func(string) error, lastFrame *flatte.Frame, eventCount *int) error {
	f := s.files[path]
	if f == nil || !f.ready() || !f.doc.CanUndo() {
		return nil
	}
	want := f.doc.Text().String()
	for _, id := range []string{mUndo, mRedo} {
		var p string
		*lastFrame, p = appRandomFrameCall(func() flatte.Frame { return d.Send(flatte.MenuEvent{ID: id}) })
		if p != "" {
			return fmt.Errorf("panic on %s: %s", id, p)
		}
		*eventCount++
		if err := check("undo/redo " + id); err != nil {
			return err
		}
	}
	if current := s.files[path]; current != nil && current.ready() && current.doc.Text().String() != want {
		return fmt.Errorf("redo did not restore file %q: got %q, want %q", path, current.doc.Text().String(), want)
	}
	return nil
}

func appRandomFrameCall(call func() flatte.Frame) (frame flatte.Frame, panicText string) {
	defer func() {
		if p := recover(); p != nil {
			panicText = fmt.Sprintf("%v\n%s", p, debug.Stack())
		}
	}()
	frame = call()
	return frame, ""
}

func minimizeAppRandomActions(tb testing.TB, seed int64, actions []appRandomAction) []appRandomAction {
	best := slices.Clone(actions)
	if len(best) == 0 {
		return best
	}
	granularity := 2
	for deadline := time.Now().Add(3 * time.Minute); len(best) > 0 && time.Now().Before(deadline); {
		chunk := (len(best) + granularity - 1) / granularity
		reduced := false
		for start := 0; start < len(best); start += chunk {
			end := min(start+chunk, len(best))
			candidate := append([]appRandomAction{}, best[:start]...)
			candidate = append(candidate, best[end:]...)
			result := runRandomApp(tb, seed, candidate, len(candidate), 0)
			if result.failure != "" {
				best = candidate
				granularity = max(granularity-1, 2)
				reduced = true
				break
			}
		}
		if reduced {
			continue
		}
		if granularity >= len(best) {
			break
		}
		granularity = min(granularity*2, len(best))
	}
	return best
}

func formatAppRandomActions(actions []appRandomAction) string {
	var b strings.Builder
	for _, a := range actions {
		fmt.Fprintf(&b, "\t%s,\n", appRandomActionCode(a))
	}
	return b.String()
}

func appRandomActionCode(a appRandomAction) string {
	switch a.kind {
	case appRandomEvents:
		var events []string
		for _, ev := range a.events {
			events = append(events, appRandomEventCode(ev))
		}
		return "appRandomAction{kind: appRandomEvents, events: []flatte.Event{" + strings.Join(events, ", ") + "}}"
	case appRandomText:
		return fmt.Sprintf("appRandomAction{kind: appRandomText, text: %q}", a.text)
	case appRandomMouse:
		return fmt.Sprintf("appRandomAction{kind: appRandomMouse, x: %d, y: %d, x2: %d, y2: %d, button: flatte.MouseButton(%d), mod: flatte.Mod(%d), wheel: %g, drag: %t, hover: %t}", a.x, a.y, a.x2, a.y2, a.button, a.mod, a.wheel, a.drag, a.hover)
	case appRandomResize:
		return fmt.Sprintf("appRandomAction{kind: appRandomResize, width: %d, height: %d}", a.width, a.height)
	case appRandomDiskChange:
		return fmt.Sprintf("appRandomAction{kind: appRandomDiskChange, path: %q, text: %q}", a.path, a.text)
	case appRandomLateClose:
		return fmt.Sprintf("appRandomAction{kind: appRandomLateClose, path: %q, text: %q}", a.path, a.text)
	case appRandomSettle:
		return "appRandomAction{kind: appRandomSettle}"
	default:
		return fmt.Sprintf("appRandomAction{kind: appRandomKind(%d)}", a.kind)
	}
}

func appRandomEventCode(ev flatte.Event) string {
	switch e := ev.(type) {
	case flatte.KeyEvent:
		return fmt.Sprintf("flatte.KeyEvent{Key: flatte.Key(%d), Rune: %q, Mod: flatte.Mod(%d)}", e.Key, e.Rune, e.Mod)
	case flatte.MenuEvent:
		return fmt.Sprintf("flatte.MenuEvent{ID: %q, Target: %q}", e.ID, e.Target)
	case flatte.MouseEvent:
		return fmt.Sprintf("flatte.MouseEvent{X: %d, Y: %d, Button: flatte.MouseButton(%d), Action: flatte.MouseAction(%d), Mod: flatte.Mod(%d), Target: %q, TargetRect: layout.Rect{X: %d, Y: %d, W: %d, H: %d}, Scroll: %g}", e.X, e.Y, e.Button, e.Action, e.Mod, e.Target, e.TargetRect.X, e.TargetRect.Y, e.TargetRect.W, e.TargetRect.H, e.Scroll)
	case flatte.ResizeEvent:
		return fmt.Sprintf("flatte.ResizeEvent{Width: %d, Height: %d}", e.Width, e.Height)
	case flatte.FocusEvent:
		return fmt.Sprintf("flatte.FocusEvent{Focused: %t}", e.Focused)
	case flatte.PasteEvent:
		return fmt.Sprintf("flatte.PasteEvent{Text: %q}", e.Text)
	default:
		return fmt.Sprintf("%#v", ev)
	}
}

func appRandomOpenFiles(s *State) []string {
	seen := make(map[string]bool)
	var files []string
	for i := range s.panes {
		for _, tab := range s.panes[i].tabs {
			if tab.terminal != nil || tab.path == "" || isPage(tab.path) || seen[tab.path] {
				continue
			}
			if f := s.files[tab.path]; f != nil && f.ready() {
				seen[tab.path] = true
				files = append(files, tab.path)
			}
		}
	}
	slices.Sort(files)
	return files
}

func appRandomTabOpen(s *State, root, expected string) bool {
	want := realPath(expected)
	for i := range s.panes {
		for _, tab := range s.panes[i].tabs {
			if tab.terminal != nil || tab.path == "" {
				continue
			}
			path := tab.path
			if !filepath.IsAbs(path) {
				path = filepath.Join(root, filepath.FromSlash(path))
			}
			if realPath(path) == want {
				return true
			}
		}
	}
	return false
}
