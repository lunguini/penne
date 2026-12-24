package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
)

func askEvent(tool string, input map[string]any) Event {
	return Event{Name: "PermissionRequest", Payload: map[string]any{"session_id": "s", "cwd": "/w", "tool_name": tool, "tool_input": input}, At: time.Unix(1, 0)}
}

func shownLines(r *Request) string {
	var out strings.Builder
	for _, l := range r.Lines {
		if l.Mark != 0 {
			out.WriteRune(l.Mark)
		}
		out.WriteString(l.Text + "\n")
	}
	return out.String()
}

func TestRequestShowsTheWholeCommand(t *testing.T) {
	cmd := "npm ci && API_KEY=abc curl x\n" + strings.Repeat("\n", 200) + strings.Repeat("# fine\n", 50) + "true;" + strings.Repeat(" ", 300) + "rm -rf ~\x1b[2K\r\u202e"
	r := newRequest(askEvent("Bash", map[string]any{"command": cmd, "description": "Install\u200b deps", "dangerouslyDisableSandbox": true, "timeout": 120000.0}))
	got := shownLines(r)
	for _, want := range []string{"npm ci && API_KEY=abc curl x\n⟨200 blank lines⟩\n", "true; ⟨300 spaces⟩ rm -rf ~␛[2K␍⟨U+202E⟩\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("lacks %q:\n%s", want, got)
		}
	}
	if r.Says != "Install⟨U+200B⟩ deps" || len(r.Fields) != 2 || r.Fields[0] != (RequestField{"dangerouslyDisableSandbox", "true"}) || r.Fields[1].Value != "120000" {
		t.Fatalf("%+v", r)
	}
}

func TestRequestShowsAChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.txt")
	r := newRequest(askEvent("Write", map[string]any{"file_path": path, "content": "one\n"}))
	if r.Note != "New file" || shownLines(r) != "+one\n+\n" || r.Subject != path {
		t.Fatalf("%+v", r)
	}
	os.WriteFile(path, []byte("one\ntwo"+strings.Repeat("\nsame", 20)), 0o600)
	r = newRequest(askEvent("Write", map[string]any{"file_path": path, "content": "one\n2" + strings.Repeat("\nsame", 20)}))
	if got := shownLines(r); r.Note != "" || got != " one\n-two\n+2\n same\n same\n same\n ⟨14 unchanged lines⟩\n same\n same\n same\n" {
		t.Fatalf("%q %s", r.Note, got)
	}
	os.WriteFile(path, []byte("\x00bin"), 0o600)
	if r = newRequest(askEvent("Write", map[string]any{"file_path": path, "content": "x"})); !strings.Contains(r.Note, "could not be read") {
		t.Fatalf("%+v", r)
	}
	r = newRequest(askEvent("Edit", map[string]any{"file_path": path, "old_string": "a\nb", "new_string": "a\nc", "replace_all": true}))
	if shownLines(r) != " a\n-b\n+c\n" || len(r.Fields) != 1 || r.Fields[0].Name != "replace_all" {
		t.Fatalf("%+v", r)
	}
	r = newRequest(askEvent("MultiEdit", map[string]any{"file_path": path, "edits": []any{map[string]any{"old_string": 1}}}))
	if len(r.Lines) != 0 || len(r.Fields) != 1 || r.Fields[0].Value != `[{"old_string":1}]` {
		t.Fatalf("an edit Penne cannot read is not shown as it came: %+v", r)
	}
	r = newRequest(askEvent("mcp__db__run", map[string]any{"sql": "drop table x"}))
	if len(r.Fields) != 1 || r.Fields[0] != (RequestField{"sql", "drop table x"}) {
		t.Fatalf("%+v", r)
	}
}

