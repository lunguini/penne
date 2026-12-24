package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/editor"
)

// What Penne writes for the user while an agent's call waits to be allowed
// is the user's: Reject asks before it takes it out. A save that leaves a
// text the session's edits made is nobody else's.
func TestReviewKnowsPennesOwnWrites(t *testing.T) {
	t.Parallel()
	open := func(a *liveAgent) *openFile {
		selectPath(t, a.d, "a.txt")
		a.d.Send(key(flatte.KeyEnter))
		a.d.Settle()
		return a.d.State().currentFile().openFile
	}
	for name, c := range map[string]struct {
		write func(a *liveAgent) // while the call waits
		asks  bool
	}{
		"nothing": {write: func(*liveAgent) {}},
		"a save": {asks: true, write: func(a *liveAgent) {
			open(a)
			a.d.State().currentFile().doc.SetCursor(at(8, 0), false)
			typeText(a.d, "MINE ")
			a.d.Send(cmdKey('s'))
			a.d.Settle()
		}},
		"a save of the same text": {write: func(a *liveAgent) {
			open(a)
			typeText(a.d, "x")
			a.d.Send(key(flatte.KeyBackspace))
			a.d.Send(cmdKey('s'))
			a.d.Settle()
		}},
		"a change across files": {asks: true, write: func(a *liveAgent) {
			f, s := open(a), a.d.State()
			text := f.doc.Text().WithLines(strings.Split(strings.TrimSuffix(strings.Replace(listBase, "nine", "MINE nine", 1), "\n"), "\n"))
			s.runSteps("Rename", []changeStep{{name: "a.txt", path: s.diskPath("a.txt"), win: hubWindow{s, a.fx}, file: f, version: f.doc.Version(),
				disk: s.saveEdit(f, text), edit: func(w hubWindow, f *openFile) {
					w.s.replaceInFile(f, []editor.Replacement{{From: at(8, 0), To: at(8, 0), Text: "MINE "}}, w.fx)
				}}}, a.fx, func(*State, error) {})
			a.d.Settle()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := follow(t, listRepo(t, nil))
			a.start()
			in := map[string]any{"file_path": filepath.Join(a.root, "a.txt")}
			a.report("PreToolUse", "tool_name", "Edit", "tool_input", in)
			c.write(a)
			now := readFile(t, a.root, "a.txt")
			if strings.Contains(now, "MINE nine") != c.asks {
				t.Fatalf("not written: %q", now)
			}
			a.write("a.txt", strings.Replace(now, "two", "TWO", 1)) // allowed
			a.report("PostToolUse", "tool_name", "Edit", "tool_input", in)
			tick(a.d)
			dv := openReview(t, a.d, a.root)
			if dv.later != c.asks || dv.unsure != "" {
				t.Fatalf("later %v, unsure %q", dv.later, dv.unsure)
			}
			clickText(t, a.d, "TWO", 0, 0, flatte.MouseLeft, 1)
			clickText(t, a.d, "Reject", 0, 0, flatte.MouseLeft, 1)
			if asked := quitAlert(t, a.d) != nil; asked != c.asks {
				t.Fatalf("asked %v", asked)
			}
		})
	}
}
