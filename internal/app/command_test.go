package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/remote"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// commandsFake delivers requests as over a socket, then ends: the driver
// settles once every stream has.
type commandsFake chan remote.Event

// finishChord is Save and Finish's.
var finishChord = flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 's', Mod: flatte.ModSuper | flatte.ModShift}

func (c commandsFake) Events() <-chan remote.Event { return c }
func (c commandsFake) Close() error                { return nil }

// tell hands e to the Penne d runs, as its stream does.
func tell[S any](d *flatest.Driver[S], e remote.Event) {
	switch s := any(d.State()).(type) {
	case *Shell:
		s.commandEvent(e)
	case *State:
		s.commandEvent(e, s.shared().each()[0].fx)
	}
	d.Settle()
}

func asking(op remote.Op, wait bool, files ...remote.File) remote.Request {
	return remote.Request{Op: op, Wait: wait, Files: files}
}

func askedFile(path string, line ...int) remote.File {
	f := remote.File{Path: path}
	if len(line) > 0 {
		f.Line = line[0]
	}
	return f
}

// ask sends r as the command does and returns the call with its first
// answer.
func ask[S any](t *testing.T, d *flatest.Driver[S], r remote.Request) (*remote.Call, remote.Reply) {
	t.Helper()
	call := remote.Local(r)
	tell(d, remote.Event{Call: call})
	return call, answer(t, d, call)
}

func answer[S any](t *testing.T, d *flatest.Driver[S], call *remote.Call) remote.Reply {
	t.Helper()
	for range 5000 {
		d.Settle()
		select {
		case r := <-call.Replies():
			d.Settle()
			return r
		default:
			time.Sleep(time.Millisecond)
		}
	}
	t.Fatal("Penne did not answer")
	return remote.Reply{}
}

// waiting fails if call was answered since.
func waiting[S any](t *testing.T, d *flatest.Driver[S], call *remote.Call) {
	t.Helper()
	d.Settle()
	select {
	case r := <-call.Replies():
		t.Fatalf("the wait ended: %+v", r)
	default:
	}
}

func putFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// keyText is what the key window shows.
func keyText(d *flatest.Driver[Shell]) string {
	if f, ok := d.WindowFrame(d.State().key); ok {
		return frameText(f)
	}
	return frameText(d.Frame()) // the main window
}

const waitText = "A command is waiting for this"

func TestCommandWaitsForAFile(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "one\ntwo\nthree\n"}))
	msg := filepath.Join(realPath(t.TempDir()), "COMMIT_EDITMSG")
	putFile(t, msg, "\n# comment\n")
	d, sh := launchShell(t, root)
	was, err := os.Stat(msg)
	if err != nil {
		t.Fatal(err)
	}

	call, r := ask(t, d, asking(remote.Open, true, askedFile(msg)))
	if r.Done || r.Error != "" {
		t.Fatalf("answered %+v", r)
	}
	s := sh.keyWindow().s
	if !s.light || len(sh.order) != 2 || s.currentFile().path != "COMMIT_EDITMSG" {
		t.Fatalf("light %v, %d windows, shows %q", s.light, len(sh.order), s.currentFile().path)
	}
	if text := keyText(d); !strings.Contains(text, waitText+" file") {
		t.Fatalf("no sign of the wait:\n%s", text)
	}
	for _, r := range "fix" {
		d.Send(char(r))
	}
	waiting(t, d, call)
	d.Send(finishChord) // saves and closes
	if r := answer(t, d, call); !r.Done || r.Error != "" {
		t.Fatalf("ended with %+v", r)
	}
	if got := readFile(t, "", msg); got != "fix\n# comment\n" {
		t.Fatalf("the file has %q", got)
	}
	if now, err := os.Stat(msg); err != nil || !os.SameFile(was, now) {
		t.Fatal("saved as another file: crontab looks for the one it made")
	}
	if len(s.activeTabs()) != 0 {
		t.Fatalf("tabs %q", tabPaths(s))
	}
}

