package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/semdiff"
	"github.com/lunguini/penne/internal/vcs"
)

// A session's line says what it did last in the past once its turn is
// over ("Ran go test ./..."), and in the present while it runs.
func TestSessionLastCallToldInTheRightTense(t *testing.T) {
	t.Parallel()
	d := flatest.Start(App(testState(t, copyFixture(t), withReports(t))), 140)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	sess := &agent.Session{ID: "s", Goal: "ship it", Activity: "Running go test ./...", ActivityPast: "Ran go test ./...", State: agent.Idle, Reported: true}
	s.agents.sessions["s"] = sess
	for _, c := range []struct {
		state agent.State
		want  string
	}{{agent.Idle, "Ran go test ./..."}, {agent.Errored, "Ran go test ./..."}, {agent.Open, "Ran go test ./..."}, {agent.Working, "Running go test ./..."}, {agent.NeedsPermission, "Running go test ./..."}} {
		sess.State = c.state
		d.Send(flatte.ResizeEvent{Width: 140, Height: 40})
		text := frameText(d.Frame())
		if !strings.Contains(text, c.want) {
			t.Fatalf("%v: the pane lacks %q:\n%s", c.state, c.want, text)
		}
		if other := "Running go test ./..."; c.want != other && strings.Contains(text, other) {
			t.Fatalf("%v: the pane still says %q", c.state, other)
		}
	}
}

// In the terminal version the title field and the empty page show the
// keymap's own chord for Go to File and Open, not a hard-wired one.
func TestTerminalChordsFollowTheKeymap(t *testing.T) {
	t.Parallel()
	d := flatest.Start(App(testState(t, copyFixture(t))), 120)
	t.Cleanup(d.Close)
	d.Settle() // the empty page shows once no file is known to be open
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	d.Send(flatte.ResizeEvent{Width: 120, Height: 40})
	goToFile, open := s.chord(mGoToFile), s.chord(mOpen)
	if goToFile == "⌃P" {
		t.Fatalf("the IntelliJ preset's chord is %q: the test proves nothing", goToFile)
	}
	text := frameText(d.Frame())
	for _, want := range []string{"Search anything", goToFile, "Go to file  " + goToFile, "Open a file  " + open} {
		if !strings.Contains(text, want) {
			t.Fatalf("the frame lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "⌃P") {
		t.Fatalf("still ⌃P:\n%s", text)
	}
}

// A line that is wholly new has no "changed words" band: it would mark
// the whole line, saying nothing the line's own band has not.
func TestAddedLinesHaveNoChangedWordsBand(t *testing.T) {
	t.Parallel()
	compare := func(d *deps) { // a semantic result without word marks: every changed line fell back to whole-line marks
		d.semCompare = func(_ context.Context, _ string, _, _ []string, _ []diff.Op) semdiff.Result {
			return semdiff.Result{OK: true}
		}
	}
	root := gitWorkspace(t, map[string]string{"keep.txt": "keep\n"}, nil)
	if err := os.WriteFile(filepath.Join(root, "new.go"), []byte("package new\n\nfunc f() int {\n\treturn 1\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := openWorkspace(t, root, 200, compare)
	dv := openForDiff(t, d, "new.go")
	waitFor(t, d, "the semantic result", func(s *State) bool { return dv.semantic != nil && dv.semantic.OK })
	if raw := d.Frame().Content; strings.Contains(raw, "48;2;47;100;64") {
		t.Fatalf("an added line carries the changed-words band:\n%s", frameText(d.Frame()))
	}
}

// A problem's message too long for its row in the side pane begins at its
// start and ends in what is wrong, when a compiler says that last.
func TestProblemRowShowsTheMessagesStartAndEnd(t *testing.T) {
	t.Parallel()
	const message = "cannot use newReader(source, options) (value of type *reader) as io.ReadCloser value in assignment: no Close"
	fake := lsptest.New()
	fake.Diagnostics = func(u string, _ int32) []protocol.Diagnostic {
		if strings.HasSuffix(u, "/main.go") {
			return []protocol.Diagnostic{{Range: appRange(2, 6, 2, 14), Severity: protocol.DiagnosticSeverityError, Message: protocol.String(message), Source: protocol.NewOptional("compiler")}}
		}
		return nil
	}
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the diagnostics", func(*State) bool { return len(f.diagnostics.items) == 1 })
	d.Resize(110, 70)
	d.Send(cmdKey('m', flatte.ModShift))
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "cannot use") || !strings.Contains(frame, "… no") || strings.Contains(frame, "ReadCloser") {
		t.Fatalf("the row does not show the message's start and end:\n%s", frame)
	}
}

// The merge view's lines carry the file's syntax colours, each from where
// it is in the file as read: both sides of a conflict and its result.
func TestMergeViewHasSyntaxColours(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"main.go": "package main\n\nfunc main() {\n\tx := 0\n}\n"}, nil)
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, root, "switch", "-q", "-c", "topic")
	write("package main\n\nfunc main() {\n\tx := 2\n}\n")
	gitIn(t, root, "commit", "-qam", "topic")
	gitIn(t, root, "switch", "-q", "main")
	write("package main\n\nfunc main() {\n\tx := 1\n}\n")
	gitIn(t, root, "commit", "-qam", "main")
	gitTry(root, "merge", "topic")
	d := launch(t, root)
	d.Resize(200, 50)
	openCommitPane(t, d)
	waitFor(t, d, "the conflict", inArea(vcs.Conflicted, "main.go"))
	s := d.State()
	clickTarget(t, d, commitRowPrefix+strconv.Itoa(commitRowIndex(s, vcs.Conflicted, "main.go")))
	mv := s.shownMerge()
	if mv == nil {
		t.Fatal("no merge view")
	}
	waitFor(t, d, "the merge", func(*State) bool { return !mv.loading })
	if len(mv.conflicts()) != 1 {
		t.Fatalf("conflicts %+v", mv.segs)
	}
	src := strings.Split(readFile(t, root, "main.go"), "\n")
	waitFor(t, d, "the colours", func(*State) bool {
		return len(mv.spans(2, src[2])) > 0 && len(mv.spans(4, src[4])) > 0 && len(mv.spans(6, src[6])) > 0
	}) // func main, ours, theirs
	seg := mv.conflicts()[0]
	for k, want := range map[int]int{0: -1, 1: 4, 2: -1, 3: 6, 4: -1} { // open: the markers and both sides, markers plain
		if got := mv.resultLine(seg, k); got != want {
			t.Errorf("result line %d is the file's %d, want %d", k, got, want)
		}
	}
	mv.choices[seg] = choiceTheirs
	if got := mv.resultLine(seg, 0); got != 6 {
		t.Errorf("theirs chosen: result line 0 is the file's %d, want 6", got)
	}
	mv.choices[seg] = choiceEdited
	mv.edited[seg] = []string{"x := 3"}
	if got := mv.resultLine(seg, 0); got != -1 {
		t.Errorf("typed by hand: result line 0 is the file's %d, want none", got)
	}
	if len(mv.spans(mv.segs[0].CommonLine(2), mv.segs[0].Common[2])) == 0 {
		t.Fatal("the common line is not coloured")
	}
}
