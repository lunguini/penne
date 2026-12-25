package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/vcs"
)

// namedFixture is the fixture project in a folder called name.
func namedFixture(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(realPath(t.TempDir()), name)
	if err := os.CopyFS(dir, os.DirFS(copyFixture(t))); err != nil {
		t.Fatal(err)
	}
	return dir
}

// shellOf is a shell, not run, whose one window has a workspace for each
// name, on branch main; the first shows a file.
func shellOf(t *testing.T, names ...string) *Shell {
	t.Helper()
	var sh *Shell
	for i, name := range names {
		open := ""
		if i == 0 {
			open = "cmd/demo/main.go"
		}
		s := testScannedState(t, namedFixture(t, name), open)
		s.branches = branchesState{workspace: s.root, info: vcs.BranchState{Top: s.root, Branch: "main"}}
		if sh == nil {
			sh = NewShell(s)
			continue
		}
		w := sh.add(sh.newID(), s)
		sh.natives[0].spaces = append(sh.natives[0].spaces, w.id)
	}
	return sh
}

// threeWorkspaces shows the first of three; the second's agent waits for the
// user, the third has an unsaved file.
func threeWorkspaces(t *testing.T) *Shell {
	t.Helper()
	sh := shellOf(t, "penne", "vue", "flatte")
	ids := sh.order()
	waits(sh.windows[ids[1]].s)
	s := sh.windows[ids[2]].s
	s.loadNow("README.md")
	s.currentFile().doc.Insert("x")
	return sh
}

func waits(s *State) {
	if s.agents.sessions == nil {
		s.agents.sessions = agent.Sessions{}
	}
	s.agents.sessions["a"] = &agent.Session{ID: "a", Root: s.root, Cwd: s.root, Label: "docs", State: agent.NeedsInput, Listed: true}
}

// openTabs runs Penne with a workspace for each name in one window, the last
// showing.
func openTabs(t *testing.T, names ...string) (*flatest.Driver[Shell], *Shell, []*shellWindow) {
	t.Helper()
	d, sh := launchShell(t, namedFixture(t, names[0]), stateOff())
	for _, name := range names[1:] {
		openFolderIn(t, d, namedFixture(t, name))
	}
	var ws []*shellWindow
	for _, id := range sh.order() {
		ws = append(ws, sh.windows[id])
	}
	if len(ws) != len(names) || len(sh.natives) != 1 {
		t.Fatalf("%d workspaces in %d windows", len(ws), len(sh.natives))
	}
	return d, sh, ws
}

// tabNames are the names of a window's workspaces, the shown one in [].
func tabNames(sh *Shell, n *nativeWindow) string {
	var out []string
	for _, id := range n.spaces {
		name := sh.workTabName(n, sh.windows[id])
		if id == n.shown {
			name = "[" + name + "]"
		}
		out = append(out, name)
	}
	return strings.Join(out, " ")
}

func wantTabs(t *testing.T, sh *Shell, want ...string) {
	t.Helper()
	var got []string
	for _, n := range sh.natives {
		got = append(got, tabNames(sh, n))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("windows %q, want %q", got, want)
	}
}

func headerLine(d *flatest.Driver[Shell]) string {
	line, _, _ := strings.Cut(frameText(d.Frame()), "\n")
	return line
}

func TestWorkTabsClickCloseAndNew(t *testing.T) {
	t.Parallel()
	d, sh, ws := openTabs(t, "penne", "vue", "flatte")
	wantTabs(t, sh, "penne vue [flatte]")
	if line := headerLine(d); strings.Index(line, "penne") > strings.Index(line, "vue") || !strings.Contains(line, "flatte") || !strings.Contains(line, "+") {
		t.Fatalf("header %q", line)
	}
	pressTab(d, ws[1], workTabPrefix, flatte.MouseLeft)
	wantTabs(t, sh, "penne [vue] flatte")
	if sh.key != ws[1].id {
		t.Fatalf("key %q", sh.key)
	}
	// The shown tab is no button for itself: its project opens the switcher,
	// on release, as a press may drag the tab.
	r := ws[1].s.rects[idSpaceButton]
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	if ws[1].s.switcher.open {
		t.Fatal("the switcher opened under a tab being held")
	}
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	if !ws[1].s.switcher.open {
		t.Fatal("the project's name does not open the switcher")
	}
	d.Send(key(flatte.KeyEscape))

	pressTab(d, ws[2], workTabClose, flatte.MouseLeft) // one behind: what shows stays
	wantTabs(t, sh, "penne [vue]")
	pressTab(d, ws[0], workTabPrefix, flatte.MouseMiddle)
	wantTabs(t, sh, "[vue]")
	r = ws[1].s.rects[idWorkTabNew]
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	wantTabs(t, sh, "vue [New Tab]")
}