// The key does nothing while no command waits.
func TestFinishKeyNeedsAWait(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	before := d.State().currentFile().doc.Version()
	d.Send(finishChord)
	if s := d.State(); s.currentFile().doc.Version() != before || len(s.activeTabs()) != 1 {
		t.Fatalf("version %d of %d, tabs %q", s.currentFile().doc.Version(), before, tabPaths(s))
	}
}

func TestCommandWaitEndings(t *testing.T) {
	t.Parallel()
	closeTab := func(d *flatest.Driver[Shell]) { d.Send(flatte.MenuEvent{ID: mCloseTab}) }
	edit := func(d *flatest.Driver[Shell]) { d.Send(char('Z')) }
	button := func(d *flatest.Driver[Shell], n int) { d.Answer(flatte.DialogResult{Button: n}) }
	for name, c := range map[string]struct {
		do    func(*flatest.Driver[Shell], *Shell)
		text  string // the file after
		fails string
		waits bool
	}{
		"closed": {do: func(d *flatest.Driver[Shell], _ *Shell) { closeTab(d) }, text: "a\n"},
		"closed, saved when asked": {do: func(d *flatest.Driver[Shell], _ *Shell) {
			edit(d)
			closeTab(d)
			button(d, closeSave)
		}, text: "Za\n"},
		"closed without saving": {do: func(d *flatest.Driver[Shell], _ *Shell) {
			edit(d)
			closeTab(d)
			button(d, closeDiscard)
		}, text: "a\n"},
		"not closed after all": {do: func(d *flatest.Driver[Shell], _ *Shell) {
			edit(d)
			closeTab(d)
			button(d, closeCancel)
		}, text: "a\n", waits: true},
		"the window closed": {do: func(d *flatest.Driver[Shell], sh *Shell) {
			d.Send(flatte.WindowEvent{Kind: flatte.WindowCloseRequest, Window: sh.key})
		}, text: "a\n"},
		"the window closed, its edits kept or lost": {do: func(d *flatest.Driver[Shell], sh *Shell) {
			edit(d)
			d.Send(flatte.WindowEvent{Kind: flatte.WindowCloseRequest, Window: sh.key})
			if _, ok := d.Dialog(); ok {
				button(d, quitDiscard)
			}
		}, text: "a\n", fails: "not saved"},
		"the bar's button": {do: func(d *flatest.Driver[Shell], sh *Shell) {
			edit(d)
			sh.keyWindow().s.waitClick(idWaitDone, sh.keyWindow().fx)
		}, text: "Za\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
			d, sh := launchShell(t, root)
			call, r := ask(t, d, asking(remote.Open, true, askedFile(filepath.Join(root, "a.txt"))))
			if r.Error != "" || !sh.keyWindow().s.currentFile().ready() {
				t.Fatalf("answered %+v", r)
			}
			c.do(d, sh)
			if c.waits {
				waiting(t, d, call)
			} else if r := answer(t, d, call); !r.Done || c.fails == "" && r.Error != "" || !strings.Contains(r.Error, c.fails) {
				t.Fatalf("ended with %+v", r)
			}
			if got := readFile(t, "", filepath.Join(root, "a.txt")); got != c.text {
				t.Fatalf("the file has %q", got)
			}
		})
	}
}

// Two files are one wait; a caller that leaves is forgotten, the tab stays.
func TestCommandWaitsForAll(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}))
	d := openWorkspace(t, root, 160, withWindowURL)
	r := asking(remote.Open, true, askedFile(filepath.Join(root, "a.txt")), askedFile(filepath.Join(root, "b.txt")))
	r.Window = agent.WindowID(d.State().agents.url)
	call, _ := ask(t, d, r)
	d.Send(flatte.MenuEvent{ID: mCloseTab})
	waiting(t, d, call)
	d.Send(flatte.MenuEvent{ID: mCloseTab})
	if r := answer(t, d, call); !r.Done || r.Error != "" {
		t.Fatalf("%+v", r)
	}

	call, _ = ask(t, d, r)
	if !strings.Contains(frameText(d.Frame()), waitText) {
		t.Fatal("no bar")
	}
	tell(d, remote.Event{Call: call, Gone: true})
	if s := d.State(); s.waitedFor("b.txt") || tabPaths(s) != "a.txt b.txt" || strings.Contains(frameText(d.Frame()), waitText) {
		t.Fatalf("waits %v tabs %q", d.State().command.waits, tabPaths(d.State()))
	}
}

