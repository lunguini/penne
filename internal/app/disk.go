package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// Open files are compared with the disk every checkEvery, when opened again
// and before a save. One that differs asks which version to show, in a bar
// over it: agents write files all the time, so nothing pops up. Or, when
// set to (Editor ▸ When a file changes on disk), a tab without unsaved
// edits follows the disk.
//
// A tab without unsaved edits that waits for the answer is stale: it shows
// a text nothing else has. The language servers get the disk's in its place
// (serverText), so other files are checked against what is really there;
// what is said of the disk's text is not shown on the tab's (holdStale),
// and a line of the disk's is found in it by docLine.

const (
	checkEvery = 2 * time.Second

	idDiskUse     = "disk.use"
	idDiskKeep    = "disk.keep"
	idDiskCompare = "disk.compare"
	idDiskAll     = "disk.all"

	// diskRev is the revision of a diff against the file on disk (no git
	// revision contains a colon first).
	diskRev = ":disk"
	// indexRev compares the working copy with what is staged (git's
	// ":0:path"): the changes a commit would leave out. stagedRev compares
	// what is staged with HEAD: the changes it would take. A revision
	// "a..b" (revPair) compares a with b, neither the working copy.
	indexRev  = ":0"
	stagedRev = "HEAD.." + indexRev
)

// revPair is a diff's two revisions when its right side is one too
// ("a..b"), not the working copy.
func revPair(rev string) (base, right string, ok bool) {
	if _, _, files := filesOf(rev); files || strings.HasPrefix(rev, sessionRevPrefix) {
		return rev, "", false // whatever the session's ID, or the file's path, has
	}
	base, right, ok = strings.Cut(rev, "..")
	return base, right, ok && base != "" && right != ""
}

// commitRev compares a commit with its first parent.
func commitRev(hash string) string { return hash + "^.." + hash }

// commitOf is the commit a commitRev compares, "" for another revision.
func commitOf(rev string) string {
	from, to, ok := revPair(rev)
	if !ok || from != to+"^" {
		return ""
	}
	return to
}

// diskChange is a file's other version on disk. blocked: a save found it,
// and did not write.
type diskChange struct {
	ver     workspace.Version
	blocked bool
	moved   bool         // and the path leads to another file than the one opened
	text    *buffer.Text // what it reads, for the language servers (nil: gone, or not read)
	failed  bool         // following it did not work: ask
}

// stale reports a tab that shows a version older than the disk's with no
// edits of its own.
func (f *openFile) stale() bool { return f.ready() && f.disk != nil && !f.doc.Dirty() }

// serverText is f's text for the language servers: the disk's when f is
// stale and it was read (disk, else nil), else the document's.
func (f *openFile) serverText() (text buffer.Text, disk *buffer.Text) {
	if f.stale() && f.disk.text != nil {
		return *f.disk.text, f.disk.text
	}
	return f.doc.Text(), nil
}

// docLine is where line i of the file on disk is in f's text: elsewhere
// only when f is stale.
func (f *openFile) docLine(i int) int {
	text, disk := f.serverText()
	if disk == nil {
		return i
	}
	e, ok := editor.EditBetween(text, f.doc.Text())
	if !ok {
		return i
	}
	if at, ok := e.Moved(i); ok {
		return at
	}
	return max(min(i, e.From+e.Lines-1), e.From)
}

// holdStale drops what was said about a file's text as the disk goes on
// without it: it is about lines that are elsewhere now. Once the tab shows
// the disk's version, or is edited, the servers and linters are heard again.
func (s *State) holdStale() {
	for _, f := range s.files {
		if f.fileDoc == nil || f.stale() == f.outdated {
			continue
		}
		f.outdated = !f.outdated
		f.diagnostics = diagnostics{changes: f.diagnostics.changes + 1}
		f.tokens, f.inlays = semanticTokens{}, inlayHints{}
		if s.diagnosticHover.file == f {
			s.stopDiagnosticHover()
		}
		if !f.outdated {
			s.seedProblems(f)
		}
	}
}

