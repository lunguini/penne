package agent

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/penne/internal/testwait"
)

var t0 = time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)

func ev(name string, sec int, kv ...any) Event {
	p := map[string]any{"hook_event_name": name, "session_id": "s1", "cwd": "/repo"}
	for i := 0; i+1 < len(kv); i += 2 {
		p[kv[i].(string)] = kv[i+1]
	}
	return Event{Name: name, Payload: p, At: t0.Add(time.Duration(sec) * time.Second)}
}

func TestSessionLifecycle(t *testing.T) {
	ss := Sessions{}
	steps := []struct {
		e    Event
		want State
	}{
		{ev("SessionStart", 0), NeedsInput},
		{ev("UserPromptSubmit", 1, "prompt", "fix the parser\nplease"), Working},
		{ev("PreToolUse", 2, "tool_name", "Edit"), Working},
		{ev("PostToolUse", 3, "tool_name", "Edit", "tool_input", map[string]any{"file_path": "/repo/a.go"}), Working},
		{ev("PermissionRequest", 4, "tool_name", "Bash"), NeedsPermission},
		{ev("PreToolUse", 5, "tool_name", "Bash"), Working},
		{ev("PostToolUse", 6, "tool_name", "Write", "tool_input", map[string]any{"file_path": "/repo/b.go"}), Working},
		{ev("PostToolUse", 7, "tool_name", "Edit", "tool_input", map[string]any{"file_path": "/repo/a.go"}), Working},
		{ev("Stop", 8), Idle},
		{ev("Notification", 9, "notification_type", "idle_prompt"), Idle}, // still ready, not "needs input"
		{ev("UserPromptSubmit", 10, "prompt", "now the tests"), Working},
		{ev("StopFailure", 11, "error", "overloaded\ndetails"), Errored},
		{ev("SessionEnd", 12, "reason", "exit"), Done},
	}
	for i, st := range steps {
		if !ss.Apply(st.e) {
			t.Fatalf("step %d (%s) ignored", i, st.e.Name)
		}
		if got := ss["s1"].State; got != st.want {
			t.Fatalf("step %d (%s): state %v, want %v", i, st.e.Name, got, st.want)
		}
	}
	s := ss["s1"]
	if s.Title() != "fix the parser" || s.Prompt != "now the tests" || s.Error != "overloaded" || s.Cwd != "/repo" {
		t.Fatalf("session %+v", s)
	}
	if strings.Join(s.Files, ",") != "/repo/a.go,/repo/b.go" {
		t.Fatalf("files %v", s.Files)
	}
	if !s.Changed.Equal(t0.Add(12*time.Second)) || !s.Started.Equal(t0) {
		t.Fatalf("times: started %v changed %v", s.Started, s.Changed)
	}
	if ss.Apply(Event{Name: "Stop", Payload: map[string]any{}}) {
		t.Fatal("an event without a session applied")
	}
}

func TestOrderedPutsWaitingFirst(t *testing.T) {
	mk := func(id string, st State, changed, last int) *Session {
		return &Session{ID: id, Goal: "task", State: st, Changed: t0.Add(time.Duration(changed) * time.Second), Last: t0.Add(time.Duration(last) * time.Second)}
	}
	ss := Sessions{
		"working-old": mk("working-old", Working, 0, 5),
		"working-new": mk("working-new", Working, 0, 9),
		"ready-late":  mk("ready-late", Idle, 8, 8),
		"perm-early":  mk("perm-early", NeedsPermission, 2, 2),
		"done":        mk("done", Done, 1, 10),
	}
	var ids []string
	for _, s := range ss.Ordered() {
		ids = append(ids, s.ID)
	}
	if got := strings.Join(ids, " "); got != "perm-early ready-late working-new working-old done" {
		t.Fatalf("order %s", got)
	}
}

func TestReceiverTakesReportsAtItsTokenOnly(t *testing.T) {
	r, err := Listen()
	if err != nil {
		t.Skip("no loopback here:", err)
	}
	defer r.Close()
	body := `{"hook_event_name":"Stop","session_id":"abc"}`
	req, _ := http.NewRequest(http.MethodPost, r.URL(), strings.NewReader(body))
	req.Header.Set(HeaderTerminal, "3")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var answer map[string]any
	json.NewDecoder(res.Body).Decode(&answer)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || len(answer) != 0 {
		t.Fatalf("answer %d %v, want 200 {}", res.StatusCode, answer)
	}
	if e := testwait.Recv(t, r.Events(), "the posted event"); e.Name != "Stop" || e.Terminal != "3" || e.str("session_id") != "abc" {
		t.Fatalf("event %+v", e)
	}
	wrong := strings.Replace(r.URL(), "/hook/", "/hook/x", 1)
	if res, err := http.Post(wrong, "application/json", strings.NewReader(body)); err == nil {
		res.Body.Close()
		if res.StatusCode == http.StatusOK {
			t.Fatal("a guessed path was accepted")
		}
	}
	if res, err := http.Post(r.URL(), "application/json", strings.NewReader("not json")); err == nil {
		res.Body.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Fatalf("bad JSON answered %d", res.StatusCode)
		}
	}
}