func TestCommandOpens(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": strings.Repeat("line\n", 50), "sub/b.txt": "b\n"}))
	other := realPath(restoreRoot(t, map[string]string{"c.txt": "c\n"}))
	d, sh := launchShell(t, root)
	first := sh.keyWindow()

	if _, r := ask(t, d, asking(remote.Open, false, remote.File{Path: filepath.Join(root, "a.txt"), Line: 42, Col: 3}, askedFile(filepath.Join(root, "new.txt")))); !r.Done || r.Error != "" {
		t.Fatalf("answered %+v", r)
	}
	if tabPaths(first.s) != "a.txt new.txt" || !first.s.currentFile().ready() {
		t.Fatalf("tabs %q, shows %+v", tabPaths(first.s), first.s.currentFile().err)
	}
	if cur := first.s.files["a.txt"]; first.s.viewForFile(cur).Cursor().Line != 41 || first.s.viewForFile(cur).Cursor().Col != 2 {
		t.Fatalf("caret at %+v", first.s.viewForFile(cur).Cursor())
	}
	if _, err := os.Stat(filepath.Join(root, "new.txt")); err == nil {
		t.Fatal("made before it was saved")
	}
	d.Send(char('x'))
	d.Send(flatte.MenuEvent{ID: mSave})
	d.Settle()
	if got := readFile(t, "", filepath.Join(root, "new.txt")); got != "x\n" {
		t.Fatalf("the new file has %q", got)
	}

	// Open already: only its line.
	ask(t, d, asking(remote.Open, false, askedFile(filepath.Join(root, "a.txt"), 7)))
	if s := first.s; s.currentFile().path != "a.txt" || s.currentFile().doc.Cursor().Line != 6 {
		t.Fatalf("shows %q at %+v", s.currentFile().path, s.currentFile().doc.Cursor())
	}
	// A folder and a file in it: its own window, the file a tab there.
	ask(t, d, asking(remote.Open, false, askedFile(other), askedFile(filepath.Join(other, "c.txt"), 1)))
	if s := sh.keyWindow().s; len(sh.order) != 2 || s.root != other || tabPaths(s) != "c.txt" {
		t.Fatalf("%d windows, root %q tabs %q", len(sh.order), s.root, tabPaths(s))
	}
}

