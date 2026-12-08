package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func sec(n int) time.Time { return t0.Add(time.Duration(n) * time.Second) }

func TestListedSessionLifecycle(t *testing.T) {
	ss := Sessions{}
	l := Listed{SessionID: "s", Cwd: "/w/api", Name: "api-3f", Terminal: "2", Inside: true}
	for i, st := range []struct {
		status, waiting string
		want            State
	}{
		{"idle", "", Open}, {"busy", "", Working}, {"waiting", "permission prompt", NeedsPermission},
		{"busy", "", Working}, {"waiting", "input needed", NeedsInput}, {"busy", "", Working}, {"idle", "", Idle}, {"idle", "", Idle},
	} {
		l.Status, l.WaitingFor = st.status, st.waiting
		ch := ss.Observe([]Listed{l}, "/w", sec(5*i))
		s := ss["s"]
		if s.State != st.want || s.Title() != "api-3f" || s.Terminal != "2" || s.Root != "/w" || s.Empty() {
			t.Fatalf("%d: %+v", i, s)
		}
		if (len(ch) == 1) != (i < 7) {
			t.Fatalf("%d: %d changed", i, len(ch))
		}
	}
	last := ss["s"].Last
	ss.Observe([]Listed{l}, "/w", sec(60))
	if ss["s"].Last != last {
		t.Fatal("an unchanged session would be written out with every listing")
	}
	ss.Observe(nil, "/w", sec(65))
	if s := ss["s"]; s == nil || s.State != Done || s.Empty() || len(ss.Keep("/w")) != 1 {
		t.Fatalf("gone from the listing: %+v", ss["s"])
	}
	ss.Observe([]Listed{l}, "/w", sec(70)) // its process lingers
	if ss["s"].State != Done {
		t.Fatal("a lingering process brought it back")
	}
	ss.Observe([]Listed{l}, "/w", sec(120)) // resumed
	if ss["s"].State != Open {
		t.Fatalf("resumed: %v", ss["s"].State)
	}
}

func TestListedSessionsElsewhereAreNotKept(t *testing.T) {
	ss := Sessions{}
	ss.Observe([]Listed{{SessionID: "s", Status: "busy", Name: "x"}, {Status: "busy"}}, "/w", sec(0))
	if len(ss) != 1 || ss["s"].Root != "" || len(ss.Keep("/w")) != 0 {
		t.Fatalf("%+v", ss)
	}
	ss.Observe(nil, "/w", sec(5))
	if len(ss) != 0 {
		t.Fatal("an ended session elsewhere stays")
	}
	// One here that never worked leaves nothing to come back to.
	ss.Observe([]Listed{{SessionID: "s", Status: "idle", Name: "x", Inside: true}}, "/w", sec(10))
	ss.Observe(nil, "/w", sec(15))
	if len(ss) != 0 {
		t.Fatal("an empty session stays")
	}
}

func TestBackgroundListing(t *testing.T) {
	for state, want := range map[string]State{"working": Working, "blocked": NeedsInput, "failed": Errored, "done": Open, "stopped": Done} {
		ss := Sessions{}
		ss.Observe([]Listed{{SessionID: "s", State: state}}, "/w", sec(0))
		if ss["s"].State != want {
			t.Errorf("%s: %v", state, ss["s"].State)
		}
	}
}

// Reports know more: the listing settles only what they miss.
func TestReportsOutrankTheListing(t *testing.T) {
	ss := Sessions{}
	ss.Apply(ev("UserPromptSubmit", 0, "prompt", "refactor the lexer"))
	ss.Apply(ev("PreToolUse", 1, "tool_name", "Bash"))
	l := Listed{SessionID: "s1", Status: "idle", Name: "lexer-1", Cwd: "/other"}
	ss.Observe([]Listed{l}, "/w", sec(5)) // an old answer, perhaps
	s := ss["s1"]
	if s.State != Working || s.Title() != "refactor the lexer" || s.Cwd != "/repo" || s.Tool != "Bash" || s.Silent {
		t.Fatalf("%+v", s)
	}
	ss.Observe([]Listed{l}, "/w", sec(20)) // interrupted: nothing reports that
	if s.State != Idle || s.Tool != "" {
		t.Fatalf("interrupted: %v %q", s.State, s.Tool)
	}
	ss.Apply(ev("PermissionRequest", 30, "tool_name", "Bash"))
	l.Status = "waiting"
	l.WaitingFor = "permission prompt"
	ss.Observe([]Listed{l}, "/w", sec(60))
	if s.State != NeedsPermission {
		t.Fatalf("still asking: %v", s.State)
	}
	ss.Observe(nil, "/w", sec(29)) // asked for before the last report
	if s.State != NeedsPermission {
		t.Fatal("an older listing ended it")
	}
	ss.Observe(nil, "/w", sec(90)) // killed
	if s.State != Done {
		t.Fatalf("killed: %v", s.State)
	}
}