// The command Penne installs really delivers the hook's stdin to the
// receiver from a shell with the environment Penne's terminals set, and
// does nothing (successfully) without it.
func TestHookCommandDelivers(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	r, err := Listen()
	if err != nil {
		t.Skip("no loopback here:", err)
	}
	defer r.Close()
	run := func(env ...string) error {
		cmd := exec.Command("sh", "-c", HookCommand)
		cmd.Env = append(os.Environ(), env...)
		cmd.Stdin = strings.NewReader(`{"hook_event_name":"UserPromptSubmit","session_id":"q","prompt":"hi"}`)
		return cmd.Run()
	}
	if err := run(EnvHookURL+"="+r.URL(), EnvTerminal+"=7"); err != nil {
		t.Fatal(err)
	}
	if e := testwait.Recv(t, r.Events(), "the hook command's event"); e.Name != "UserPromptSubmit" || e.Terminal != "7" {
		t.Fatalf("event %+v", e)
	}
	if err := run(EnvHookURL + "="); err != nil {
		t.Fatalf("outside Penne the hook failed: %v", err)
	}
	if err := run(EnvHookURL+"=http://127.0.0.1:1/hook/x", EnvTerminal+"=1"); err != nil {
		t.Fatalf("with Penne closed the hook failed: %v", err)
	}
}

func TestInstallKeepsOtherSettingsAndUninstallRestoresThem(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".claude", "settings.json")
	if _, ok, err := Installed(path); err != nil || ok {
		t.Fatalf("missing file: installed %v, %v", ok, err)
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	orig := `{"model":"opus","hooks":{"PostToolUse":[{"matcher":"Edit","hooks":[{"type":"command","command":"gofmt -w"}]}]},"env":{"A":"1"}}`
	os.WriteFile(path, []byte(orig), 0o600)
	if err := Install(path); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := Installed(path); !ok {
		t.Fatal("not installed")
	}
	if err := Install(path); err != nil { // twice adds nothing
		t.Fatal(err)
	}
	var s map[string]any
	b, _ := os.ReadFile(path)
	json.Unmarshal(b, &s)
	if s["model"] != "opus" || s["env"].(map[string]any)["A"] != "1" {
		t.Fatalf("other settings lost: %s", b)
	}
	post := s["hooks"].(map[string]any)["PostToolUse"].([]any)
	if len(post) != 2 || !strings.Contains(string(b), "gofmt -w") {
		t.Fatalf("PostToolUse groups %d (want the user's and Penne's): %s", len(post), b)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	if _, err := os.Stat(path + ".penne-backup"); err != nil {
		t.Fatal("no backup")
	}
	if err := Uninstall(path); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	var after, want map[string]any
	json.Unmarshal(b, &after)
	json.Unmarshal([]byte(orig), &want)
	a1, _ := json.Marshal(after)
	w1, _ := json.Marshal(want)
	if !bytes.Equal(a1, w1) {
		t.Fatalf("uninstall left\n%s\nwant\n%s", a1, w1)
	}
}

func TestInstallLeavesBadJSONAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(path, []byte(`{"model": "opus",}`), 0o644)
	if err := Install(path); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("err %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != `{"model": "opus",}` {
		t.Fatal("bad file was rewritten")
	}
}

func TestEmptySessionsAreNotListedAndForgottenOnEnd(t *testing.T) {
	ss := Sessions{}
	// Started claude, then resumed another session: the first never had a
	// prompt and ends.
	ss.Apply(ev("SessionStart", 0, "source", "startup"))
	if got := ss.Ordered(); len(got) != 0 {
		t.Fatalf("an empty session is listed: %+v", got[0])
	}
	ss.Apply(ev("SessionEnd", 1))
	if len(ss) != 0 {
		t.Fatalf("an empty session that ended is kept: %+v", ss)
	}

	resumed := ev("SessionStart", 2, "source", "resume")
	resumed.Payload["session_id"] = "s2"
	ss.Apply(resumed)
	if got := ss.Ordered(); len(got) != 1 || got[0].ID != "s2" {
		t.Fatalf("a resumed session is not listed: %+v", got)
	}

	// A session shows from its first prompt, and stays once it ends.
	ss.Apply(ev("SessionStart", 3))
	ss.Apply(ev("UserPromptSubmit", 4, "prompt", "fix it"))
	ss.Apply(ev("SessionEnd", 5))
	if got := ss.Ordered(); len(got) != 2 {
		t.Fatalf("sessions with work: %+v", got)
	}

	// A session whose tools changed a file counts, prompt or not.
	edit := ev("PostToolUse", 6, "tool_name", "Write", "tool_input", map[string]any{"file_path": "/repo/a.go"})
	edit.Payload["session_id"] = "s3"
	ss.Apply(edit)
	if len(ss.Ordered()) != 3 {
		t.Fatalf("a session that changed a file is not listed: %+v", ss)
	}
}

