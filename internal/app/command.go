package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/remote"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// What the penne command asks of a running Penne (internal/remote says who
// can ask, and why it is safe): files at a line, a diff of two files, a
// merge, a review. A command may wait for what it opened: a bar over the
// tab says so until the tab goes (settleWaits), however it goes, and the
// command ends. Penne quitting ends it too: its connection does.

// commandServer is where requests arrive (a *remote.Server).
type commandServer interface {
	Events() <-chan remote.Event
	Close() error
}

// commandState is a window's part of it.
type commandState struct {
	first *remote.Call              // asked by this process's own command line, once it runs
	waits map[string][]*commandWait // the commands waiting, by the tab they wait for
	fresh map[string]bool           // files asked for that are not there yet: they open empty
}

// shellCommands is the Shell's.
type shellCommands struct {
	first *remote.Call
	used  time.Time // when the user last did something here
}

// commandWait is a command waiting for its tabs to close.
type commandWait struct {
	call *remote.Call
	left int    // the tabs still open
	err  string // what went wrong with the first that did
	quit bool   // this process's own: Penne ends with it
}

// CommandDir is where running Pennes are reached: a folder of its own
// beside the settings.
func CommandDir() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "run"), nil
}

func listenCommands() (commandServer, error) {
	dir, err := CommandDir()
	if err != nil {
		return nil, err
	}
	return remote.Listen(dir)
}

// NewAwaiting is a window with nothing in it yet, for a request about to
// come: it asks for no folder. Dialogs start in dir.
func NewAwaiting(dir string) *State {
	s := NewWithoutFolder(dir)
	s.newTab = true
	return s
}

// First has Penne take c, this process's own command line, once it runs.
// With c.Wait, Penne quits when what it opened is closed.
func (s *State) First(c *remote.Call) { s.command.first = c }

// First is State.First for the Shell, which does not quit after a wait.
func (sh *Shell) First(c *remote.Call) { sh.command.first = c }

// serveCommands hands take each request, and gone each caller that left.
func serveCommands[S any](fx flatte.Effects[S], srv commandServer, fold func(*S, remote.Event)) {
	flatte.Stream(fx, "commands", func(ctx context.Context, emit func(remote.Event)) {
		defer srv.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case e, ok := <-srv.Events():
				if !ok {
					return
				}
				emit(e)
			}
		}
	}, fold)
}

// startCommands listens for a Penne of one window. In a terminal only its
// own terminals reach it: nobody else sees that screen.
func (s *State) startCommands(fx flatte.Effects[State]) {
	if s.deps.listenCommands != nil {
		switch srv, err := s.deps.listenCommands(); {
		case err == nil:
			serveCommands(fx, srv, func(s *State, e remote.Event) { s.commandEvent(e, fx) })
		case !errors.Is(err, remote.ErrUnsupported):
			s.notice = "The penne command cannot reach this window: " + err.Error()
		}
	}
	if c := s.command.first; c != nil {
		s.takeCommand(c, fx)
	}
}

func (s *State) commandEvent(e remote.Event, fx flatte.Effects[State]) {
	switch {
	case e.Gone:
		s.dropWaits(e.Call)
	case e.Call.Op == remote.Find:
		r := remote.Reply{Done: true}
		if s.asksFrom(e.Call.Window) {
			r.Rank = remote.RankWindow
		}
		e.Call.Reply(r)
	default:
		s.takeCommand(e.Call, fx)
	}
}

// takeCommand does what c asks in this window, the only one.
func (s *State) takeCommand(c *remote.Call, fx flatte.Effects[State]) {
	here := hubWindow{s, fx}
	here.take(c, func(string) hubWindow { return here })
}

// asksFrom reports whether a terminal of this window's has the ID.
func (s *State) asksFrom(id string) bool { return id != "" && agent.WindowID(s.agents.url) == id }

// holdsPath reports whether abs is this window's workspace, or in it.
func (s *State) holdsPath(abs string) bool {
	return !s.noFolder && (realPath(abs) == realPath(s.rootAbs()) || s.routeOpen(abs, false) == routeWorkspace)
}