func TestCommandRefuses(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n", "bin": "a\x00b"}))
	d, sh := launchShell(t, root)
	in := func(p string) remote.File { return askedFile(filepath.Join(root, p)) }
	for name, x := range map[string]struct {
		r    remote.Request
		says string
	}{
		"no folder":           {asking(remote.Open, false, in("no/x.txt")), "there is no folder"},
		"a device":            {asking(remote.Open, false, in("a.txt"), askedFile(os.DevNull)), "not a file"},
		"a folder waited for": {asking(remote.Open, true, in("")), "is a folder"},
		"folders compared":    {asking(remote.Diff, false, in(""), in("a.txt")), "is a folder"},
		"nothing compared":    {asking(remote.Diff, false, askedFile(os.DevNull), askedFile(os.DevNull)), "no file to compare"},
		"no merged file":      {asking(remote.Merge, true, in("l"), in("r"), in("b"), in("m")), "no such file"},
		"no repository":       {asking(remote.Review, false, in("")), "not in a git repository"},
	} {
		if _, r := ask(t, d, x.r); !r.Done || !strings.Contains(r.Error, x.says) {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if s := sh.keyWindow().s; len(sh.order) != 1 || tabPaths(s) != "" {
		t.Fatalf("it opened something: %q", tabPaths(s))
	}
	// One that turns out not to be text ends the wait at once.
	call, _ := ask(t, d, asking(remote.Open, true, in("bin")))
	if r := answer(t, d, call); !r.Done || !strings.Contains(r.Error, "Could not open") {
		t.Fatalf("a binary: %+v", r)
	}
}

func TestCommandFindRanks(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	other := realPath(restoreRoot(t, map[string]string{"c.txt": "c\n"}))
	d, sh := launchShell(t, root, withWindowURL)
	find := func(window, p string) int {
		r := asking(remote.Find, false, askedFile(p))
		r.Window = window
		_, reply := ask(t, d, r)
		return reply.Rank
	}
	own := agent.WindowID(sh.keyWindow().s.agents.url)
	if a, b, e, f := find("", other), find("", filepath.Join(root, "a.txt")), find(own, other), find("another", other); a != remote.RankAny || b != remote.RankHolds || e != remote.RankWindow || f != remote.RankAny {
		t.Fatalf("ranks %d %d %d %d", a, b, e, f)
	}
	// From its terminal a file opens there, wherever it is.
	r := asking(remote.Open, false, askedFile(filepath.Join(other, "c.txt")))
	r.Window = own
	ask(t, d, r)
	if s := sh.keyWindow().s; len(sh.order) != 1 || s.currentFile().path != filepath.Join(other, "c.txt") {
		t.Fatalf("%d windows, shows %q", len(sh.order), s.currentFile().path)
	}

	// In a terminal, only its own terminals reach Penne.
	tui := openWorkspace(t, root, 160, withWindowURL)
	if _, reply := ask(t, tui, asking(remote.Find, false, askedFile(root))); reply.Rank != 0 {
		t.Fatalf("a terminal's Penne offers itself: %+v", reply)
	}
}

func withWindowURL(d *deps) {
	d.listenAgents = func() (receiver, error) { return urlReceiver{fakeReceiver{closedEvents()}}, nil }
}

type urlReceiver struct{ fakeReceiver }

func (urlReceiver) URL() string { return "http://127.0.0.1:1/hook/this-window" }

func TestCommandDiff(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "one\ntwo\n"}))
	left := filepath.Join(realPath(t.TempDir()), "a.txt")
	putFile(t, left, "one\nTWO..old\n")
	d, sh := launchShell(t, root)
	show := func(a, b string) (string, *remote.Call) {
		call, r := ask(t, d, asking(remote.Diff, true, askedFile(a), askedFile(b)))
		if r.Error != "" {
			t.Fatal(r.Error)
		}
		waitForShell(t, d, "the comparison", func(sh *Shell) bool { dv := sh.keyWindow().s.shownDiff(); return dv != nil && dv.computed })
		return keyText(d), call
	}
	text, call := show(left, filepath.Join(root, "a.txt"))
	for _, want := range []string{"TWO..old", "a.txt (diff)", filepath.Base(filepath.Dir(left)) + "/a.txt ↔ ", waitText + " diff"} {
		if !strings.Contains(text, want) {
			t.Fatalf("no %q in\n%s", want, text)
		}
	}
	if len(sh.order) != 1 {
		t.Fatal("not in the workspace that holds the right side")
	}
	d.Send(finishChord)
	if r := answer(t, d, call); !r.Done || r.Error != "" {
		t.Fatalf("%+v", r)
	}
	if text, _ = show(os.DevNull, filepath.Join(root, "a.txt")); !strings.Contains(text, "New file a.txt") {
		t.Fatalf("an added file:\n%s", text)
	}
	if text, _ = show(left, os.DevNull); !strings.Contains(text, "Deleted") || !strings.Contains(text, "TWO..old") {
		t.Fatalf("a deleted file:\n%s", text)
	}
}

