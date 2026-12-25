package app

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/restore"
)

// A file or folder renamed in Files takes with it everything Penne keeps by
// its path, in every window that knows it, inside its folder or not: moved
// tells pathFollowers, then the language servers. A new thing kept by path
// is a row there, and says so in pathsHeld (TestNoPathIsForgotten).

// fileMove is a file or folder renamed.
type fileMove struct {
	from, to         string   // absolute, as the windows name them
	realFrom, realTo string   // with links resolved, as a save's target is
	files            []string // the files in it, below from ("" itself), at most movedFiles
}

// movedFiles is how many of a folder's files the language servers are told
// of at once; the tree watch's next look tells of the rest.
const movedFiles = 2000

// disk is where the file at the absolute path is now.
func (m *fileMove) disk(path string) string { return remapTreePath(path, m.from, m.to) }

// windowMove is a fileMove as one window sees it.
type windowMove struct {
	*fileMove
	names  func(path string) string // what the window calls the file it called path
	fx     flatte.Effects[State]
	reload []string    // files that were loading, by their new names
	files  []*openFile // those open that moved
}

// tab is what a tab of path, a file's or a page's about one, is now.
func (m *windowMove) tab(path string) string { return remapTabPath(path, m.names) }

// moveIn is m in window s.
func (s *State) moveIn(m *fileMove, fx flatte.Effects[State]) *windowMove {
	was := s.rootAbs()
	root := m.disk(was)                 // the window's own folder may be in the one renamed
	from, inside := within(was, m.from) // as the window names it, inside its folder
	to, _ := within(was, m.to)
	return &windowMove{fileMove: m, fx: fx, names: func(path string) string {
		switch {
		case path == "" || isPage(path):
			return path
		case filepath.IsAbs(path):
			return m.disk(path)
		case root != was:
			return onDisk(root, path)
		case inside:
			return remapTreePath(path, from, to)
		}
		return path
	}}
}

// pathFollower moves one kind of thing kept by path: what the windows share
// (hub), or what each holds itself (window).
type pathFollower struct {
	name   string
	hub    func(h *hub, m *fileMove)
	window func(s *State, m *windowMove)
}