// What a session is called says what it is for, and stays put: short
// answers and commands neither become the goal nor replace it.
func TestSessionKeepsItsGoal(t *testing.T) {
	for _, c := range []struct {
		prompts []string
		goal    string
	}{
		{[]string{"hi", "move billing to the new auth service", "yep", "now also write the tests for it"}, "move billing to the new auth service"},
		{[]string{"/model opus", "<task-notification> done and dusted", "fix flaky checkout test"}, "fix flaky checkout test"},
		{[]string{"continue"}, "continue"},
		{[]string{"", "refactorTheWholeLexerPlease"}, "refactorTheWholeLexerPlease"},
	} {
		ss := Sessions{}
		for i, p := range c.prompts {
			ss.Apply(ev("UserPromptSubmit", i, "prompt", p))
		}
		s := ss["s1"]
		if s.Title() != c.goal || s.Prompt != c.prompts[len(c.prompts)-1] {
			t.Errorf("%q: title %q, prompt %q", c.prompts, s.Title(), s.Prompt)
		}
		s.Name = "Mine"
		if s.Title() != "Mine" {
			t.Errorf("a name does not win: %q", s.Title())
		}
	}
}

func TestKeptSessionsComeBackEnded(t *testing.T) {
	ss := Sessions{}
	for i := range maxKept + 5 {
		id := string(rune('a' + i))
		ss[id] = &Session{ID: id, Root: "/w", Goal: "g", State: Done, Last: t0.Add(time.Duration(i) * time.Second)}
	}
	ss["live"] = &Session{ID: "live", Root: "/w", Goal: "old work", Name: "Mine", State: Working, Terminal: "3", Tool: "Edit",
		Cwd: "/w", Files: []string{"/w/a"}, Places: []Place{{Top: "/w", Branch: "main", Files: 1}}}
	ss["other"] = &Session{ID: "other", Root: "/x", Goal: "g"}
	ss["empty"] = &Session{ID: "empty", Root: "/w"}
	data, err := json.Marshal(ss.Keep("/w"))
	if err != nil {
		t.Fatal(err)
	}
	var kept []Session
	if err := json.Unmarshal(data, &kept); err != nil {
		t.Fatal(err)
	}
	if len(kept) != maxKept+1 {
		t.Fatalf("kept %d", len(kept))
	}
	back := Sessions{}
	back.Restore("/w", kept)
	s := back["live"]
	if s == nil || s.State != Done || s.Terminal != "" || s.Tool != "" || s.Title() != "Mine" || s.Places[0].Branch != "main" || s.Root != "/w" {
		t.Fatalf("restored %+v", s)
	}
	if back["a"] != nil || back["other"] != nil || back["empty"] != nil {
		t.Fatal("kept too much")
	}
	// Resumed before the state was read: it stays live and regains the rest.
	early := Sessions{}
	early.Apply(Event{Name: "UserPromptSubmit", At: t0, Payload: map[string]any{"session_id": "live", "prompt": "carry on"}})
	early.Restore("/w", kept)
	s = early["live"]
	if s.State != Working || s.Goal != "old work" || s.Name != "Mine" || s.Prompt != "carry on" || len(s.Files) != 1 {
		t.Fatalf("merged %+v", s)
	}
}

func TestInstallKeepsALinkedFileItsNumbersAndTheOriginalBackup(t *testing.T) {
	dir := t.TempDir()
	path, real := filepath.Join(dir, "settings.json"), filepath.Join(dir, "dotfiles.json")
	orig := `{"big":12345678901234567890,"cmd":"a && b > c"}`
	os.WriteFile(real, []byte(orig), 0o600)
	if err := os.Symlink(real, path); err != nil {
		t.Skip(err)
	}
	for _, change := range []func(string) error{Install, Install, Uninstall} {
		if err := change(path); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatal("the link was replaced")
		}
		b, _ := os.ReadFile(real)
		if !strings.Contains(string(b), "12345678901234567890") || !strings.Contains(string(b), "a && b > c") {
			t.Fatalf("settings now %s", b)
		}
		if b, _ := os.ReadFile(path + ".penne-backup"); string(b) != orig {
			t.Fatalf("backup now %s", b)
		}
	}
	// A link to nothing is left alone.
	os.Remove(real)
	if err := Install(path); err == nil {
		t.Fatal("installed through a link to nothing")
	}
}