func (sh *Shell) startCommands() {
	sh.command.used = sh.deps.now()
	if sh.deps.listenCommands != nil {
		switch srv, err := sh.deps.listenCommands(); {
		case err == nil:
			serveCommands(sh.fx, srv, func(sh *Shell, e remote.Event) { sh.commandEvent(e) })
		case !errors.Is(err, remote.ErrUnsupported):
			sh.keyWindow().s.notice = "The penne command cannot reach Penne: " + err.Error()
		}
	}
	if c := sh.command.first; c != nil {
		sh.takeCommand(c)
	}
}

// noteUse keeps when the user was last here: of several Pennes, a command
// goes to the one used last.
func (sh *Shell) noteUse(ev flatte.Event) {
	switch ev.(type) {
	case flatte.KeyEvent, flatte.MouseEvent, flatte.WindowEvent, flatte.MenuEvent:
		sh.command.used = sh.deps.now()
	}
}

func (sh *Shell) commandEvent(e remote.Event) {
	switch {
	case e.Gone:
		for _, w := range sh.windows {
			w.s.dropWaits(e.Call)
		}
	case e.Call.Op == remote.Find:
		r := remote.Reply{Done: true, Rank: remote.RankAny, Focused: sh.command.used.UnixNano()}
		r.Exe, _ = os.Executable()
		if sh.asking(e.Call) != nil {
			r.Rank = remote.RankWindow
		} else if len(e.Call.Files) > 0 && sh.holdingPath(e.Call.Files[0].Path) != nil {
			r.Rank = remote.RankHolds
		}
		e.Call.Reply(r)
	default:
		sh.takeCommand(e.Call)
	}
}

// asking is the window whose terminal c comes from (nil: none here).
func (sh *Shell) asking(c *remote.Call) *shellWindow {
	for _, id := range sh.order {
		if w := sh.windows[id]; w.s.asksFrom(c.Window) {
			return w
		}
	}
	return nil
}

func (sh *Shell) holdingPath(abs string) *shellWindow {
	for _, id := range sh.order {
		if w := sh.windows[id]; w.s.holdsPath(abs) {
			return w
		}
	}
	return nil
}

// takeCommand does what c asks: in the window its terminal is in, else each
// path where openPaths would have it (the workspace window that holds it,
// or the light editor's).
func (sh *Shell) takeCommand(c *remote.Call) {
	asking := sh.asking(c)
	from := asking
	if from == nil {
		from = sh.keyWindow()
	}
	if from == nil {
		from = sh.open(sh.blank(), nil, false)
	}
	hubWindow{from.s, from.fx}.take(c, func(abs string) hubWindow {
		w := asking
		if w == nil || sh.windows[w.id] != w {
			w = sh.holdingPath(abs)
		}
		if w == nil {
			w = sh.lightWindow(abs)
		}
		sh.key = w.id
		return hubWindow{w.s, w.fx}
	})
}

// lightWindow is the light editor's window, or one that becomes it once
// abs opens there.
func (sh *Shell) lightWindow(abs string) *shellWindow {
	for _, id := range sh.order {
		if w := sh.windows[id]; w.s.light {
			return w
		}
	}
	from := sh.keyWindow()
	if from != nil && from.s.idle() {
		return from
	}
	s := New(filepath.Dir(abs))
	s.noFolder, s.light = true, true
	var near *State
	if from != nil {
		near = from.s
	}
	return sh.open(s, near, false)
}