// pathFollowers run in order: the open files before what looks them up. (A
// function, as what they start may come to a rename again.)
func pathFollowers() []pathFollower {
	return []pathFollower{
		{name: "Undo of changes across files", hub: func(h *hub, m *fileMove) {
			for _, set := range h.changes {
				for _, c := range set.files {
					c.disk = m.disk(c.disk)
				}
				if set.move != nil {
					set.move.follow(m)
				}
			}
		}},
		{name: "read-only files agreed to", hub: func(h *hub, m *fileMove) { h.readOnlyOK = moveKeys(h.readOnlyOK, m.disk) }},
		{name: "language servers' documents", window: (*State).moveLanguageDocs},
		{name: "open files", window: (*State).moveFiles},
		{name: "tabs", window: func(s *State, m *windowMove) {
			for i := range s.panes {
				p := &s.panes[i]
				p.posOf = m.tab(p.posOf)
				for j := range p.tabs {
					if p.tabs[j].terminal == nil {
						p.tabs[j].path = m.tab(p.tabs[j].path)
					}
				}
			}
			s.lastEditorPath, s.seenFile = m.tab(s.lastEditorPath), m.tab(s.seenFile)
			s.treeShown = m.names(s.treeShown) // the same file: Files stays on the row renamed
		}},
		{name: "recent files", window: func(s *State, m *windowMove) {
			for i := range s.recent {
				s.recent[i] = m.names(s.recent[i])
			}
			s.followed = moveKeys(s.followed, m.names)
		}},
		{name: "bookmarks", window: func(s *State, m *windowMove) {
			for i := range s.bookmarks {
				s.bookmarks[i].Path = m.names(s.bookmarks[i].Path)
			}
		}},
		{name: "Go Back", window: func(s *State, m *windowMove) {
			for p := range s.keptPlaces() {
				p.path = m.tab(p.path)
			}
			w := &s.navigationWatch
			w.at.path, w.seen.path = m.tab(w.at.path), m.tab(w.seen.path)
		}},
		{name: "places to show", window: func(s *State, m *windowMove) {
			s.jumps = moveKeys(s.jumps, m.tab)
			for path, p := range s.jumps {
				p.path = m.tab(p.path)
				s.jumps[path] = p
			}
		}},
		{name: "files that did not load", window: func(s *State, m *windowMove) { s.loadFailed = moveKeys(s.loadFailed, m.names) }},
		{name: "commands that wait", window: func(s *State, m *windowMove) {
			waits := s.command.waits
			if len(waits) == 0 {
				return
			}
			s.command.waits = make(map[string][]*commandWait, len(waits))
			for tab, ws := range waits {
				s.command.waits[m.tab(tab)] = append(s.command.waits[m.tab(tab)], ws...)
			}
		}},
		{name: "kept state", window: func(s *State, m *windowMove) {
			r := &s.restore
			r.views, r.unsaved, r.languages = moveKeys(r.views, m.names), moveKeys(r.unsaved, m.names), moveKeys(r.languages, m.names)
			r.indents = moveKeys(r.indents, m.names)
			r.last = nil
		}},
		{name: "find", window: func(s *State, m *windowMove) {
			if next := m.names(s.find.key.path); next != s.find.key.path {
				s.find.searching = false
				s.find.key.path, s.find.key.version = next, 0
				s.find.searcher, s.find.matches, s.find.current = nil, nil, -1
			}
		}},
		{name: "search results", window: func(s *State, m *windowMove) {
			s.search.moved(m)
			s.findWin.search.moved(m)
		}},
		{name: "problems", window: func(s *State, m *windowMove) {
			p := &s.problems
			p.elsewhere, p.folded = moveKeys(p.elsewhere, m.names), moveKeys(p.folded, m.names)
			p.gen++
		}},
		{name: "diffs", window: func(s *State, m *windowMove) {
			for rev, now := range s.renames { // before the diffs are read again by them
				s.renames[rev] = moveKeys(now, m.names)
			}
			for i := range s.clips {
				s.clips[i].name = m.names(s.clips[i].name)
			}
			s.remapDiffs(m.names, m.fx)
		}},
		{name: "histories", window: func(s *State, m *windowMove) {
			s.histories = moveKeys(s.histories, func(key string) string { return movePageKey(key, m.names) })
			for _, hl := range s.histories {
				hl.path = m.names(hl.path)
			}
		}},
		{name: "merges", window: func(s *State, m *windowMove) {
			s.merges = moveKeys(s.merges, m.names)
			for _, mv := range s.merges {
				mv.path, mv.target = m.names(mv.path), mv.target.Renamed(m.realFrom, m.realTo)
			}
		}},
		{name: "accepted changes", window: func(s *State, m *windowMove) {
			name := func(key string) string {
				session, path, _ := strings.Cut(key, "\x00")
				if restore.IsBranchReview(session) { // its files have the names its commits give them
					return key
				}
				return acceptedKey(session, m.names(path))
			}
			s.agents.accepted, s.agents.looks = moveKeys(s.agents.accepted, name), moveKeys(s.agents.looks, name)
			for i := range s.agents.marked {
				s.agents.marked[i].key = name(s.agents.marked[i].key)
			}
		}},
		{name: "comments", window: (*State).moveComments},
		{name: "second opinions", window: func(s *State, m *windowMove) {
			s.moveOpinions(func(review, path string) string {
				if restore.IsBranchReview(review) {
					return path
				}
				return m.names(path)
			})
		}},
		{name: "a failed commit's output", window: func(s *State, m *windowMove) {
			s.commit.failedTop = m.disk(s.commit.failedTop)
			if s.output != nil {
				s.output.top = m.disk(s.output.top)
			}
		}},
		{name: "Files", window: (*State).moveTree},
		{name: "a row cut or dragged in Files", window: func(s *State, m *windowMove) {
			s.treeCut = m.names(s.treeCut)
			s.endTreeDrag("", false)
		}},
	}
}

// moved tells of m, a rename just made: everything kept by path goes with
// it, in every window.
func (s *State) moved(m *fileMove, fx flatte.Effects[State]) {
	h, windows, followers := s.shared(), s.windowsNow(), pathFollowers()
	for _, fo := range followers {
		if fo.hub != nil {
			fo.hub(h, m)
		}
	}
	moves := make([]*windowMove, len(windows))
	for i, w := range windows {
		if w.s == s {
			w.fx = fx
		}
		moves[i] = w.s.moveIn(m, w.fx)
		for _, fo := range followers {
			if fo.window != nil {
				fo.window(w.s, moves[i])
			}
		}
	}
	for _, rel := range m.files {
		h.wrote(filepath.Join(m.from, rel), lsp.FileDeleted)
		h.wrote(filepath.Join(m.to, rel), lsp.FileCreated)
	}
	for i, w := range windows { // once no window has the old name
		w.s.showMoved(moves[i])
	}
}

// showMoved brings what window s shows up to date after m.
func (s *State) showMoved(m *windowMove) {
	for _, f := range m.files {
		if f.ready() {
			lang, _ := s.languageFor(f.path)
			s.setFileLanguage(f, lang, m.fx)
		}
	}
	for _, path := range m.reload {
		s.loadFile(path, m.fx)
	}
	s.loadPanes(m.fx)
	s.requestFind(false, m.fx)
	s.syncLanguage(m.fx)
}

// moveLanguageDocs closes the documents that move on their servers, under
// the names those know; syncLanguage opens them under the new ones.
func (s *State) moveLanguageDocs(m *windowMove) {
	clear(s.servers.vue) // a project's own server moves with its folder: looked for again
	for path, doc := range s.servers.docs {
		if m.names(path) == path {
			continue
		}
		if svc := s.servers.services[doc.key]; svc != nil {
			svc.service.Close(s.fileURI(path))
		}
		forgetLanguage(doc.file)
		delete(s.servers.docs, path)
	}
}