// staleFiles are the window's stale files the disk still has.
func (s *State) staleFiles() []*openFile {
	var out []*openFile
	for _, f := range s.files {
		if f.stale() && !f.disk.ver.Gone {
			out = append(out, f)
		}
	}
	return out
}

// followsDisk reports whether f, found changed to now on disk, takes the
// new version unasked: it is set to, f has no unsaved edits, and this
// version was not tried before.
func (s *State) followsDisk(f *openFile, now workspace.Version) bool {
	return s.settings.cfg.Editor.DiskChanges == config.DiskChangesFollow && !f.doc.Dirty() && !now.Gone &&
		(f.disk == nil || !f.disk.failed && !f.disk.blocked && !f.disk.moved || !f.disk.ver.Same(now))
}

// onDisk is where the file named path is.
func onDisk(root, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(root, filepath.FromSlash(path))
}

func (s *State) watchDisk(fx flatte.Effects[State]) {
	_ = flatte.Every(fx, "files.check", checkEvery, func(s *State, _ time.Time) {
		if s.checking {
			return // a slow disk: the last look is not over
		}
		var fs []*openFile
		for _, f := range s.files {
			fs = append(fs, f)
		}
		s.checkDiskMode(fs, fx, false, true)
		s.checkDiffDisks(fx)
	})
}

// checkDisk compares files with the disk, off the loop.
func (s *State) checkDisk(files []*openFile, fx flatte.Effects[State]) {
	s.checkDiskMode(files, fx, false, false)
}

// checkDiskAfterBranch reloads clean open files that changed with the branch.
func (s *State) checkDiskAfterBranch(files []*openFile, fx flatte.Effects[State]) {
	if s.checking {
		s.reloadCleanAfterCheck = true
		return
	}
	s.checkDiskMode(files, fx, true, false)
}

func (s *State) checkDiskMode(files []*openFile, fx flatte.Effects[State], reloadClean, checkSettings bool) {
	type look struct {
		f        *openFile
		path     string
		was, now workspace.Version
		err      error
		known    *diskChange // what was found on disk before
		text     *buffer.Text
	}
	type checkResult struct {
		looks       []look
		settings    settingsRead
		settingsErr error
	}
	var looks []look
	for _, f := range files {
		if f.ready() && !f.saving && f.ver.Known() {
			looks = append(looks, look{f: f, path: f.path, was: f.ver, known: f.disk})
		}
	}
	st := &s.settings
	settingsPath, settingsPrev := "", workspace.FileStamp{}
	if checkSettings && st.path != "" && st.loaded && !st.checking && st.saves == 0 && s.watchesSettings() {
		settingsPath, settingsPrev = st.path, st.stamp
		st.checking = true
	}
	if len(looks) == 0 && settingsPath == "" {
		return
	}
	root := s.root
	paths := make([]string, len(looks))
	for i, l := range looks {
		paths[i] = onDisk(root, l.path)
	}
	s.checking = true
	flatte.Go(fx, "files.compare",
		func(ctx context.Context) (checkResult, error) {
			for i := range looks {
				if ctx.Err() != nil {
					return checkResult{}, ctx.Err()
				}
				l := &looks[i]
				if l.now, l.err = workspace.Current(paths[i], l.was); l.err != nil || l.now.Gone || l.now.Same(l.was) {
					continue
				}
				if l.known != nil && l.known.text != nil && l.known.ver.Same(l.now) {
					l.text = l.known.text
				} else if file, err := readIn(root, l.path); err == nil {
					text := buffer.NewFile(file.Lines, file.CRLF, file.FinalNewline, file.AlternateEndings)
					l.now, l.text = file.Version, &text
				}
			}
			out := checkResult{looks: looks}
			if settingsPath != "" {
				if workspace.StatFile(settingsPath) == settingsPrev {
					out.settings.same = true
				} else {
					out.settings, out.settingsErr = readSettingsFile(settingsPath)
				}
			}
			return out, nil
		},
		func(s *State, out checkResult, err error) {
			s.checking = false
			if settingsPath != "" {
				st := &s.settings
				st.checking = false
				if err == nil && out.settingsErr == nil && !out.settings.same && st.path == settingsPath && st.saves == 0 && st.stamp == settingsPrev {
					s.settingsFileChanged(out.settings, fx)
					s.settingsElsewhere(out.settings)
				}
			}
			if s.reloadCleanAfterCheck { // this look may be from before the switch: look again
				s.reloadCleanAfterCheck = false
				if s.root == root {
					var all []*openFile
					for _, f := range s.files {
						all = append(all, f)
					}
					s.checkDiskMode(all, fx, true, false)
				}
				return
			}
			if err != nil || s.root != root {
				return
			}
			for _, l := range out.looks {
				f := l.f
				if l.err != nil || f.path != l.path || s.files[l.path] != f || f.saving || f.ver != l.was {
					continue // closed, saved or chosen meanwhile
				}
				if !l.now.Same(f.ver) && !l.now.Gone && (f.disk == nil || !f.disk.ver.Same(l.now)) {
					s.keepDisk(f.path, s.outsideLabel(f.path), fx) // an agent, a checkout or a formatter changed it
				}
				switch {
				case l.now.Same(f.ver) && (f.disk == nil || !f.disk.moved):
					f.ver, f.disk = l.now, nil
				case reloadClean && l.now.Gone:
					f.disk = &diskChange{ver: l.now}
				case reloadClean && !f.doc.Dirty():
					s.useDisk(f, nil, fx)
				case s.followsDisk(f, l.now):
					s.useDisk(f, &diskChange{ver: l.now, text: l.text}, fx)
				case f.disk == nil:
					f.disk = &diskChange{ver: l.now, text: l.text}
					if v := s.viewForFile(f); f.stale() && f.asked.onDisk && v != nil && v.Cursor().Line == min(f.asked.line, f.doc.Lines())-1 {
						s.jumps[f.path] = f.asked // opened at a line of the version just found
						s.jump(f)
					}
				default:
					f.disk.ver, f.disk.text = l.now, l.text
				}
			}
		})
}