// take does what c asks; place is the window a path belongs in.
func (w hubWindow) take(c *remote.Call, place func(abs string) hubWindow) {
	if c.Op == remote.Review {
		w.takeReview(c, place)
		return
	}
	home, _ := w.s.deps.homeDir()
	flatte.Go(w.fx, "command.look",
		func(context.Context) ([]openLook, error) { return lookAsked(c.Request, home) },
		func(s *State, looks []openLook, err error) {
			if err != nil {
				s.refuse(c, err, w.fx)
				return
			}
			wait := &commandWait{call: c, quit: c == s.command.first}
			// Each tab is counted before any can end the wait.
			switch files := c.Files; c.Op {
			case remote.Open:
				wait.left = len(files)
				for i, f := range files {
					if looks[i].dir || looks[i].shared != nil {
						s.openLooked(f.Path, looks[i], w.fx)
						continue
					}
					at := place(f.Path)
					at.await(at.s.showAsked(f, looks[i].absent, at.fx), c.Wait, wait)
				}
			case remote.Diff:
				wait.left = 1
				path, rev := files[1].Path, fileRevPrefix+files[0].Path
				if looks[1].absent {
					path, rev = files[0].Path, goneRevPrefix+files[0].Path
				}
				at := place(path)
				at.s.toLight(path)
				name := nameIn(at.s.root, path)
				at.s.openDiff(name, rev, true, at.fx)
				at.await(diffTab(diffKey(name, rev)), c.Wait, wait)
			case remote.Merge:
				wait.left = 1
				merged := files[3].Path
				at := place(merged)
				at.s.toLight(merged)
				name := nameIn(at.s.root, merged)
				delete(at.s.merges, name) // read afresh: an older merge of it is over
				at.s.openMerge(name, at.fx)
				at.await(mergePrefix+name, c.Wait, wait)
			}
			c.Reply(remote.Reply{Done: !c.Wait})
		})
}

// refuse says why c was not done: to the command, or here when it is this
// process's own.
func (s *State) refuse(c *remote.Call, err error, fx flatte.Effects[State]) {
	c.Reply(remote.Reply{Done: true, Error: err.Error()})
	if c != s.command.first && (s.shell == nil || c != s.shell.command.first) {
		return
	}
	s.notice = err.Error()
	if c.Wait && s.shell == nil {
		fx.Quit()
	}
}

// lookAsked looks, off the loop, at the files a command named. One that
// cannot be shown is an error, before any opens.
func lookAsked(r remote.Request, home string) ([]openLook, error) {
	looks := make([]openLook, len(r.Files))
	for i, f := range r.Files {
		name := baseName(filepath.ToSlash(f.Path))
		fi, err := os.Stat(f.Path)
		nothing := r.Op == remote.Diff && f.Path == os.DevNull // git's name for the side with no file
		switch {
		case r.Op == remote.Merge && i < 3:
			continue // the conflicts are read from the merged file, their sides too
		case nothing, errors.Is(err, fs.ErrNotExist) && r.Op == remote.Open:
			if parent, err := os.Stat(filepath.Dir(f.Path)); err != nil || !parent.IsDir() {
				return nil, errors.New("Could not open " + name + ": there is no folder " + filepath.Dir(f.Path))
			}
			looks[i].absent = true
			continue
		case err != nil:
			return nil, errors.New("Could not open " + name + ": " + plainError(err))
		case fi.IsDir() && (r.Op != remote.Open || r.Wait):
			return nil, errors.New(name + " is a folder")
		case !fi.IsDir() && !fi.Mode().IsRegular():
			return nil, errors.New(name + " is not a file (a pipe or a device)")
		}
		if r.Op != remote.Open || r.Wait { // a workspace file is a text file then
			continue
		}
		if looks[i], err = lookOpen(f.Path, home); err != nil {
			return nil, err
		}
	}
	if r.Op == remote.Diff && looks[0].absent && looks[1].absent {
		return nil, errors.New("There is no file to compare")
	}
	return looks, nil
}