func TestCommandMerge(t *testing.T) {
	t.Parallel()
	const conflict = "head\n<<<<<<< ours\nour line\n=======\ntheir line\n>>>>>>> theirs\ntail\n"
	for name, inRepo := range map[string]bool{"in the repository": true, "on its own": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := conflictRepo(t, "merge")
			root = realPath(root)
			merged := filepath.Join(root, "a.txt")
			if !inRepo {
				merged = filepath.Join(realPath(t.TempDir()), "m.txt")
			}
			putFile(t, merged, conflict)
			d, _ := launchShell(t, root)
			req := asking(remote.Merge, true, askedFile("/l"), askedFile("/r"), askedFile("/b"), askedFile(merged))
			begin := func() *remote.Call {
				call, r := ask(t, d, req)
				if r.Done || r.Error != "" {
					t.Fatalf("%+v", r)
				}
				waitForShell(t, d, "the conflicts", func(sh *Shell) bool { mv := sh.keyWindow().s.shownMerge(); return mv != nil && !mv.loading })
				return call
			}
			call := begin()
			if text := keyText(d); !strings.Contains(text, waitText+" merge") || !strings.Contains(text, "our line") {
				t.Fatalf("no merge:\n%s", text)
			}
			d.Send(flatte.MenuEvent{ID: mCloseTab}) // given up
			if r := answer(t, d, call); !strings.Contains(r.Error, "not resolved") {
				t.Fatalf("a closed merge: %+v", r)
			}
			if readFile(t, "", merged) != conflict {
				t.Fatal("it was written")
			}

			call = begin()
			d.Send(finishChord) // with a conflict open
			if dlg, ok := d.Dialog(); !ok || !strings.Contains(dlg.Alert.Message, "command waiting") {
				t.Fatalf("not asked: %+v", dlg)
			}
			d.Answer(flatte.DialogResult{Button: 0})
			if r := answer(t, d, call); !strings.Contains(r.Error, "not resolved") {
				t.Fatalf("a merge with markers left: %+v", r)
			}

			call = begin()
			d.Send(key(flatte.KeyRight))
			d.Send(finishChord)
			if r := answer(t, d, call); !r.Done || r.Error != "" {
				t.Fatalf("resolved: %+v", r)
			}
			if got := readFile(t, "", merged); got != "head\ntheir line\ntail\n" {
				t.Fatalf("wrote %q", got)
			}
			if inRepo { // git mergetool stages it, once told
				work, err := vcs.Work(t.Context(), root)
				if err != nil || !slices.ContainsFunc(work.Entries, func(e vcs.Entry) bool { return e.Area == vcs.Conflicted }) {
					t.Fatalf("Penne staged it: %+v %v", work.Entries, err)
				}
			}
		})
	}
}