// diskFile is the file shown (or compared) that differs on disk, or nil.
func (s *State) diskFile() *openFile {
	return s.paneView(s.pane).diskFile()
}

// diskBar asks which version of f to show.
func (s *State) diskBarAt(v paneView, f *openFile, g bool) layout.Node {
	h, btnH := layout.Fixed(1), layout.Fixed(1)
	if g {
		h, btnH = layout.BarSize(), layout.ControlSize()
	}
	button := func(id, label, tip string) layout.Node {
		return layout.Button{
			NodeBase: layout.NodeBase{ID: v.id(id), H: btnH, PadLeft: 1, PadRight: 1, Tooltip: tip, Box: layout.Box{Round: true, Interactive: true}},
			Label:    label, Style: layout.TextStyle{Color: layout.ColorAccent}, Plain: true,
		}
	}
	what := "Changed on disk"
	if f.disk.ver.Gone {
		what = "Deleted on disk"
	} else if f.stale() {
		what = "Older than the file on disk"
	}
	if f.disk.blocked {
		what = "Not saved: c" + what[1:]
		if f.disk.ver.Gone {
			what = "Not saved: deleted on disk"
		}
		if f.disk.moved {
			what = "Not saved: " + workspace.ErrMoved.Error()
		}
	} else if f.doc.Dirty() {
		what += "; you have unsaved changes"
	}
	keep := button(idDiskKeep, "Keep This Version", "Saving it then replaces the one on disk")
	if f.disk.blocked {
		keep = button(idDiskKeep, "Save This Version", "Replace the one on disk")
	}
	says := layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: what, Style: layout.TextStyle{Color: layout.ColorWarning}, Truncate: true}
	var kids []layout.Node
	if f.disk.ver.Gone {
		kids = append(kids, button(idDiskUse, "Close Tab", "Close it without saving"), keep)
	} else {
		kids = append(kids, button(idDiskCompare, "Compare", "Show what differs"),
			button(idDiskUse, "Show Disk Version", "Undo brings this version back"))
		if n := len(s.staleFiles()); f.stale() && n > 1 {
			kids = append(kids, button(idDiskAll, fmt.Sprintf("Show All %d", n), fmt.Sprintf("Show the disk version of all %d open files that changed and have no unsaved edits", n)))
		}
		kids = append(kids, keep)
	}
	line := func(kids ...layout.Node) layout.Node {
		return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: h, PadLeft: 1, PadRight: 1, Gap: 1}, Align: layout.AlignCenter, Children: kids}
	}
	// In a narrow pane the choices go under what is asked.
	cols := len(what) + 2
	for _, k := range kids {
		cols += len(k.(layout.Button).Label) + 3
	}
	return layout.Fit{
		Preferred: line(append([]layout.Node{says}, kids...)...),
		Fallback:  layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{line(says), line(kids...)}},
		MinWidth:  layout.Points(cols * 13 / 2).Cells(cols),
	}
}