// plainError is err without the call and path the os package puts first.
func plainError(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// toLight makes a window with no folder the light editor, for a tab of the
// file at abs; any other stays as it is.
func (s *State) toLight(abs string) {
	if s.noFolder && !s.light {
		s.light, s.newTab, s.root = true, false, filepath.Dir(abs)
		s.onboard.shown = false
	}
}

// showAsked opens f in a tab that stays, at its line, and returns the
// tab: in the workspace once it is scanned, or by its absolute path.
// absent: there is no such file yet, so it opens empty and a save makes it.
func (s *State) showAsked(f remote.File, absent bool, fx flatte.Effects[State]) string {
	s.toLight(f.Path)
	name := nameIn(s.root, f.Path)
	if absent {
		if s.command.fresh == nil {
			s.command.fresh = map[string]bool{}
		}
		s.command.fresh[name] = true
	}
	if f.Line > 0 {
		if s.jumps == nil {
			s.jumps = map[string]place{}
		}
		s.jumps[name] = place{path: name, line: f.Line, col: f.Col}
	}
	if s.holdsPath(f.Path) {
		s.openWhenScanned(name, fx)
	} else {
		s.openTab(name, true, fx)
	}
	if open := s.files[name]; open.ready() { // open already: perhaps older than what is there now
		s.jump(open)
		s.checkDiskMode([]*openFile{open}, fx, true, false)
	}
	return name
}

// freshFile is a file that is not on disk yet, as if read: empty.
func freshFile(lang string) loaded {
	file := workspace.File{Lines: []string{""}, Endings: workspace.Endings{FinalNewline: true}, Version: workspace.Version{Gone: true}}
	return loaded{file: file, text: buffer.NewFile(file.Lines, false, true, nil), lang: lang}
}

// await has wait end with tab, when its command waits.
func (w hubWindow) await(tab string, waits bool, wait *commandWait) {
	if !waits {
		return
	}
	if w.s.command.waits == nil {
		w.s.command.waits = map[string][]*commandWait{}
	}
	w.s.command.waits[tab] = append(w.s.command.waits[tab], wait)
}

// waitedFor reports whether a command waits for tab.
func (s *State) waitedFor(tab string) bool { return tab != "" && len(s.command.waits[tab]) > 0 }

// waitedPaths is the files, by absolute path, that a command waits for in
// any window.
func (s *State) waitedPaths() map[string]bool {
	out := map[string]bool{}
	for _, w := range append([]hubWindow{{s: s}}, s.shared().each()...) {
		for tab := range w.s.command.waits {
			if disk := w.s.diskPath(tab); disk != "" {
				out[disk] = true
			}
		}
	}
	return out
}

// moveWaits has each wait go on with its tab when a rename in Files gives
// the tab another path.
func (s *State) moveWaits(remap func(string) string) {
	if len(s.command.waits) == 0 {
		return
	}
	waits := make(map[string][]*commandWait, len(s.command.waits))
	for tab, ws := range s.command.waits {
		next := remapTabPath(tab, remap)
		waits[next] = append(waits[next], ws...)
	}
	s.command.waits = waits
}

// settleWaits ends the waits whose tab is gone, or never came.
func (s *State) settleWaits(fx flatte.Effects[State]) {
	for tab := range s.command.waits {
		if s.loadFailed[tab] {
			s.endWait(tab, "Could not open "+s.tabName(tab), fx)
			continue
		}
		pending := slices.Contains(s.openOnScan, tab) && (s.scanErr == nil || s.scanRunning)
		if !pending && !s.tabbed(tab) {
			s.endWait(tab, s.leftUndone(tab), fx)
		}
	}
}

// endWaits ends every wait: the window, or its workspace, closes.
func (s *State) endWaits(fx flatte.Effects[State]) {
	for tab := range s.command.waits {
		s.endWait(tab, s.leftUndone(tab), fx)
	}
}

func (s *State) endWait(tab, err string, fx flatte.Effects[State]) {
	waits := s.command.waits[tab]
	delete(s.command.waits, tab)
	for _, w := range waits {
		if w.err == "" {
			w.err = err
		}
		if w.left--; w.left > 0 {
			continue
		}
		w.call.Reply(remote.Reply{Done: true, Error: w.err})
		if w.quit && s.shell == nil {
			s.requestQuit(fx)
		}
	}
}

// leftUndone is what a command is told went wrong when tab goes as it is:
// "" when it did its part. A file closed with Don't Save did.
func (s *State) leftUndone(tab string) string {
	if key, ok := strings.CutPrefix(tab, mergePrefix); ok {
		if mv := s.merges[key]; mv == nil || !mv.resolved || mv.open() > 0 {
			return baseName(key) + " is not resolved"
		}
		return ""
	}
	if key, ok := diffOf(tab); ok {
		if dv := s.diffs[key]; dv != nil && dv.err != nil {
			return dv.err.Error()
		}
		return ""
	}
	if f := s.files[tab]; f.ready() && f.doc.Dirty() {
		return baseName(tab) + " has changes that are not saved"
	}
	return ""
}

// dropWaits forgets a command that went away; its tabs stay.
func (s *State) dropWaits(c *remote.Call) {
	for tab, waits := range s.command.waits {
		if waits = slices.DeleteFunc(waits, func(w *commandWait) bool { return w.call == c }); len(waits) == 0 {
			delete(s.command.waits, tab)
		} else {
			s.command.waits[tab] = waits
		}
	}
}

// finishWaiting is the one key that ends a wait: a file is saved and its
// tab closed, a diff closed, a merge marked resolved.
func (s *State) finishWaiting(fx flatte.Effects[State]) {
	tab := s.currentFile().path
	if !s.waitedFor(tab) {
		return
	}
	f := s.files[tab]
	switch mv := s.shownMerge(); {
	case mv != nil:
		s.markResolved(mv, fx)
	case f.ready() && (f.doc.Dirty() || f.saving || f.formatting):
		f.closeAfterSave = s.activePane().viewID
		s.saveFile(f, fx)
	default:
		s.requestCloseTab(s.tabIndex(tab), fx)
	}
}

const idWaitDone = "wait.done"

// waitBar says a command waits for the shown tab, with what ends it. A
// merge's own bar has that.
func (v paneView) waitBar(g bool) layout.Node {
	h, btnH := layout.Fixed(1), layout.Fixed(1)
	if g {
		h, btnH = layout.BarSize(), layout.ControlSize()
	}
	what, button := "file", commandOf(mFinishWaiting).label
	switch {
	case v.shownMerge() != nil:
		what, button = "merge", ""
	case v.shownDiff() != nil:
		what, button = "diff", "Done"
	}
	kids := []layout.Node{layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: "A command is waiting for this " + what, Truncate: true}}
	if button != "" {
		kids = append(kids, layout.Button{
			NodeBase: layout.NodeBase{ID: v.id(idWaitDone), H: btnH, PadLeft: 1, PadRight: 1, Tooltip: v.state.tip(button, mFinishWaiting)},
			Label:    button, Default: true,
		})
	}
	return layout.Row{NodeBase: layout.NodeBase{H: h, PadLeft: 1, PadRight: 1, Gap: 1}, Align: layout.AlignCenter, Children: kids}
}

