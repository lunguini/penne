package agent

import (
	"strings"
	"testing"
	"time"
)

// FuzzApply folds arbitrary hook bodies (one per line) into sessions and
// reads them back the way the Agents pane does: nothing a hook sends may
// panic the app.
func FuzzApply(f *testing.F) {
	for _, s := range []string{
		`{"hook_event_name":"UserPromptSubmit","session_id":"a","prompt":"fix it","cwd":"/x"}`,
		`{"hook_event_name":"PreToolUse","session_id":"a","tool_name":"Edit","tool_input":{"file_path":"/x/a.go"}}` + "\n" +
			`{"hook_event_name":"PostToolUse","session_id":"a","tool_name":"apply_patch","tool_input":{"input":"*** Update File: b.go\n*** Move to: \n"},"cwd":"/x"}`,
		`{"hook_event_name":"SubagentStart","session_id":"a","agent_id":"s","agent_type":"x"}` + "\n" + `{"hook_event_name":"SubagentStop","session_id":"a","agent_id":"s"}`,
		`{"hook_event_name":"Notification","session_id":"a","notification_type":"permission_prompt","message":""}` + "\n" + `{"hook_event_name":"Stop","session_id":"a"}` + "\n" + `{"hook_event_name":"SessionEnd","session_id":"a"}`,
		`{"hook_event_name":"PreToolUse","session_id":"a","tool_name":"Bash","tool_use_id":"t","tool_input":{"command":"cd x && go test $(go list ./...) 2>&1 | tail"}}` + "\n" +
			`{"hook_event_name":"PostToolUseFailure","session_id":"a","tool_name":"Bash","tool_use_id":"t","tool_input":{"command":"cat <<'E'\na\nE\nnpm test"},"error":"Exit code 1\ncd: x"}`,
		`{"hook_event_name":"BeforeTool","session_id":"g","tool_name":7,"tool_input":[1]}`,
	} {
		f.Add(s, uint8(0))
		f.Add(s, uint8(2))
	}
	f.Fuzz(func(t *testing.T, bodies string, kind uint8) {
		ss := Sessions{}
		at := time.Unix(1_700_000_000, 0)
		for i, b := range strings.Split(bodies, "\n") {
			e, err := ParseEvent([]byte(b), "1", at.Add(time.Duration(i)*time.Second))
			if err != nil {
				continue
			}
			e.Agent = Kind(kind % 4)
			ss.Apply(e)
		}
		for _, s := range ss.Ordered() {
			_, _, _ = s.Title(), s.Now(), s.Dirs()
			_ = s.Detailed()
			_ = s.Empty()
			s.End(at.Add(time.Hour))
		}
		kept := ss.Keep("/x")
		again := Sessions{}
		again.Restore("/x", kept)
		again.Ordered()
	})
}