// diskClick handles a press on the bar.
func (s *State) diskClick(target string, fx flatte.Effects[State]) bool {
	if target != idDiskUse && target != idDiskKeep && target != idDiskCompare && target != idDiskAll {
		return false
	}
	f := s.diskFile()
	if f == nil {
		return true
	}
	s.focus.Select(int(PaneEditor))
	if target == idDiskCompare {
		s.openDiff(f.path, diskRev, true, fx)
		return true
	}
	if tab := diffTab(diffKey(f.path, diskRev)); s.currentFile().path == tab { // chosen: back to the file
		s.openTab(f.path, false, fx)
		s.closeTab(tab, fx)
	}
	if target == idDiskAll {
		for _, f := range s.staleFiles() {
			s.useDisk(f, nil, fx)
		}
		return true
	}
	switch {
	case target == idDiskKeep:
		blocked := f.disk.blocked
		if f.disk.moved {
			f.target = workspace.FileTarget{} // where it leads now will do
		}
		f.ver, f.disk, f.saveErr = f.disk.ver, nil, nil
		f.doc.MarkSaved(^uint64(0)) // the disk has something else, whatever undo goes back to
		s.keepTab(f.path)
		if blocked {
			s.saveFile(f, fx)
		}
	case f.disk.ver.Gone:
		f.doc.MarkSaved(f.doc.Version())
		s.closeTab(f.path, fx)
	default:
		s.useDisk(f, nil, fx)
	}
	return true
}

// useDisk puts the disk's version in f's buffer, as one edit undo takes
// back; carets and scroll positions stay on their lines. followed is the
// change it shows unasked (followsDisk; nil: the user chose it): then the
// status bar says so, and when it cannot the choice is the user's.
func (s *State) useDisk(f *openFile, followed *diskChange, fx flatte.Effects[State]) {
	root, path, version, before := s.root, f.path, f.doc.Version(), f.doc.Text()
	lang, _ := s.languageFor(path)
	type reload struct {
		loaded
		ops []diff.Op
	}
	flatte.Latest(fx, "file.reload:"+path,
		func(ctx context.Context) (reload, error) {
			l, err := loadFile(ctx, root, path, lang)
			if err != nil {
				return reload{}, err
			}
			return reload{l, diff.LinesContext(ctx, before.LinesRange(nil, 0, before.Lines()), l.text.LinesRange(nil, 0, l.text.Lines()))}, ctx.Err()
		},
		func(s *State, l reload, err error) {
			switch {
			case s.root != root || s.files[path] != f:
				return
			case err != nil && followed != nil:
				followed.failed = true
				f.disk = followed
				return
			case err != nil:
				s.notice = "Could not read " + baseName(path) + ": " + err.Error()
				return
			case f.disk == nil && f.ver.Same(l.file.Version) && !f.doc.Dirty():
				return // another window has shown it
			case f.doc.Version() != version && followed != nil:
				return // edited meanwhile: the next look asks
			case f.doc.Version() != version:
				s.notice = baseName(path) + " was edited meanwhile: choose again"
				return
			}
			s.keepTextFor(path, l.text, false, s.outsideLabel(path), fx)
			view := s.viewForFile(f)
			back := f.asked.line > 0 && view.Cursor().Line == min(f.asked.line, f.doc.Lines())-1 // still where it was opened
			keepPlaces := s.placesIn(f)
			f.doc.ReplaceText(l.text)
			f.doc.MarkSaved(f.doc.Version())
			f.ver, f.target, f.disk, f.saveErr, f.newFinal = l.file.Version, l.file.Target, nil, nil, false
			keepPlaces(l.ops)
			if e, ok := editor.EditBetween(before, f.doc.Text()); ok {
				if s.showsFile(f) {
					s.find.noteEdit(e)
				}
				if f.colors != nil {
					f.colors.Edit(f.doc.Text(), e.From, e.To+1, e.From+e.Lines)
				}
			}
			s.reblameFile(f, fx) // what git says of the text it had is void
			if s.showsFile(f) {
				s.clampScroll()
			}
			if back {
				s.jumps[path] = f.asked
				s.jump(f)
			}
			if followed != nil {
				s.noteFollowed(path)
			}
			s.colorize(f, fx)
		})
}