func TestCommandReview(t *testing.T) {
	t.Parallel()
	root := realPath(commitRepo(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}, nil))
	gitIn(t, root, "switch", "-q", "-c", "topic")
	putFile(t, filepath.Join(root, "a.txt"), "A\n")
	gitIn(t, root, "commit", "-qam", "topic")
	gitIn(t, root, "switch", "-q", "main")
	putFile(t, filepath.Join(root, "b.txt"), "B\n")
	gitIn(t, root, "commit", "-qam", "main went on")
	gitIn(t, root, "switch", "-q", "topic")
	elsewhere := realPath(restoreRoot(t, map[string]string{"x.txt": "x\n"}))

	d, sh := launchShell(t, elsewhere)
	_, r := ask(t, d, asking(remote.Review, false, askedFile(root)))
	if r.Error != "" || r.What != "Reviewing topic" {
		t.Fatalf("%+v", r)
	}
	listed := func() []string {
		s := sh.keyWindow().s
		waitForShell(t, d, "the changes", func(*Shell) bool { cl := s.shownChanges(); return cl != nil && cl.loaded })
		var out []string
		for _, row := range s.shownChanges().rows {
			out = append(out, row.path)
		}
		return out
	}
	if got := listed(); sh.keyWindow().s.root != root || sh.keyWindow().s.shownChanges().branch == nil || !slices.Equal(got, []string{"a.txt"}) { // not what main did since
		t.Fatalf("root %q lists %q", sh.keyWindow().s.root, got)
	}
	if name := sh.keyWindow().s.tabName(sh.keyWindow().s.currentFile().path); name != "Review · topic" {
		t.Fatalf("tab %q", name)
	}

	// The sessions that work there, the latest first.
	w := sh.keyWindow()
	now := time.Now()
	w.s.agents.sessions = agent.Sessions{
		"old-1": {ID: "old-1", Goal: "Add tests", Last: now.Add(-time.Hour), Places: []agent.Place{{Top: root}}},
		"new-2": {ID: "new-2", Goal: "Fix login", Last: now, Places: []agent.Place{{Top: root}}},
		"far-3": {ID: "far-3", Goal: "Elsewhere", Last: now, Places: []agent.Place{{Top: elsewhere}}},
	}
	_, r = ask(t, d, asking(remote.Review, false, askedFile(root)))
	if r.What != "Reviewing “Fix login”" || len(r.Sessions) != 2 || r.Sessions[1].ID != "old-1" || w.s.shownChanges().agent != "new-2" {
		t.Fatalf("%+v", r)
	}
	req := asking(remote.Review, false, askedFile(root))
	req.Session = "old"
	if _, r = ask(t, d, req); w.s.shownChanges().agent != "old-1" {
		t.Fatalf("%+v", r)
	}
	req.Session = "none"
	if _, r = ask(t, d, req); !strings.Contains(r.Error, "No session none") {
		t.Fatalf("%+v", r)
	}
}

// A Penne started in a terminal for one command line ends with its wait.
func TestFirstCommandInATerminal(t *testing.T) {
	t.Parallel()
	dir := realPath(restoreRoot(t, map[string]string{"msg": "a\n"}))
	start := func(f string) (*flatest.Driver[State], *remote.Call) {
		s := NewAwaiting(dir)
		applyTestDeps(t, s)
		call := remote.Local(asking(remote.Open, true, askedFile(filepath.Join(dir, f))))
		s.First(call)
		d := flatest.Start(App(s), 100)
		t.Cleanup(d.Close)
		d.Settle()
		return d, call
	}
	d, call := start("msg")
	if s := d.State(); !s.light || s.currentFile().path != "msg" || !s.currentFile().ready() || d.Quit() {
		t.Fatalf("light %v shows %q quit %v", s.light, s.currentFile().path, d.Quit())
	}
	if r := <-call.Replies(); r.Error != "" {
		t.Fatal(r.Error)
	}
	d.Send(char('Z'))
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'w', Mod: flatte.ModAlt})
	if r := answer(t, d, call); !r.Done || r.Error != "" || !d.Quit() || readFile(t, "", filepath.Join(dir, "msg")) != "Za\n" {
		t.Fatalf("%+v quit %v", r, d.Quit())
	}
	d, call = start("no/msg")
	if r := <-call.Replies(); r.Error == "" || !d.Quit() {
		t.Fatalf("%+v quit %v", r, d.Quit())
	}
}

func closedEvents() chan agent.Event {
	ch := make(chan agent.Event)
	close(ch)
	return ch
}

func TestCommandsArriveOverTheirServer(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	serve := func() (*remote.Call, testOption) {
		call, c := remote.Local(asking(remote.Find, false, askedFile(root))), make(commandsFake, 1)
		c <- remote.Event{Call: call}
		close(c)
		return call, func(d *deps) { d.listenCommands = func() (commandServer, error) { return c, nil } }
	}
	call, served := serve()
	d, _ := launchShell(t, root, served)
	if r := answer(t, d, call); r.Rank != remote.RankHolds {
		t.Fatalf("%+v", r)
	}
	call, served = serve()
	if r := answer(t, openWorkspace(t, root, 160, served), call); !r.Done || r.Rank != 0 {
		t.Fatalf("%+v", r)
	}
}