func (s *State) waitClick(target string, fx flatte.Effects[State]) bool {
	if target != idWaitDone {
		return false
	}
	s.focus.Select(int(PaneEditor))
	s.finishWaiting(fx)
	return true
}

// A diff of two files is a diff of the right one against the revision
// "file:" and the left one's path; with no right one, of the left one
// against "file-gone:" and itself.
const (
	fileRevPrefix = "file:"
	goneRevPrefix = "file-gone:"
)

// filesOf is the left file of a diff of two files, and whether there is no
// right one; ok is false for any other revision.
func filesOf(rev string) (left string, gone, ok bool) {
	if left, ok = strings.CutPrefix(rev, fileRevPrefix); ok {
		return left, false, true
	}
	left, ok = strings.CutPrefix(rev, goneRevPrefix)
	return left, ok, ok
}

// filesLabel is what a diff of two files compares: their names, with their
// folders when those are the same.
func filesLabel(left, right string, noLeft, noRight bool) string {
	l, r := filepath.Base(left), filepath.Base(right)
	if l == r && !noRight {
		l, r = filepath.Join(filepath.Base(filepath.Dir(left)), l), filepath.Join(filepath.Base(filepath.Dir(right)), r)
	}
	switch {
	case noLeft:
		return "New file " + filepath.Base(right)
	case noRight:
		return l + " ↔ Deleted"
	}
	return l + " ↔ " + r
}