// noteFollowed says in the status bar that path took the disk's version,
// counting the files since anything else was said there; it never takes
// another notice's place.
func (s *State) noteFollowed(path string) {
	if s.notice == "" || s.notice != s.followedNote {
		s.followed = nil
	}
	if s.notice != "" && s.followed == nil {
		return
	}
	if s.followed == nil {
		s.followed = map[string]bool{}
	}
	s.followed[path] = true
	s.notice = "Updated " + baseName(path) + " from disk"
	if n := len(s.followed); n > 1 {
		s.notice = fmt.Sprintf("Updated %d files from disk", n)
	}
	s.followedNote = s.notice
}

// placesIn takes the carets and scroll positions every window's panes have
// in f before its text is replaced; what it returns puts them back on their
// lines, given the edit script to the new text.
func (s *State) placesIn(f *openFile) func([]diff.Op) {
	type caret struct {
		view    *editor.View
		sels    []editor.Sel
		primary int
	}
	var carets []caret
	var lines []*int
	for _, w := range s.windowsNow() {
		g := w.s.fileOf(f.fileDoc)
		if g == nil {
			continue
		}
		for i := range w.s.panes {
			p := &w.s.panes[i]
			if !f.doc.HasView(p.viewID) {
				continue
			}
			view := f.doc.View(p.viewID)
			sels, primary := view.Sels()
			carets = append(carets, caret{view, sels, primary})
			if p.posOf == g.path {
				lines = append(lines, &p.scroll)
			}
			for j := range p.tabs {
				if t := &p.tabs[j]; t.path == g.path && t.pos != nil {
					lines = append(lines, &t.pos.scroll)
				}
			}
		}
	}
	return func(ops []diff.Op) {
		for _, c := range carets {
			for i := range c.sels {
				c.sels[i].Anchor.Line = movedLine(ops, c.sels[i].Anchor.Line)
				c.sels[i].Cursor.Line = movedLine(ops, c.sels[i].Cursor.Line)
			}
			c.view.SetSels(c.sels, c.primary)
		}
		for _, line := range lines {
			*line = movedLine(ops, *line)
		}
	}
}

// movedLine is where ops, the script from an old text to a new one, leave
// the old one's line i: one rewritten, as far into the new lines; one that
// is gone, where it was.
func movedLine(ops []diff.Op, i int) int {
	for k, op := range ops {
		if i < op.A0 || i >= op.A1 {
			continue
		}
		if op.Kind == diff.Equal {
			return op.B0 + i - op.A0
		}
		if k+1 < len(ops) && ops[k+1].Kind == diff.Insert {
			return min(op.B0+i-op.A0, ops[k+1].B1-1)
		}
		return op.B0
	}
	return i
}

// diskBase is the file on disk as a diff's left side.
func diskBase(root, path string) (vcs.Base, error) {
	f, err := readIn(root, path)
	if errors.Is(err, fs.ErrNotExist) {
		return vcs.Base{New: true, Rev: diskRev}, nil
	}
	return vcs.Base{Lines: f.Lines, Rev: diskRev, Endings: f.Endings}, err
}
