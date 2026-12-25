package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/vcs"
)

// Until the session is read nobody knows whether a file is open: the window
// does not say there is none, and then show one.
func TestStartDoesNotSayNoFileIsOpen(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.go": "package a\n"})
	state := stateAt(withState(t))
	const none = "No file open"
	d := flatest.Start(App(testState(t, root, state)), 140)
	if f := frameText(d.Frame()); strings.Contains(f, none) {
		t.Fatalf("said before the session was read:\n%s", f)
	}
	d.Settle()
	if f := frameText(d.Frame()); !strings.Contains(f, none) {
		t.Fatalf("not said once it was, with none open:\n%s", f)
	}
	d.Close()
	if d := flatest.Start(App(testState(t, root, stateOff())), 140); !strings.Contains(frameText(d.Settle()), none) {
		t.Fatal("not said with no session kept")
	}
}

// A session on a slow disk, or one that cannot be read, leaves no blank
// editor: it says that it loads, and then what there is.
func TestSlowOrUnreadableSessionIsNoBlankEditor(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.go": "package a\n"})
	a := App(testState(t, root))
	a.Tracer = flatte.UpdateTracer(func(name string) {
		if name == "settings.load" { // the first to land, after the clock below
			text, _ := layout.SolveAndCompose(a.State.paneView(0).editorPane(false, nil), 80, 20)
			if !strings.Contains(ansi.Strip(text), "Loading…") {
				t.Errorf("a long read is not said:\n%s", text)
			}
		}
	})
	d := flatest.Start(a, 140)
	d.Advance(saysLoadingAfter)
	if f := frameText(d.Frame()); !strings.Contains(f, "No file open") || strings.Contains(f, "Loading…") {
		t.Errorf("once read:\n%s", f)
	}
	d.Close()

	file := filepath.Join(t.TempDir(), "state") // a file where the folder should be
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d = flatest.Start(App(testState(t, root, func(o *deps) { o.stateDir = func() (string, error) { return file, nil } })), 140)
	defer d.Close()
	if f := frameText(d.Settle()); !strings.Contains(f, "No file open") || !strings.Contains(f, "Could not restore") {
		t.Errorf("unreadable:\n%s", f)
	}
}

// Another workspace in the same window: its branch and changes are read at
// once, and what git said of the one left is not shown on files of the same
// name.
func TestSwitchReadsGitAtOnce(t *testing.T) {
	t.Parallel()
	first := gitWorkspace(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}, map[string]string{"a.txt": "changed\n"})
	second := gitWorkspace(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}, map[string]string{"b.txt": "changed\n"})
	a := App(testState(t, first))
	var fx flatte.Effects[State]
	start := a.Init
	a.Init = func(s *State, e flatte.Effects[State]) { fx = e; start(s, e) }
	d := flatest.Start(a, 140)
	defer d.Close()
	d.Settle()
	s := d.State()
	if s.gitStates["a.txt"] != vcs.FileModified {
		t.Fatalf("first: %v", s.gitStates)
	}
	s.switchTo(switchTarget{root: second}, fx)
	if len(s.gitStates) != 0 {
		t.Errorf("the workspace left still colours the tree: %v", s.gitStates)
	}
	d.Settle() // no clock: nothing waits for the next look
	if s.gitStates["b.txt"] != vcs.FileModified || s.gitStates["a.txt"] != s.gitStates["none"] {
		t.Errorf("second: %v", s.gitStates)
	}
	if s.branches.info.Branch != "main" || realPath(s.branches.info.Top) != realPath(second) {
		t.Errorf("second's branch: %q of %q", s.branches.info.Branch, s.branches.info.Top)
	}
}
