package app

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// Open files are compared with the disk every checkEvery, when opened again
// and before a save. One that differs asks which version to show, in a bar
// over it: agents write files all the time, so nothing pops up.

const (
	checkEvery = 2 * time.Second

	idDiskUse     = "disk.use"
	idDiskKeep    = "disk.keep"
	idDiskCompare = "disk.compare"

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
	if strings.HasPrefix(rev, sessionRevPrefix) {
		return rev, "", false // whatever the session's ID has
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
	moved   bool // and the path leads to another file than the one opened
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
	}
	type checkResult struct {
		looks       []look
		settings    settingsRead
		settingsErr error
	}
	var looks []look
	for _, f := range files {
		if f.ready() && !f.saving && f.ver.Known() {
			looks = append(looks, look{f: f, path: f.path, was: f.ver})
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
				looks[i].now, looks[i].err = workspace.Current(paths[i], looks[i].was)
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
					s.useDisk(f, fx)
				case f.disk == nil:
					f.disk = &diskChange{ver: l.now}
				default:
					f.disk.ver = l.now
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
	kids := []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: what, Style: layout.TextStyle{Color: layout.ColorWarning}, Truncate: true},
	}
	if f.disk.ver.Gone {
		kids = append(kids, button(idDiskUse, "Close Tab", "Close it without saving"), keep)
	} else {
		kids = append(kids, button(idDiskCompare, "Compare", "Show what differs"),
			button(idDiskUse, "Show Disk Version", "Undo brings this version back"), keep)
	}
	return layout.Row{NodeBase: layout.NodeBase{H: h, PadLeft: 1, PadRight: 1, Gap: 1}, Align: layout.AlignCenter, Children: kids}
}

// diskClick handles a press on the bar.
func (s *State) diskClick(target string, fx flatte.Effects[State]) bool {
	if target != idDiskUse && target != idDiskKeep && target != idDiskCompare {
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
		s.useDisk(f, fx)
	}
	return true
}

// useDisk puts the disk's version in f's buffer, as one edit undo takes
// back.
func (s *State) useDisk(f *openFile, fx flatte.Effects[State]) {
	root, path, version := s.root, f.path, f.doc.Version()
	lang, _ := s.languageFor(path)
	flatte.Latest(fx, "file.reload:"+path,
		func(ctx context.Context) (loaded, error) { return loadFile(ctx, root, path, lang) },
		func(s *State, l loaded, err error) {
			switch {
			case s.root != root || s.files[path] != f:
				return
			case err != nil:
				s.notice = "Could not read " + baseName(path) + ": " + err.Error()
				return
			case f.doc.Version() != version:
				s.notice = baseName(path) + " was edited meanwhile: choose again"
				return
			}
			s.keepText(path, l.text, false, s.outsideLabel(path), fx)
			view := s.viewForFile(f)
			back := f.asked.line > 0 && view.Cursor().Line == min(f.asked.line, f.doc.Lines())-1 // still where it was opened
			before := f.doc.Text()
			f.doc.ReplaceText(l.text)
			f.doc.MarkSaved(f.doc.Version())
			f.ver, f.target, f.disk, f.saveErr, f.newFinal = l.file.Version, l.file.Target, nil, nil, false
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
			s.colorize(f, fx)
		})
}

// diskBase is the file on disk as a diff's left side.
func diskBase(root, path string) (vcs.Base, error) {
	f, err := readIn(root, path)
	if errors.Is(err, fs.ErrNotExist) {
		return vcs.Base{New: true, Rev: diskRev}, nil
	}
	return vcs.Base{Lines: f.Lines, Rev: diskRev, Endings: f.Endings}, err
}