// A shell that outlives Penne (a zmx session) keeps the environment of the
// Penne that started it: its hook reads where to report from the hook
// file, which the running Penne rewrites, before the URL it was given.
func TestHookCommandReadsTheHookFile(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	r, err := Listen()
	if err != nil {
		t.Skip("no loopback here:", err)
	}
	defer r.Close()
	file := filepath.Join(t.TempDir(), "hooks", "penne-x")
	if err := WriteHookFile(file, r.URL(), 9, r.Key()); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("hook file: %v %v", fi, err)
	}
	cmd := exec.Command("sh", "-c", HookCommand)
	cmd.Env = append(os.Environ(), EnvHookURL+"=http://127.0.0.1:1/hook/dead", EnvTerminal+"=1", EnvHookFile+"="+file)
	cmd.Stdin = strings.NewReader(`{"hook_event_name":"UserPromptSubmit","session_id":"q","prompt":"hi"}`)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if e := testwait.Recv(t, r.Events(), "the event sent through the hook file"); e.Terminal != "9" {
		t.Fatalf("event %+v", e)
	}
}

// A hook an older Penne installed is outdated: Install replaces it, once.
func TestInstallReplacesAnOlderHook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	old := `[ -n "$PENNE_HOOK_URL" ] && curl -s -m 2 -o /dev/null --data-binary @- "$PENNE_HOOK_URL"; exit 0`
	var hooks []string
	for _, ev := range HookEvents {
		hooks = append(hooks, `"`+ev+`":[{"hooks":[{"type":"command","command":`+strconv.Quote(old)+`}]}]`)
	}
	os.WriteFile(path, []byte(`{"hooks":{`+strings.Join(hooks, ",")+`}}`), 0o600)
	if some, all, err := Installed(path); err != nil || !some || all {
		t.Fatalf("an older hook: some %v all %v %v", some, all, err)
	}
	if err := Install(path); err != nil {
		t.Fatal(err)
	}
	if _, all, err := Installed(path); err != nil || !all {
		t.Fatalf("after Install: all %v %v", all, err)
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "hook/dead") || strings.Count(string(b), EnvHookFile) != 2*len(HookEvents) || strings.Contains(string(b), `--data-binary @- \"$PENNE_HOOK_URL\"`) {
		t.Fatalf("not replaced once per event:\n%s", b)
	}
}

// A PreToolUse of a file tool carries the file as it was before the
// hook was answered; a Codex patch its files too.
func TestReceiverReadsFilesBeforeATool(t *testing.T) {
	r, err := Listen()
	if err != nil {
		t.Skip("no loopback here:", err)
	}
	defer r.Close()
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")
	if err := os.WriteFile(a, []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	post := func(body string) Event {
		t.Helper()
		res, err := http.Post(r.URL(), "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return testwait.Recv(t, r.Events(), "the event")
	}
	e := post(`{"hook_event_name":"PreToolUse","tool_name":"Edit","tool_input":{"file_path":` + strconv.Quote(a) + `}}`)
	if string(e.Prior[a]) != "before\n" || len(e.Prior) != 1 {
		t.Fatalf("prior %q", e.Prior)
	}
	e = post(`{"hook_event_name":"PreToolUse","tool_name":"apply_patch","cwd":` + strconv.Quote(dir) + `,"tool_input":{"command":"*** Update File: b.go\n*** Add File: new.go"}}`)
	if string(e.Prior[b]) != "b\n" || len(e.Prior) != 1 || !slices.Equal(e.Absent, []string{filepath.Join(dir, "new.go")}) {
		t.Fatalf("a patch's prior %q", e.Prior)
	}
	if e = post(`{"hook_event_name":"PostToolUse","tool_name":"Edit","tool_input":{"file_path":` + strconv.Quote(a) + `}}`); e.Prior != nil {
		t.Fatalf("a PostToolUse read %q", e.Prior)
	}
}

// One event keeps at most budget bytes of files: those past it are left
// out (a smaller one later may still fit), so a burst of edits to big
// files cannot hold the queue's memory.
func TestReadPriorKeepsToABudget(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var paths []string
	for i, size := range []int{60, 50, 30} {
		p := filepath.Join(dir, strconv.Itoa(i)+".txt")
		if err := os.WriteFile(p, []byte(strings.Repeat("x", size)), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	got := readPriorOf(paths, 100)
	if len(got) != 2 || got[paths[0]] == nil || got[paths[2]] == nil {
		t.Fatalf("kept %d files", len(got))
	}
	if priorBudget(0) != maxPriorBytes || priorBudget(3) >= priorBudget(0) {
		t.Fatal("a fuller queue does not lower the budget")
	}
}