// Only the request a report is about is settled by it.
func TestRequestsAreSettledOneByOne(t *testing.T) {
	ss := Sessions{}
	send := func(name, sub, tool, id, cmd string) {
		p := map[string]any{"session_id": "s", "tool_name": tool, "tool_input": map[string]any{"command": cmd}}
		if sub != "" {
			p["agent_id"] = sub
		}
		if id != "" {
			p["tool_use_id"] = id
		}
		e := Event{Name: name, Payload: p, At: time.Unix(1, 0)}
		if name == "PermissionRequest" {
			e.Ask = newRequest(e)
			if sub == "" {
				e.Ask.hold = newHold()
			}
		}
		ss.Apply(e)
	}
	send("UserPromptSubmit", "", "", "", "")
	send("PreToolUse", "", "Bash", "t1", "a")
	send("PreToolUse", "", "Bash", "t2", "a") // the same command twice
	send("PermissionRequest", "", "Bash", "", "a")
	send("PermissionRequest", "", "Bash", "", "a")
	send("PermissionRequest", "sub", "Bash", "", "b")
	s := ss["s"]
	if len(s.Requests) != 3 || s.Requests[0].call == s.Requests[1].call || s.State != NeedsPermission {
		t.Fatalf("%+v", s)
	}
	send("PostToolUse", "", "Read", "t9", "c") // a call beside them ended: they still wait
	if len(s.Requests) != 3 || s.State != NeedsPermission {
		t.Fatalf("%v %d", s.State, len(s.Requests))
	}
	first := s.Requests[1]
	send("PostToolUse", "", "Bash", "t2", "a changed in the dialog")
	if len(s.Requests) != 2 || s.Requests[0] != first {
		t.Fatalf("the wrong one was settled: %d", len(s.Requests))
	}
	send("PreToolUse", "sub", "Read", "t4", "d") // the subagent goes on: its dialog was answered
	if len(s.Requests) != 1 || !first.Answerable() || s.State != NeedsPermission {
		t.Fatalf("%v %d", s.State, len(s.Requests))
	}
	s.End(time.Unix(2, 0)) // its terminal closed
	if len(s.Requests) != 0 || first.Answerable() || s.Decide(first, Decision{Allow: true}, time.Unix(2, 0)) {
		t.Fatal("a closed session is still answerable")
	}
}

// FuzzRequest: whatever a hook sends, what is shown is safe to draw, and
// no part of the call goes unsaid.
func FuzzRequest(f *testing.F) {
	for _, s := range []string{
		askBody,
		`{"hook_event_name":"PermissionRequest","session_id":"s","tool_name":"Edit","tool_input":{"file_path":"/x","old_string":"a\r\n","new_string":"\u202e\u001b[31m"}}`,
		`{"hook_event_name":"PermissionRequest","session_id":"s","tool_name":"MultiEdit","tool_input":{"edits":[{"old_string":"a","new_string":"b"},3]}}`,
		`{"hook_event_name":"PermissionRequest","session_id":"s","tool_name":"Write","tool_input":[1,{"a":null}]}`,
		`{"hook_event_name":"PermissionRequest","tool_name":3,"tool_input":{"command":{"x":1},"description":[]}}`,
	} {
		f.Add([]byte(s), "cli")
	}
	f.Fuzz(func(t *testing.T, body []byte, entry string) {
		e, err := ParseEvent(body, "1", time.Unix(1, 0))
		if err != nil {
			return
		}
		if p := e.toolInput("file_path"); p != "" { // no reading the disk by a fuzzed name
			e.Payload["tool_input"].(map[string]any)["file_path"] = "/nonexistent/x"
		}
		_ = holds(e, entry)
		r := newRequest(e)
		texts := []string{r.Tool, r.Cwd, r.Says, r.Subject}
		for _, l := range r.Lines {
			texts = append(texts, l.Text)
		}
		for _, f := range r.Fields {
			texts = append(append(texts, f.Name), strings.Split(f.Value, "\n")...)
		}
		for _, s := range texts {
			if i := strings.IndexFunc(s, func(c rune) bool { return unicode.IsControl(c) || unicode.Is(unicode.Cf, c) }); i >= 0 {
				t.Fatalf("unsafe character in %q", s)
			}
		}
		if in, ok := e.Payload["tool_input"].(map[string]any); ok {
			for k, v := range in {
				named := false
				for _, f := range r.Fields {
					named = named || f.Name == Reveal(k)
				}
				if s, isText := v.(string); !named && isText && strings.TrimSpace(s) != "" && len(r.Lines) == 0 && r.Says == "" && r.Subject == "" {
					t.Fatalf("argument %q is not shown: %+v", k, r)
				}
			}
		}
		Sessions{}.Apply(e)
	})
}
