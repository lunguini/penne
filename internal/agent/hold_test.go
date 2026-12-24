package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/penne/internal/testwait"
)

const askBody = `{"hook_event_name":"PermissionRequest","session_id":"s","cwd":"/w","tool_name":"Bash","tool_input":{"command":"touch x"}}`

func listenForTest(t *testing.T) *Receiver {
	t.Helper()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	r, err := Listen()
	if err != nil {
		t.Skip("no loopback here:", err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

// runHook runs the hook Penne installs for PermissionRequest as Claude Code
// does, and returns what it prints once it ends.
func runHook(ctx context.Context, t *testing.T, body string, env ...string) <-chan string {
	t.Helper()
	cmd := exec.CommandContext(ctx, "sh", "-c", AdapterOf(Claude).Command("PermissionRequest"))
	cmd.Env = append(os.Environ(), EnvTerminal+"=1", EnvHookFile+"=", "CLAUDE_CODE_ENTRYPOINT=cli")
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin = strings.NewReader(body)
	out := make(chan string, 1)
	go func() {
		b, err := cmd.Output()
		if err != nil && ctx.Err() == nil {
			b = append(b, " failed: "+err.Error()...)
		}
		out <- string(b)
	}()
	return out
}

func hookEnv(r *Receiver) []string {
	return []string{EnvHookURL + "=" + r.URL(), EnvHookKey + "=" + r.Key()}
}

func TestHookWaitsForTheUsersAnswer(t *testing.T) {
	r := listenForTest(t)
	for _, c := range []struct {
		d    Decision
		want string
	}{
		{Decision{Allow: true}, `{"hookSpecificOutput":{"decision":{"behavior":"allow"},"hookEventName":"PermissionRequest"}}`},
		{Decision{Reason: "use `git clean`\nplease"}, `{"hookSpecificOutput":{"decision":{"behavior":"deny","message":"The user refused this: use ` + "`git clean`" + `\nplease"},"hookEventName":"PermissionRequest"}}`},
	} {
		out := runHook(t.Context(), t, askBody, hookEnv(r)...)
		ss := Sessions{}
		ss.Apply(testwait.Recv(t, r.Events(), "the request"))
		s := ss["s"]
		if s.State != NeedsPermission || len(s.Requests) != 1 || !s.Requests[0].Answerable() {
			t.Fatalf("session %+v", s)
		}
		req := s.Requests[0]
		if !s.Decide(req, c.d, time.Now()) {
			t.Fatal("not answered")
		}
		if s.State != Working || len(s.Requests) != 0 || s.Decide(req, c.d, time.Now()) || req.Answerable() {
			t.Fatalf("after the answer %+v", s)
		}
		if got := testwait.Recv(t, out, "the hook's output"); got != c.want {
			t.Fatalf("hook printed %s", got)
		}
	}
}

// Every other end is no decision, so the agent's own dialog stands.
func TestHookEndsWithoutADecision(t *testing.T) {
	r := listenForTest(t)
	ended := func(out <-chan string, how string) {
		t.Helper()
		if got := testwait.Recv(t, out, how); got != "" {
			t.Fatalf("%s: the hook printed %q", how, got)
		}
	}
	ss := Sessions{}
	next := func() { t.Helper(); ss.Apply(testwait.Recv(t, r.Events(), "an event")) }

	// The call's result says the dialog was answered in the terminal.
	out := runHook(t.Context(), t, askBody, hookEnv(r)...)
	next()
	ss.Apply(Event{Name: "PostToolUse", Payload: map[string]any{"session_id": "s", "tool_name": "Bash", "tool_input": map[string]any{"command": "touch x"}}})
	ended(out, "answered in the terminal")
	next() // the hold's end
	if s := ss["s"]; s.State != Working || len(s.Requests) != 0 {
		t.Fatalf("%+v", s)
	}

	// The agent stops the hook: Escape in its dialog.
	ctx, cancel := context.WithCancel(t.Context())
	out = runHook(ctx, t, askBody, hookEnv(r)...)
	next()
	req := ss["s"].Requests[0]
	testwait.Until(t, "the hook to wait", req.hold.isClaimed)
	req.HandBack() // typing in the terminal, as the user does to answer there
	if req.Answerable() || ss["s"].Decide(req, Decision{Allow: true}, time.Now()) {
		t.Fatal("answered while the user answers in the terminal")
	}
	req.hold.leave() // what the lost connection does (killing sh leaves its curl here)
	cancel()
	<-out
	next()
	if s := ss["s"]; s.State != NeedsInput || len(s.Requests) != 0 {
		t.Fatalf("after Escape %+v", s)
	}

	// Penne quits.
	out = runHook(t.Context(), t, askBody, hookEnv(r)...)
	next()
	req = ss["s"].Requests[0]
	testwait.Until(t, "the hook to wait", req.hold.isClaimed)
	r.Close()
	ended(out, "Penne quit")
	if req.Answerable() {
		t.Fatal("still answerable")
	}
	ended(runHook(t.Context(), t, askBody, hookEnv(r)...), "Penne is gone")
}

func TestLostConnectionEndsTheHold(t *testing.T) {
	r := listenForTest(t)
	e, _ := ParseEvent([]byte(askBody), "1", time.Now())
	e.Ask = newRequest(e)
	ticket := r.hold(&e, "cli")
	ctx, cancel := context.WithCancel(t.Context())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, r.URL()+"/"+ticket, http.NoBody)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	testwait.Until(t, "the hook to wait", e.Ask.hold.isClaimed)
	resp, err := http.Get(r.URL() + "/" + ticket) // a ticket is good for one hook
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a second taker got %d", resp.StatusCode)
	}
	cancel()
	<-done
	if over := testwait.Recv(t, r.Events(), "the hold's end"); over.over != e.Ask.hold || !e.Ask.hold.wasLeft() {
		t.Fatalf("event %+v", over)
	}
}

// Where the agent's dialog waits for its hooks, or nobody is at it, the
// hook ends at once.
func TestHookIsNotHeldWhereThatFreezesTheAgent(t *testing.T) {
	r := listenForTest(t)
	with := func(extra string) string { return strings.Replace(askBody, `"cwd"`, extra+`,"cwd"`, 1) }
	for name, c := range map[string]struct {
		body string
		env  []string
	}{
		"a subagent":          {with(`"agent_id":"a1"`), nil},
		"an odd subagent":     {with(`"agent_id":7`), nil},
		"claude -p":           {askBody, []string{"CLAUDE_CODE_ENTRYPOINT=sdk-cli"}},
		"an unknown start":    {askBody, []string{"CLAUDE_CODE_ENTRYPOINT="}},
		"no terminal":         {askBody, []string{EnvTerminal + "="}},
		"no key":              {askBody, []string{EnvHookKey + "="}},
		"a question":          {strings.Replace(askBody, `"Bash"`, `"AskUserQuestion"`, 1), nil},
		"a plan":              {strings.Replace(askBody, `"Bash"`, `"ExitPlanMode"`, 1), nil},
		"an unreadable input": {strings.Replace(askBody, `{"command":"touch x"}`, `"touch x"`, 1), nil},
	} {
		out := runHook(t.Context(), t, c.body, append(hookEnv(r), c.env...)...)
		if got := testwait.Recv(t, out, name); got != "" {
			t.Fatalf("%s: printed %q", name, got)
		}
		e := testwait.Recv(t, r.Events(), name)
		if e.Ask == nil || name != "no key" && e.Ask.Answerable() {
			t.Fatalf("%s: %+v", name, e.Ask)
		}
	}
	if got := AdapterOf(Codex).Command("PermissionRequest"); strings.Contains(got, EnvHookKey) {
		t.Fatal("Codex's prompt waits for its hooks: its hook must not wait")
	}
}

// Another program on the port of a Penne that quit gets no say: it does
// not know the key, and neither the environment's nor an empty one helps.
func TestHookRefusesAnImpostor(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	allow := Decision{Allow: true}.body()
	for _, answer := range []string{allow, ":" + allow, "guess:" + allow, "guess:t"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			for _, v := range req.Header {
				if strings.Contains(strings.Join(v, " "), "sesame") {
					t.Error("the hook sent its key")
				}
			}
			_, _ = w.Write([]byte(answer))
		}))
		for _, key := range []string{"sesame", ""} {
			out := runHook(t.Context(), t, askBody, EnvHookURL+"="+srv.URL, EnvHookKey+"="+key)
			if got := testwait.Recv(t, out, "the hook"); got != "" {
				t.Fatalf("key %q, answer %q: the hook printed %q", key, answer, got)
			}
		}
		srv.Close()
	}
}