// reviewLook is what a review of a folder needs to know of its repository.
type reviewLook struct {
	top, branch string
	info        vcs.BranchState
	base, trunk string // where the branch left the main one, and its name ("": it did not)
}

// lookReview reads the repository dir is in, off the loop.
func lookReview(ctx context.Context, dir string, list func(context.Context, string) (vcs.BranchState, error)) (reviewLook, error) {
	info, err := list(ctx, dir)
	if errors.Is(err, vcs.ErrNoRepo) {
		return reviewLook{}, errors.New(filepath.Base(dir) + " is not in a git repository")
	}
	if err != nil {
		return reviewLook{}, err
	}
	l := reviewLook{top: info.Top, branch: info.Branch, info: info}
	if l.branch == "" {
		l.branch = info.Head
	}
	if len(info.Trunk) == 0 || info.Commit == "" {
		return l, nil
	}
	// The later of the two when the local main branch is behind its remote.
	if base, err := vcs.MergeBase(ctx, info.Top, "HEAD", info.Trunk...); err == nil && !strings.HasPrefix(base, info.Commit) {
		l.base = base
		l.trunk = strings.TrimPrefix(strings.TrimPrefix(info.Trunk[0], "refs/heads/"), "refs/remotes/")
	}
	return l, nil
}

// branchNamed is the full ref of the branch the user calls name: a local
// one, a remote's (origin/x), or the only remote one of that name ("": none).
func branchNamed(info vcs.BranchState, name string) string {
	for _, b := range info.Local {
		if name == b.Name || name == refsLocal+b.Name {
			return refsLocal + b.Name
		}
	}
	found := ""
	for _, b := range slices.Concat(info.Remote, info.Followed) {
		if name == b.Name || name == refsRemote+b.Name {
			return refsRemote + b.Name
		}
		for _, r := range info.Remotes {
			if b.Name == r+"/"+name {
				if found != "" {
					return "" // which one is not said
				}
				found = refsRemote + b.Name
			}
		}
	}
	return found
}

// workedIn is a session that works in the tree at top, and its window.
type workedIn struct {
	hubWindow
	sess *agent.Session
	top  string // as the session has it
}