// A closed tab's place is its neighbour's; a new tab given up goes back to
// the one it was opened from.
func TestWorkTabsWhatShowsAfterOneCloses(t *testing.T) {
	t.Parallel()
	d, sh, ws := openTabs(t, "penne", "vue", "flatte")
	focusWindow(d, ws[0])
	d.Send(cmdKey('t'))
	wantTabs(t, sh, "penne [New Tab] vue flatte")
	d.Send(key(flatte.KeyEscape))
	wantTabs(t, sh, "[penne] vue flatte")
	focusWindow(d, ws[1])
	d.Send(cmdKey('w', flatte.ModShift))
	wantTabs(t, sh, "penne [flatte]")
	d.Send(cmdKey('w', flatte.ModShift))
	wantTabs(t, sh, "[penne]")
	d.Send(cmdKey('w', flatte.ModShift))
	if len(sh.natives) != 0 || d.Quit() {
		t.Fatalf("%d windows, quit %v", len(sh.natives), d.Quit())
	}
}

func dragWork(d *flatest.Driver[Shell], w *shellWindow, x, y int, drop bool) {
	n := d.State().nativeOf(w)
	r := d.State().windows[n.shown].s.rects[workTabPrefix+w.id]
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	if drop {
		d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	}
}

func TestWorkTabsDrag(t *testing.T) {
	t.Parallel()
	d, sh, ws := openTabs(t, "penne", "vue", "flatte")
	dragWork(d, ws[2], 0, 0, false)
	if n := sh.natives[0]; !n.drag.moving() || n.drag.slot != 0 || n.drag.out {
		t.Fatalf("drag %+v", n.drag)
	}
	if _, ok := ws[2].s.rects[idWorkTabs+".insert"]; !ok {
		t.Fatal("no line where the tab would drop")
	}
	d.Send(key(flatte.KeyEscape)) // puts it back
	d.Send(flatte.MouseEvent{Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	wantTabs(t, sh, "penne vue [flatte]")

	dragWork(d, ws[2], 0, 0, true)
	wantTabs(t, sh, "[flatte] penne vue")
	dragWork(d, ws[2], 70, 0, true)
	wantTabs(t, sh, "penne vue [flatte]")

	dragWork(d, ws[1], 40, 12, true) // off the header
	wantTabs(t, sh, "penne [flatte]", "[vue]")
	if sh.key != ws[1].id {
		t.Fatalf("key %q", sh.key)
	}
	if w := sh.natives[1].openW; w != ws[2].s.frameW {
		t.Fatalf("the new window opens %d wide", w)
	}
}

func TestWorkTabsContextMenu(t *testing.T) {
	t.Parallel()
	d, sh, ws := openTabs(t, "penne", "vue", "flatte")
	labels := func(target string) string {
		var out []string
		for _, it := range sh.workTabMenu(sh.natives[0], target) {
			if !it.Separator && !it.Disabled {
				out = append(out, it.Label)
			}
		}
		return strings.Join(out, ", ")
	}
	if got := labels(workTabPrefix + ws[1].id); got != "Close, Close Others, Move to New Window, Copy Path" {
		t.Fatalf("menu %s", got)
	}
	choose := func(act, arg string) { d.Send(flatte.MenuEvent{ID: act + actSep + arg}) }
	choose(actWorkTabOut, ws[1].id)
	wantTabs(t, sh, "penne [flatte]", "[vue]")
	if got := labels(workTabPrefix + ws[0].id); got != "Close, Close Others, Move to New Window, Move to Window, Copy Path" {
		t.Fatalf("menu %s", got)
	}
	choose(actWorkTabTo, ws[0].id+"\x00"+sh.natives[1].id)
	wantTabs(t, sh, "[flatte]", "vue [penne]")
	choose(actCopy, ws[1].s.rootAbs())
	if d.Clipboard() != ws[1].s.rootAbs() {
		t.Fatalf("copied %q", d.Clipboard())
	}
	d.Send(flatte.MenuEvent{ID: mMergeWindows})
	wantTabs(t, sh, "vue [penne] flatte")
	choose(actWorkTabOthers, ws[0].id)
	wantTabs(t, sh, "[penne]")
}

// Close Others asks for each in turn, showing it; Cancel keeps the rest.
func TestWorkTabsCloseOthersAsks(t *testing.T) {
	t.Parallel()
	d, sh, ws := openTabs(t, "penne", "vue", "flatte")
	openIn(t, d, ws[1], "README.md")
	focusWindow(d, ws[1])
	d.Send(char('x'))
	focusWindow(d, ws[0])
	d.Send(flatte.MenuEvent{ID: actWorkTabOthers + actSep + ws[0].id})
	wantTabs(t, sh, "penne [vue] flatte") // it shows, as it asks
	d.Answer(flatte.DialogResult{Button: quitCancel})
	wantTabs(t, sh, "penne [vue] flatte")
	d.Send(flatte.MenuEvent{ID: actWorkTabOthers + actSep + ws[0].id})
	d.Answer(flatte.DialogResult{Button: quitDiscard})
	wantTabs(t, sh, "[penne]")
}

func TestWorkTabCommands(t *testing.T) {
	t.Parallel()
	d, sh, ws := openTabs(t, "penne", "vue", "flatte")
	d.Send(cmdKey('`', flatte.ModAlt))
	wantTabs(t, sh, "[penne] vue flatte")
	d.Send(cmdKey('`', flatte.ModAlt, flatte.ModShift))
	wantTabs(t, sh, "penne vue [flatte]")
	disabled := func() string {
		var out []string
		for _, it := range ws[2].s.workTabItems() {
			if it.Disabled {
				out = append(out, it.Label)
			}
		}
		return strings.Join(out, ", ")
	}
	if got := disabled(); got != "Merge All Windows" {
		t.Fatalf("off: %s", got)
	}
	d.Send(flatte.MenuEvent{ID: mMoveWorkTabOut})
	wantTabs(t, sh, "penne [vue]", "[flatte]")
	if got := disabled(); got != "Next Workspace Tab, Previous Workspace Tab, Move Tab to New Window" {
		t.Fatalf("off: %s", got)
	}
	d.Send(flatte.MenuEvent{ID: mMergeWindows}) // into the one in front, which stays on show
	wantTabs(t, sh, "[flatte] penne vue")

	alone := testState(t, t.TempDir()) // the terminal version has one workspace
	for _, id := range workTabCommands {
		if alone.commandHere(id) {
			t.Errorf("%s without windows", id)
		}
	}
}

// Hidden workspaces hear of the window's size and layout as they show, and
// look as seldom as windows behind meanwhile.
func TestAHiddenWorkspaceTakesTheWindowsSizeAsItShows(t *testing.T) {
	t.Parallel()
	d, sh, ws := openTabs(t, "penne", "vue")
	d.Send(flatte.LayoutEvent{Frame: layout.Rect{W: 120, H: 33}})
	if ws[1].s.frameW != 120 || ws[0].s.frameW == 120 || !ws[0].s.looks.behind || ws[1].s.looks.behind {
		t.Fatalf("sizes %d and %d, behind %v and %v", ws[0].s.frameW, ws[1].s.frameW, ws[0].s.looks.behind, ws[1].s.looks.behind)
	}
	clear(ws[0].s.rects)
	d.Send(cmdKey('`', flatte.ModAlt))
	if ws[0].s.frameW != sh.natives[0].cols || ws[0].s.looks.behind || !ws[1].s.looks.behind {
		t.Fatalf("size %d in a window of %d, behind %v and %v", ws[0].s.frameW, sh.natives[0].cols, ws[0].s.looks.behind, ws[1].s.looks.behind)
	}
	if ws[0].s.rects[idEditorBody].W == 0 {
		t.Fatal("it was drawn without its layout")
	}
}

// A dialog of a hidden workspace shows that workspace, and brings its window
// to the front.
func TestAHiddenWorkspaceShowsBeforeItAsks(t *testing.T) {
	t.Parallel()
	d, sh, ws := openTabs(t, "penne", "vue", "flatte")
	ws[0].s.alert(ws[0].fx, "test", flatte.AlertDialog{Title: "?", Buttons: []string{"OK"}}, func(*State, int, error) {})
	wantTabs(t, sh, "[penne] vue flatte")
	if sh.key != ws[0].id {
		t.Fatalf("key %q", sh.key)
	}
	focusWindow(d, ws[2])
	d.Send(flatte.MenuEvent{ID: mMoveWorkTabOut})
	ws[1].s.chooseOpen(ws[1].fx, "test", flatte.OpenDialog{}, func(*State, []string, error) {})
	wantTabs(t, sh, "penne [vue]", "[flatte]")
	d.Settle() // the host answers with its focus
	if sh.key != ws[1].id {
		t.Fatalf("key %q", sh.key)
	}
}

// The window's close button closes its tabs, asking for each; Cancel keeps
// that one and the rest. Another window stays.
func TestClosingAWindowAsksTabByTab(t *testing.T) {
	t.Parallel()
	d, sh, ws := openTabs(t, "penne", "vue", "flatte", "notes")
	d.Send(flatte.MenuEvent{ID: mMoveWorkTabOut})
	openIn(t, d, ws[1], "README.md")
	focusWindow(d, ws[0])
	ws[1].s.currentFile().doc.Insert("x")
	closeButton := flatte.WindowEvent{Window: "", Kind: flatte.WindowCloseRequest}
	d.Send(closeButton)
	wantTabs(t, sh, "[vue] flatte", "[notes]")
	if dlg, ok := d.Dialog(); !ok || dlg.Alert == nil || !strings.Contains(dlg.Alert.Title, "README.md") {
		t.Fatalf("it did not ask: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Button: quitCancel})
	wantTabs(t, sh, "[vue] flatte", "[notes]")
	d.Send(closeButton)
	d.Answer(flatte.DialogResult{Button: quitDiscard})
	wantTabs(t, sh, "[notes]")
	if sh.key != ws[3].id || d.Quit() {
		t.Fatalf("key %q, quit %v", sh.key, d.Quit())
	}
}

// Going to what is in another window brings that window to the front: a
// workspace open there, a file of it, an agent that waits there.
func TestGoingToAnotherWindowRaisesIt(t *testing.T) {
	t.Parallel()
	d, sh, ws := openTabs(t, "penne", "vue")
	d.Send(flatte.MenuEvent{ID: mMoveWorkTabOut})
	d.Settle()
	away := func() {
		t.Helper()
		d.Send(flatte.WindowEvent{Window: sh.nativeOf(ws[1]).id, Kind: flatte.WindowFocused})
		if sh.key != ws[1].id {
			t.Fatalf("key %q", sh.key)
		}
	}
	came := func(what string) {
		t.Helper()
		d.Settle()
		if sh.key != ws[0].id {
			t.Fatalf("%s: key %q", what, sh.key)
		}
	}
	away()
	openFolderIn(t, d, ws[0].s.rootAbs())
	came("its folder opened again")
	away()
	d.Send(flatte.OpenFilesEvent{Paths: []string{filepath.Join(ws[0].s.rootAbs(), "README.md")}})
	came("a file of it")
	away()
	waits(ws[0].s)
	s := ws[1].s
	s.nextWaiting(1, ws[1].fx)
	if !slices.Contains(s.waitingStops(), idWaitingTerminal) {
		t.Fatal("no way to the agent's terminal")
	}
	s.waitingTerminal(ws[1].fx)
	came("its agent")
	if s.waiting.open {
		t.Fatal("the panel stays open")
	}
}

// A full screen shows no window buttons: every header starts at the edge.
func TestFullScreenHeaderStartsAtTheEdge(t *testing.T) {
	t.Parallel()
	m := windowMetrics
	left := func(s *State, id string, full bool) float64 {
		t.Helper()
		sc := layout.LayoutScene(View(s, flatte.RenderContext{Width: 140, Height: 40, Graphical: true, FullScreen: full}).Root, 140*m.Column, 40*m.Line, m)
		r, ok := sc.Rects[id]
		if !ok {
			t.Fatalf("no %s", id)
		}
		return r.X
	}
	sh := threeWorkspaces(t)
	s := sh.keyWindow().s
	one := shellOf(t, "penne").keyWindow().s
	for id, s := range map[string]*State{workTabPrefix + sh.key: s, idSpaceButton: one} {
		if a, b := left(s, id, false), left(s, id, true); a < trafficLightsW || b > paneGapPoints+1 {
			t.Errorf("%s at %v, in a full screen %v", id, a, b)
		}
	}
}

func TestWorkTabMarks(t *testing.T) {
	t.Parallel()
	sh := threeWorkspaces(t)
	ids := sh.order()
	s := sh.keyWindow().s
	m := windowMetrics
	m.Access = true
	sc := layout.LayoutScene(View(s, flatte.RenderContext{Width: 140, Height: 40, Graphical: true}).Root, 140*m.Column, 40*m.Line, m)
	var said []string
	for _, n := range sc.Access {
		if strings.HasPrefix(n.ID, workTabPrefix) || n.ID == idWorkTabs {
			label := n.Label
			if n.Selected {
				label += " (selected)"
			}
			said = append(said, label)
			if tab := n.ID != idWorkTabs; tab != (n.Role == layout.AccessTab) || !tab != (n.Role == layout.AccessTabGroup) {
				t.Errorf("%s has role %v", n.ID, n.Role)
			}
		}
	}
	if want := []string{"Workspaces", "penne (selected)", "vue, waits for you", "flatte, unsaved"}; !slices.Equal(said, want) {
		t.Fatalf("a screen reader hears %q, want %q", said, want)
	}
	// The unsaved dot closes; a tab with nothing to say keeps its close
	// action for the pointer, and no tab's width changes as it comes.
	if _, ok := sc.Rects[workTabClose+ids[2]]; !ok {
		t.Error("no unsaved dot")
	}
	if _, ok := sc.Rects[workTabClose+ids[1]]; ok {
		t.Error("a close action away from the pointer")
	}
	sh.natives[0].hover, sh.natives[0].over = ids[1], true
	over := layout.LayoutScene(View(s, flatte.RenderContext{Width: 140, Height: 40, Graphical: true}).Root, 140*m.Column, 40*m.Line, m)
	if _, ok := over.Rects[workTabClose+ids[1]]; !ok || over.Rects[workTabPrefix+ids[1]] != sc.Rects[workTabPrefix+ids[1]] {
		t.Errorf("under the pointer: close %v, tab %+v, was %+v", ok, over.Rects[workTabPrefix+ids[1]], sc.Rects[workTabPrefix+ids[1]])
	}
}

// With many tabs or a narrow window the search field gives way, then the
// tabs, down to a readable least; the shown one is always in view and some
// of the strip still drags the window.
func TestWorkTabsFitTheWindow(t *testing.T) {
	t.Parallel()
	m := windowMetrics
	names := []string{"penne", "vue", "flatte", "smolify", "website", "infrastructure", "notes", "design-system"}
	for _, c := range []struct {
		tabs, cols int
	}{{1, 80}, {1, 200}, {2, 80}, {3, 80}, {3, 140}, {3, 240}, {8, 80}, {8, 140}} {
		sh := shellOf(t, names[:c.tabs]...)
		n := sh.natives[0]
		for _, id := range n.spaces {
			sh.show(sh.windows[id])
			s := sh.windows[id].s
			w, h := float64(c.cols)*m.Column, 40*m.Line
			var sc layout.Scene
			for range 3 { // as the host settles it
				sc = layout.LayoutScene(View(s, flatte.RenderContext{Width: c.cols, Height: 40, Graphical: true}).Root, w, h, m)
				s.rects = map[string]layout.Rect{}
				for id, r := range sc.Rects {
					s.rects[id] = r.Cells(m)
				}
				sh.revealWorkTab(n)
			}
			if _, ok := sc.Rects[idGoToFile]; !ok {
				t.Errorf("%d tabs in %d: no search", c.tabs, c.cols)
			}
			plus, ok := sc.Rects[idWorkTabNew]
			if !ok || plus.X+plus.W > w {
				t.Errorf("%d tabs in %d: + at %+v", c.tabs, c.cols, plus)
			}
			if c.tabs > 1 {
				tab := sc.Rects[workTabPrefix+id]
				if tab.X < trafficLightsW-1 || tab.X+tab.W > plus.X+m.Column || // it scrolls by columns
					tab.W < 100 {
					t.Errorf("%d tabs in %d: %s at %+v, + at %+v", c.tabs, c.cols, id, tab, plus)
				}
			}
			for id, r := range sc.Rects {
				if strings.HasPrefix(id, workTabPrefix) && r.W < 2*workTabPad+20 { // its ends and "vue"
					t.Errorf("%d tabs in %d: %s is %v wide", c.tabs, c.cols, id, r.W)
				}
			}
			bare := 0.0
			for x := 0.0; x < w; x += 2 {
				if id, _ := sc.HitTest(x, TitleBarPoints/2); id == "" && x > trafficLightsW {
					bare += 2
				}
			}
			if bare < 20 {
				t.Errorf("%d tabs in %d: %v points to drag the window by", c.tabs, c.cols, bare)
			}
		}
	}
}

func TestWorkTabsAreKept(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	roots := map[string]string{}
	for _, name := range []string{"penne", "vue", "flatte", "notes"} {
		roots[name] = namedFixture(t, name)
	}
	d, sh := launchShell(t, roots["penne"], stateAt(dir))
	for _, name := range []string{"vue", "flatte", "notes"} {
		openFolderIn(t, d, roots[name])
	}
	d.Send(flatte.MenuEvent{ID: mMoveWorkTabOut}) // notes
	d.Send(flatte.WindowEvent{Window: "", Kind: flatte.WindowFocused})
	d.Send(cmdKey('`', flatte.ModAlt, flatte.ModShift))
	d.Send(flatte.QuitRequest{})
	if !d.Quit() {
		t.Fatal("did not quit")
	}
	relaunch := func(first string) *Shell {
		next := NewShell(NewIn(restore.Info{ID: restore.FolderID(roots[first]), Root: roots[first]}))
		next.deps = sh.deps
		next.windows[""].s.deps = sh.deps
		next.RestoreOpen()
		return next
	}
	wantTabs(t, relaunch("penne"), "penne [vue] flatte", "[notes]")
	wantTabs(t, relaunch("notes"), "[notes]", "penne [vue] flatte") // launched into the other window's

	// The state of a Penne with a window tab each: all in one window.
	path := restore.StoreFile(dir)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}
	delete(st, "windows")
	st["last"] = roots["flatte"]
	if data, err = json.Marshal(st); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	wantTabs(t, relaunch("flatte"), "penne vue [flatte] notes")
}

// A window showing a New Tab, which is not kept, reopens on the folder tab
// nearest it: the first after it, else the last before it.
func TestAWindowOnANewTabReopensOnANearbyWorkspace(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	roots := map[string]string{}
	for _, name := range []string{"penne", "flatte", "vue"} {
		roots[name] = namedFixture(t, name)
	}
	relaunch := func(sh *Shell, first string) *Shell {
		next := NewShell(NewIn(restore.Info{ID: restore.FolderID(roots[first]), Root: roots[first]}))
		next.deps, next.windows[""].s.deps = sh.deps, sh.deps
		next.RestoreOpen()
		return next
	}
	d, sh := launchShell(t, roots["penne"], stateAt(dir))
	openFolderIn(t, d, roots["flatte"])
	d.Send(flatte.MenuEvent{ID: mMoveWorkTabOut})
	openFolderIn(t, d, roots["vue"])
	d.Send(cmdKey('t'))
	wantTabs(t, sh, "[penne]", "flatte vue [New Tab]")
	d.Send(flatte.QuitRequest{})
	if !d.Quit() {
		t.Fatal("did not quit")
	}
	wantTabs(t, relaunch(sh, "penne"), "[penne]", "flatte [vue]") // the last folder tab before the New Tab

	// One in the middle of the window: the first folder tab after it.
	d, sh = launchShell(t, roots["flatte"], stateAt(dir))
	openFolderIn(t, d, roots["vue"])
	wantTabs(t, sh, "flatte [vue]")
	var first *shellWindow
	for _, id := range sh.order() {
		if w := sh.windows[id]; w.s.rootAbs() == roots["flatte"] {
			first = w
		}
	}
	if first == nil {
		t.Fatal("no flatte tab")
	}
	pressTab(d, first, workTabPrefix, flatte.MouseLeft) // a New Tab opens after the shown tab
	d.Send(cmdKey('t'))
	var blank *shellWindow
	for _, id := range sh.order() {
		if w := sh.windows[id]; w.s.onNewTab() {
			blank = w
		}
	}
	if blank == nil {
		t.Fatal("no New Tab")
	}
	pressTab(d, blank, workTabPrefix, flatte.MouseLeft)
	wantTabs(t, sh, "flatte [New Tab] vue")
	d.Send(flatte.QuitRequest{})
	if !d.Quit() {
		t.Fatal("did not quit")
	}
	wantTabs(t, relaunch(sh, "flatte"), "flatte [vue]")
}

// Tabs that do not all show say how many there are, in a button before the
// +, whose list goes to any of them.
func TestScrolledWorkTabsListThemAll(t *testing.T) {
	t.Parallel()
	names := []string{"penne", "vue", "flatte", "smolify", "website", "infra", "notes", "design", "shop", "blog"}
	run := func(cols int, names ...string) (*flatest.Driver[Shell], *Shell, *nativeWindow) {
		sh := shellOf(t, names...)
		d := flatest.StartWith(ShellApp(sh), flatest.Options{Width: cols, Height: 40, Graphical: true})
		t.Cleanup(d.Close)
		d.Settle()
		return d, sh, sh.natives[0]
	}
	rects := func(d *flatest.Driver[Shell], sh *Shell) map[string]layout.Rect {
		s := sh.keyWindow().s
		_, c := flatte.ComposeFrame(d.Frame(), s.frameW, s.frameH)
		return c.Rects
	}
	press := func(d *flatest.Driver[Shell], sh *Shell, id string) {
		t.Helper()
		r := rects(d, sh)[id]
		if r.W == 0 {
			t.Fatalf("no %s:\n%s", id, frameText(d.Frame()))
		}
		for _, a := range []flatte.MouseAction{flatte.MousePress, flatte.MouseRelease} {
			d.Send(flatte.MouseEvent{X: r.X + r.W/2, Y: r.Y, Button: flatte.MouseLeft, Action: a})
		}
		d.Settle()
	}
	inView := func(d *flatest.Driver[Shell], sh *Shell, id string) bool {
		r := rects(d, sh)
		view, tab := r[idWorkTabsView], r[workTabPrefix+id]
		return tab.X >= view.X && tab.X+tab.W <= view.X+view.W
	}

	if d, sh, _ := run(200, names[:3]...); rects(d, sh)[idWorkListButton].W != 0 {
		t.Fatal("three tabs that fit have a list")
	}
	d, sh, n := run(90, names...)
	r := rects(d, sh)
	all, plus, view := r[idWorkListButton], r[idWorkTabNew], r[idWorkTabsView]
	if all.W == 0 || all.X < view.X+view.W || plus.X < all.X+all.W || !lineWith(frameText(d.Frame()), "penne", "10") {
		t.Fatalf("the list's button %+v after the tabs %+v and before + %+v:\n%s", all, view, plus, frameText(d.Frame()))
	}
	last := n.spaces[9]
	if inView(d, sh, last) {
		t.Fatal("the last tab shows")
	}
	press(d, sh, idWorkListButton)
	text := frameText(d.Frame())
	for _, name := range names {
		if !strings.Contains(text, name) {
			t.Errorf("the list lacks %s:\n%s", name, text)
		}
	}
	waits(sh.windows[n.spaces[7]].s)
	if row := sh.keyWindow().s.workListPanel(90); !strings.Contains(fmt.Sprintf("%+v", row), "An agent waits for you") {
		t.Error("the list does not say whose agent waits")
	}
	press(d, sh, workListRowPrefix+"9")
	if n.shown != last || !inView(d, sh, last) || sh.keyWindow().s.activeOverlay() != overlayNone {
		t.Fatalf("shows %s, want blog, its tab in view:\n%s", tabNames(sh, n), frameText(d.Frame()))
	}
	// By keyboard: from the one shown, up and Enter; Escape leaves it.
	press(d, sh, idWorkListButton)
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if n.shown != n.spaces[8] {
		t.Fatalf("↑ Enter: %s", tabNames(sh, n))
	}
	press(d, sh, idWorkListButton)
	d.Send(key(flatte.KeyHome))
	d.Send(key(flatte.KeyEscape))
	if n.shown != n.spaces[8] || sh.keyWindow().s.activeOverlay() != overlayNone {
		t.Fatalf("Escape: %s", tabNames(sh, n))
	}
	// Its button again closes it, and so does another tab.
	press(d, sh, idWorkListButton)
	press(d, sh, idWorkListButton)
	if sh.keyWindow().s.workList.open {
		t.Fatal("the button does not close the list")
	}
	// In a window wide enough for every tab the button, and its list, go.
	press(d, sh, idWorkListButton)
	d.Resize(260, 40)
	d.Settle()
	if rects(d, sh)[idWorkListButton].W != 0 || sh.keyWindow().s.workList.open {
		t.Fatal("the list stays though every tab fits")
	}
}
