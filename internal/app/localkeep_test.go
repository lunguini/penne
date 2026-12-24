package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A workspace opened through a link, whose agent reports real paths: what
// the agent wrote is its own in Local History too, and an open review hears
// of each edit.
func TestAgentEditsThroughALinkedWorkspace(t *testing.T) {
	t.Parallel()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(listRepo(t, nil), link); err != nil {
		t.Skip(err)
	}
	a := followAt(t, link)
	s := a.d.State()
	a.start()
	a.edit("a.txt", listEdit)
	if got := s.outsideLabel("a.txt")(); !strings.HasPrefix(got, "Agent: ") {
		t.Errorf("Local History says %q", got)
	}
	dv := openReview(t, a.d, link)
	a.write("a.txt", strings.Replace(listEdit, "nine", "MINE", 1)) // someone else's
	tick(a.d)
	if !dv.later {
		t.Fatal("others' text is not told")
	}
	a.write("a.txt", listEdit)
	in := map[string]any{"file_path": filepath.Join(a.root, "a.txt")}
	a.report("PreToolUse", "tool_name", "Edit", "tool_input", in)
	a.write("a.txt", strings.Replace(listEdit, "ten", "TEN", 1))
	tick(a.d) // the diff reads the new text before the report says whose it is
	if !dv.later {
		t.Fatal("known before it was reported")
	}
	a.report("PostToolUse", "tool_name", "Edit", "tool_input", in)
	if dv.later || dv.unsure != "" {
		t.Errorf("the session's own edit is still in doubt: later %v, unsure %q", dv.later, dv.unsure)
	}
}