// sessionsIn are the sessions that work in the tree at top, in any window
// (w first), the latest first.
func (w hubWindow) sessionsIn(top string) []workedIn {
	var out []workedIn
	seen := map[string]bool{}
	windows := append([]hubWindow{w}, w.s.shared().each()...)
	for _, at := range windows {
		for id, sess := range at.s.agents.sessions {
			if seen[id] {
				continue
			}
			for _, p := range sess.Places {
				if realPath(p.Top) == realPath(top) {
					seen[id] = true
					out = append(out, workedIn{at, sess, p.Top})
					break
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b workedIn) int {
		if c := b.sess.Last.Compare(a.sess.Last); c != 0 {
			return c
		}
		return strings.Compare(a.sess.ID, b.sess.ID)
	})
	return out
}

// takeReview opens the review c asks for: the branch's named, or the
// session's that works in the folder's tree (the latest, or the one named),
// else the checked-out branch's, else what is not committed.
func (w hubWindow) takeReview(c *remote.Call, place func(string) hubWindow) {
	dir, list := c.Files[0].Path, w.s.deps.listBranches
	flatte.Go(w.fx, "command.review",
		func(ctx context.Context) (reviewLook, error) { return lookReview(ctx, dir, list) },
		func(s *State, l reviewLook, err error) {
			if err != nil {
				s.refuse(c, err, w.fx)
				return
			}
			reply := remote.Reply{Done: true}
			sessions := w.sessionsIn(l.top)
			for _, at := range sessions {
				reply.Sessions = append(reply.Sessions, remote.Session{ID: at.sess.ID, Title: agent.PlainText(at.sess.Title(), 60), Agent: agent.AdapterOf(at.sess.Agent).Name, Last: at.sess.Last})
			}
			ref := ""
			if c.Session != "" {
				if ref = branchNamed(l.info, c.Session); ref != "" {
					sessions, reply.Sessions = nil, nil
				}
			}
			pull, asked := vcs.ParsePull(c.Session)
			if asked = asked && ref == "" && !(len(c.Session) >= shownSessionID && slices.ContainsFunc(sessions, func(at workedIn) bool { return strings.HasPrefix(at.sess.ID, c.Session) })); asked {
				sessions, reply.Sessions = nil, nil
			}
			if c.Session != "" && ref == "" && !asked {
				sessions = slices.DeleteFunc(sessions, func(at workedIn) bool { return !strings.HasPrefix(at.sess.ID, c.Session) })
				if len(sessions) == 0 {
					s.refuse(c, errors.New("No session "+c.Session+" works in "+filepath.Base(l.top)+", and it has no such branch"), w.fx)
					return
				}
			}
			if len(sessions) > 0 {
				at := sessions[0]
				at.s.openSessionChanges(at.sess.ID, at.top, at.fx)
				if sh := at.s.shell; sh != nil {
					sh.key = sh.windowOf(at.s).id
				}
				reply.What = "Reviewing " + quoteTitle(at.sess)
				c.Reply(reply)
				return
			}
			at := w
			if sh := s.shell; sh != nil && !s.asksFrom(c.Window) && sh.holdingPath(l.top) == nil {
				s.requestSwitch(l.top, nil, w.fx) // its own window
				if sh.holdingPath(l.top) == nil {
					s.refuse(c, errors.New("Could not open "+filepath.Base(l.top)), w.fx)
					return
				}
			}
			if s.shell != nil {
				at = place(l.top)
			} else if s.noFolder {
				s.requestSwitch(l.top, nil, w.fx)
			}
			if asked {
				at.s.openReviewTab(at.s.reviewPull(l.top, pull, at.fx), at.fx)
				reply.What = "Reviewing " + pullName(pull.Number)
			} else {
				reply.What = at.s.reviewBranch(l, ref, at.fx)
			}
			c.Reply(reply)
		})
}

// shownSessionID is how much of a session's ID the penne command shows: that
// much of one that is all digits is not a pull request's number.
const shownSessionID = 8

// openReviewTab shows cl, after the tabs that come back when the workspace is
// being opened.
func (s *State) openReviewTab(cl *changeList, fx flatte.Effects[State]) {
	if tab := changesTab(cl.key()); s.scanned() {
		s.openTab(tab, true, fx)
	} else {
		s.openWhenScanned(tab, fx)
	}
}

// reviewBranch opens the review of the branch at ref ("": the one checked
// out in the tree l is of, or with no commits of its own what is not
// committed there), and says which.
func (s *State) reviewBranch(l reviewLook, ref string, fx flatte.Effects[State]) string {
	if ref == "" && l.base != "" && !l.info.Detached {
		ref = refsLocal + l.branch
	}
	if ref != "" {
		s.openReviewTab(s.startBranchReview(l.top, ref, l.info.Remotes, fx), fx)
		return "Reviewing " + shortRef(ref)
	}
	cl := changeList{dir: l.top, against: l.base, name: l.trunk}
	if realPath(l.top) == realPath(s.rootAbs()) {
		cl.dir = s.rootAbs()
	}
	if s.scanned() {
		s.showChangeList(cl, fx)
	} else { // its tab opens after the ones that come back
		key := cl.key()
		s.changes[key] = &cl
		s.loadChanges(&cl, fx)
		s.openWhenScanned(changesTab(key), fx)
	}
	if l.base == "" {
		return "Showing what is not committed in " + filepath.Base(l.top)
	}
	return "Comparing " + l.branch + " with " + l.trunk
}