func TestSilentHooks(t *testing.T) {
	ss := Sessions{}
	l := Listed{SessionID: "s1", Status: "busy", Terminal: "0"}
	ss.Observe([]Listed{l}, "/w", sec(0))
	if ss["s1"].Silent {
		t.Fatal("silent at once")
	}
	ss.Observe([]Listed{l}, "/w", sec(10))
	if !ss["s1"].Silent {
		t.Fatal("not silent after working unreported")
	}
	ss.Apply(ev("PreToolUse", 11, "tool_name", "Bash"))
	if ss["s1"].Silent {
		t.Fatal("silent after a report")
	}
}

func TestUnderFindsTheTerminal(t *testing.T) {
	parents := map[int]int{50: 40, 40: 30, 30: 1, 60: 61, 61: 60}
	shells := map[int]string{30: "2"}
	if Under(50, parents, shells) != "2" || Under(30, nil, shells) != "2" || Under(60, parents, shells) != "" || Under(0, parents, shells) != "" {
		t.Fatal("wrong terminal")
	}
	if runtime.GOOS != "windows" && Parents(context.Background())[os.Getpid()] != os.Getppid() {
		t.Skip("ps is not allowed here")
	}
}

func TestListRunsClaude(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	// A full parallel run can be slow to start even this small script, so
	// the test allows more than List's own 5s.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	claude := filepath.Join(t.TempDir(), "claude")
	write := func(body string) {
		if err := os.WriteFile(claude, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(`[ "$*" = "agents --json" ] && echo '[{"sessionId":"a","pid":7,"status":"waiting","waitingFor":"dialog open","startedAt":1,"new":{}}]'`)
	ls, err := List(ctx, claude)
	if err != nil || len(ls) != 1 || ls[0].Pid != 7 || ls[0].WaitingFor != "dialog open" {
		t.Fatalf("%+v %v", ls, err)
	}
	write("echo 'No agents'")
	if _, err := List(ctx, claude); err == nil {
		t.Fatal("an old claude's answer passed")
	}
	if _, err := List(ctx, claude+"-none"); err == nil {
		t.Fatal("no claude passed")
	}
	if ClaudeOf("/opt/bin/claude --model x") != "/opt/bin/claude" || ClaudeOf("codex") != "claude" || ClaudeOf("") != "claude" {
		t.Fatal("wrong claude")
	}
}

// The administrator's settings are what Install would add.
func TestManagedHooksMatchInstalled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(ManagedHooks()), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, all, err := Installed(path); !all || err != nil {
		t.Fatalf("%v %v", all, err)
	}
	var v map[string]any
	if json.Unmarshal([]byte(ManagedHooks()), &v) != nil || strings.Contains(ManagedHooks(), "allowManagedHooksOnly") {
		t.Fatal("more than the hook")
	}
}

// A session in a zmx session no Penne terminal shows says which, until a
// terminal shows it.
func TestListedZmxSession(t *testing.T) {
	ss := Sessions{}
	ss.Observe([]Listed{{SessionID: "s", Status: "busy", Zmx: "work"}}, "/w", sec(0))
	if s := ss["s"]; s.Zmx != "work" || s.Terminal != "" {
		t.Fatalf("%+v", s)
	}
	ss.Observe([]Listed{{SessionID: "s", Status: "busy", Terminal: "3"}}, "/w", sec(5))
	if s := ss["s"]; s.Zmx != "" || s.Terminal != "3" {
		t.Fatalf("attached: %+v", s)
	}
}