func TestHoldsAreBounded(t *testing.T) {
	r := listenForTest(t)
	for i := range maxHolds + 1 {
		e, _ := ParseEvent([]byte(askBody), "1", time.Now())
		e.Ask = newRequest(e)
		if got := r.hold(&e, "cli") != ""; got != (i < maxHolds) {
			t.Fatalf("request %d held: %v", i, got)
		}
	}
}

func TestInstallWaitsOnlyForPermissions(t *testing.T) {
	path := t.TempDir() + "/settings.json"
	if err := Install(path); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	var s struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string
				Timeout int
			}
		}
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	for ev, groups := range s.Hooks {
		h := groups[0].Hooks[0]
		if waits := h.Command == WaitingHookCommand; waits != (ev == "PermissionRequest") || waits != (h.Timeout > 5) {
			t.Fatalf("%s: %+v", ev, h)
		}
	}
	// The hook of the Penne before this one is outdated.
	old := strings.Replace(string(b), jsonString(WaitingHookCommand), jsonString(HookCommand), 1)
	if old == string(b) {
		t.Fatal("no waiting hook in the settings")
	}
	os.WriteFile(path, []byte(old), 0o600)
	if some, all, err := Installed(path); err != nil || !some || all {
		t.Fatalf("some %v all %v %v", some, all, err)
	}
}

func jsonString(s string) string { return jsonText(s) }