// Leaving the workspace ends a wait, and a file asked for before the scan
// has landed is not taken for a closed one.
func TestCommandWaitsAcrossScanAndSwitch(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	other := realPath(restoreRoot(t, map[string]string{"b.txt": "b\n"}))
	d := flatest.Start(App(testState(t, root, withWindowURL)), 160)
	t.Cleanup(d.Close)
	r := asking(remote.Open, true, askedFile(filepath.Join(root, "a.txt")))
	call, first := ask(t, d, r)
	if first.Done || first.Error != "" {
		t.Fatalf("%+v", first)
	}
	waiting(t, d, call)
	if s := d.State(); s.currentFile().path != "a.txt" || !s.waitedFor("a.txt") {
		t.Fatalf("shows %q", s.currentFile().path)
	}
	d.Send(openFilesEvent(other))
	if r := answer(t, d, call); !r.Done || r.Error != "" {
		t.Fatalf("%+v", r)
	}
}

// A file a command waits for keeps being that file when a refactoring
// writes it, with others or alone, and when the refactoring is put back.
func TestARefactoringWritesAWaitedFileInPlace(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "old\n", "b.txt": "old\n"}))
	refuse := false
	d := launch(t, root, func(d *deps) {
		d.placePrepared = func(p *workspace.Pending) (workspace.Saved, error) {
			if refuse {
				return workspace.Saved{}, errors.New("disk full")
			}
			return p.Place()
		}
	})
	s, path, other := d.State(), filepath.Join(root, "a.txt"), filepath.Join(root, "b.txt")
	was, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	call, _ := ask(t, d, asking(remote.Open, true, askedFile(path)))
	w := s.shared().each()[0]
	for _, c := range []struct {
		to     string
		alone  bool
		refuse bool
	}{{to: "one", alone: true}, {to: "two", refuse: true}, {to: "three"}} {
		before := readFile(t, root, "a.txt")
		refuse = c.refuse
		steps := []changeStep{rewriteStep(w, s.files["a.txt"], c.to)}
		if !c.alone {
			steps = append(steps, changeStep{name: "b.txt", path: other, disk: &diskEdit{disk: other, change: func(text buffer.Text) (buffer.Text, error) { return text.WithLines([]string{c.to}), nil }}})
		}
		var failed error
		s.runSteps("Rename", steps, w.fx, func(_ *State, err error) { failed = err })
		d.Settle()
		want := c.to + "\n"
		if c.refuse {
			want = before
		}
		if got := readFile(t, root, "a.txt"); (failed != nil) != c.refuse || got != want {
			t.Fatalf("%s: %q, %v", c.to, got, failed)
		}
		if now, err := os.Stat(path); err != nil || !os.SameFile(was, now) {
			t.Fatalf("%s: another file is in a.txt's place (%v)", c.to, err)
		}
	}
	waiting(t, d, call)
}

// Renaming a file a command waits for in Files moves the wait with its tab.
func TestAWaitFollowsARename(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "one\n"}))
	d := launch(t, root)
	s := d.State()
	call, _ := ask(t, d, asking(remote.Open, true, askedFile(filepath.Join(root, "a.txt"))))
	selectPath(t, d, "a.txt")
	s.beginTreeRename("a.txt")
	typeText(d, "new")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	waiting(t, d, call)
	if !s.waitedFor("new.txt") || !strings.Contains(frameText(d.Frame()), waitText) {
		t.Fatalf("no wait at new.txt; tabs %s", tabPaths(s))
	}
	s.focus.Select(int(PaneEditor))
	s.finishWaiting(s.shared().each()[0].fx)
	d.Settle()
	if r := answer(t, d, call); !r.Done || r.Error != "" {
		t.Fatalf("answered %+v", r)
	}
}