func (s *State) moveFiles(m *windowMove) {
	files := make(map[string]*openFile, len(s.files))
	for path, f := range s.files {
		next := m.names(path)
		if next != path && f.loading {
			loaded := loadingFile(next)
			files[next] = loaded
			if s.showsFile(f) {
				s.setCurrentFile(loaded)
			}
			f.move = nil
			m.reload = append(m.reload, next)
			continue
		}
		if next != path {
			f.path = next
			f.target = f.target.Renamed(m.realFrom, m.realTo)
			if f.disk != nil && f.disk.ver.Gone { // a look before Penne said where it is
				f.disk = nil
			}
			m.files = append(m.files, f)
		}
		if f.move != nil {
			f.move.moving.Store(false)
		}
		f.origin.Top = m.names(f.origin.Top)
		files[next] = f
	}
	s.files = files
}

// moved takes the results in files that moved with them.
func (sr *searchState) moved(m *windowMove) {
	for i := range sr.rows {
		r := &sr.rows[i]
		if r.kind == searchFile {
			next := m.disk(r.disk)
			if top, ok := strings.CutSuffix(filepath.ToSlash(r.disk), r.label); ok && next != r.disk {
				r.label = strings.TrimPrefix(filepath.ToSlash(next), top)
			}
			r.disk = next
		}
		r.path = m.names(r.path)
	}
	sr.collapsed = moveKeys(sr.collapsed, func(key string) string {
		section, path, _ := strings.Cut(key, "\x00")
		if section == "" || path == "" { // a section's own
			return key
		}
		return section + "\x00" + m.names(path)
	})
}

// moveComments keeps the user's comments on a file that moved with it.
func (s *State) moveComments(m *windowMove) {
	sessions := map[string]bool{}
	move := func(c *restore.Comment) {
		if next := m.names(c.Path); next != c.Path && !restore.IsBranchReview(c.Session) {
			c.Path = next
			sessions[c.Session] = true
		}
	}
	for i := range s.agents.comments {
		move(&s.agents.comments[i])
	}
	if s.commentBox.open {
		move(&s.commentBox.c)
	}
	for session := range sessions {
		s.commentsChanged(session)
	}
}

// moveTree renames what Files shows, until it is read again: what was open
// and selected stays so.
func (s *State) moveTree(m *windowMove) {
	var expanded []string
	for _, row := range s.tree.VisibleRows() {
		if row.Expanded {
			expanded = append(expanded, m.names(row.ID))
		}
	}
	s.emptyDirs = moveKeys(s.emptyDirs, m.names)
	s.active, s.seenCursor = m.names(s.active), m.names(s.seenCursor)
	from, inside := within(s.rootAbs(), m.from)
	if to, ok := within(s.rootAbs(), m.to); inside && ok {
		s.entries = remapEntries(s.entries, from, to)
	}
	for _, f := range s.folders {
		f.path = m.disk(f.path)
		f.entries = remapEntries(f.entries, m.from, m.to)
	}
	s.rebuildTree()
	slices.SortFunc(expanded, func(a, b string) int { return strings.Count(a, "/") - strings.Count(b, "/") })
	for _, path := range expanded {
		s.expand(path)
	}
}

// moveKeys is in under its keys' new names.
func moveKeys[M ~map[string]V, V any](in M, name func(string) string) M {
	if len(in) == 0 {
		return in
	}
	out := make(M, len(in))
	for _, key := range slices.Sorted(maps.Keys(in)) {
		out[name(key)] = in[key]
	}
	return out
}

func remapTreePath(path, from, to string) string {
	rest, ok := strings.CutPrefix(path, from)
	if from == "" || !ok || rest != "" && !os.IsPathSeparator(rest[0]) {
		return path
	}
	return to + rest
}

// remapTabPath is a tab's path, or what a page is about, by its new name.
func remapTabPath(tab string, remap func(string) string) string {
	for _, page := range []string{diffPrefix, historyPrefix, mergePrefix} {
		if key, ok := strings.CutPrefix(tab, page); ok {
			return page + movePageKey(key, remap)
		}
	}
	return remap(tab)
}

// movePageKey is a page's key, which has its file first: a diff's
// (diffKey), a history's (historyKey, localKey) or a merge's.
func movePageKey(key string, remap func(string) string) string {
	rest, local := strings.CutPrefix(key, "\x01")
	path, of, more := strings.Cut(rest, "\x00")
	out := remap(path)
	if more {
		out += "\x00" + moveRev(of, remap)
	}
	if local {
		out = "\x01" + out
	}
	return out
}

// filesUnder lists the files at path, a file or a folder, below it ("" for
// path itself), at most movedFiles. It runs off the loop.
func filesUnder(path string) []string {
	var out []string
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		switch {
		case len(out) == movedFiles:
			return filepath.SkipAll
		case err != nil:
			return nil //nolint:nilerr // what cannot be read is left to the tree watch
		case d.IsDir():
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
		default:
			out = append(out, strings.TrimPrefix(p, path))
		}
		return nil
	})
	return out
}
