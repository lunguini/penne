package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// A file is named by its path in the workspace or, outside it, by its
// absolute path. Files of other repositories open beside the workspace's:
// the tree, the terminals and the agents stay.

// readIn and writeIn are a file's as named.
func readIn(root, path string) (workspace.File, error) {
	if filepath.IsAbs(path) {
		return workspace.ReadPath(path)
	}
	return workspace.ReadFile(root, path)
}

func writeIn(root, path string, lines []string, crlf, final bool) error {
	if filepath.IsAbs(path) {
		return workspace.WritePath(path, lines, crlf, final)
	}
	return workspace.WriteFile(root, path, lines, crlf, final)
}

// nameIn is how the file at abs is named with the workspace at root: one
// name per file, however it was reached.
func nameIn(root, abs string) string {
	if rel, ok := within(root, abs); ok {
		return rel
	}
	abs = realPath(abs)
	if r, err := filepath.Abs(root); err == nil {
		if rel, ok := within(realPath(r), abs); ok {
			return rel
		}
	}
	return filepath.Clean(abs)
}

// originIn is the repository of a file that is not the workspace's own:
// one outside it, or in a repository or worktree inside it.
func originIn(ctx context.Context, root, path string) vcs.Origin {
	dir := filepath.Dir(path)
	if !filepath.IsAbs(path) {
		abs, err := filepath.Abs(root)
		if err != nil {
			return vcs.Origin{}
		}
		nested := ""
		for p := parentPath(path); p != "" && nested == ""; p = parentPath(p) {
			if _, err := os.Lstat(filepath.Join(abs, filepath.FromSlash(p), ".git")); err == nil {
				nested = filepath.Join(abs, filepath.FromSlash(p))
			}
		}
		if nested == "" {
			return vcs.Origin{}
		}
		dir = nested
	}
	o, err := vcs.OriginOf(ctx, dir)
	if err != nil {
		return vcs.Origin{}
	}
	return o
}

// maxBranch is how much of a worktree's branch a tab shows.
const maxBranch = 24

// originName says where path is from, for its tab: its repository (and a
// worktree's branch), or its folder outside one; "" for the workspace's.
func (s *State) originName(path string) string {
	var o vcs.Origin
	if f, ok := s.files[path]; ok {
		o = f.origin
	}
	if o == (vcs.Origin{}) {
		for _, dv := range s.diffs {
			if dv.path == path && dv.origin != (vcs.Origin{}) {
				o = dv.origin
			}
		}
	}
	switch {
	case o.Linked:
		branch := []rune(o.Branch)
		if len(branch) > maxBranch {
			branch = append(branch[:maxBranch-1], '…')
		}
		return o.Repo + " ⎇ " + string(branch)
	case o.Repo != "":
		return o.Repo
	case filepath.IsAbs(path):
		return filepath.Base(filepath.Dir(path))
	}
	return ""
}

// place is a position in a file, counted from 1 (Line 0: none).
type place struct {
	path      string
	line, col int
}

// openAt shows p in a preview tab, at its position. A file already open
// and unedited is read again: an agent may have changed it since.
func (s *State) openAt(p place, fx flatte.Effects[State]) {
	if !filepath.IsAbs(p.path) {
		s.reveal(p.path)
	}
	if s.jumps == nil {
		s.jumps = map[string]place{}
	}
	s.jumps[p.path] = p
	s.openTab(p.path, false, fx)
	if f, ok := s.files[p.path]; ok && f.ready() {
		s.reread(p, fx)
		s.jump(f)
	}
}

// jump goes to the position f was opened at, once.
func (s *State) jump(f *openFile) {
	p, ok := s.jumps[f.path]
	if !ok || !f.ready() {
		return
	}
	delete(s.jumps, f.path)
	if p.line <= 0 {
		return
	}
	at := buffer.Pos{Line: min(p.line, f.doc.Lines()) - 1}
	if text := f.doc.Line(at.Line); p.col > 1 {
		at.Col = min(p.col-1, len(text))
		for at.Col > 0 && at.Col < len(text) && text[at.Col]&0xC0 == 0x80 {
			at.Col-- // within a character
		}
	}
	f.doc.SetCursor(at, false)
	f.scroll, f.frac = max(at.Line-max(s.editorRows, 1)/2, 0), 0
	if s.file == f {
		s.clampScroll()
	}
}

// reread replaces p's unedited buffer when the file on disk differs.
func (s *State) reread(p place, fx flatte.Effects[State]) {
	f := s.files[p.path]
	if f == nil || !f.ready() || f.doc.Dirty() || f.saving {
		return
	}
	root, path, text, version := s.root, p.path, f.doc.Text(), f.doc.Version()
	type result struct {
		l       loaded
		changed bool
	}
	flatte.Latest(fx, "file.reread:"+path,
		func(ctx context.Context) (result, error) {
			l, err := loadFile(ctx, root, path)
			if err != nil {
				return result{}, err
			}
			return result{l, !slices.Equal(l.file.Lines, text.LinesRange(nil, 0, text.Lines()))}, nil
		},
		func(s *State, r result, err error) {
			if err != nil || !r.changed || s.root != root || s.files[path] != f || f.doc.Version() != version {
				return
			}
			g := r.l.openFile(path, nil)
			sels, primary := f.doc.Sels()
			g.doc.SetSels(sels, primary)
			g.scroll, g.frac = f.scroll, f.frac
			s.files[path] = g
			if s.file == f {
				s.file = g
				s.clampScroll()
			}
			s.jumps[path] = p
			s.jump(g)
			s.colorize(g, fx)
		})
}

// openLink opens the file the terminal's text at m names: the one match,
// or the one chosen of several.
func (s *State) openLink(tm *terminal, m flatte.MouseEvent, fx flatte.Effects[State]) {
	x, y := s.termCell(m)
	links := tm.screen.LinksAt(tm.screen.At(tm.back, x, y))
	if len(links) == 0 {
		return
	}
	look := linkSearch{root: s.rootAbs(), bases: []string{tm.place(), tm.dir}}
	for _, sess := range s.agents.sessions.Ordered() { // ended ones too: their output is still there
		if sess.Terminal != strconv.Itoa(tm.id) {
			continue
		}
		look.bases = append(look.bases, sess.Cwd)
		for _, p := range sess.Places {
			look.bases, look.repos = append(look.bases, p.Top), append(look.repos, p.Top)
		}
		look.files = append(look.files, sess.Files...)
	}
	look.bases, look.repos = append(look.bases, look.root), append(look.repos, look.root)
	root := s.root
	flatte.Latest(fx, "terminal.link",
		func(ctx context.Context) ([]place, error) { return look.find(ctx, links), ctx.Err() },
		func(s *State, found []place, err error) {
			switch {
			case err != nil || s.root != root:
			case len(found) == 0:
				s.notice = "No file found for " + links[0].Path
			case len(found) == 1:
				s.openAt(found[0], fx)
			default:
				s.choosePlace(found)
			}
		})
}

// choosePlace shows the finder over the places a name may mean.
func (s *State) choosePlace(found []place) {
	s.openQuick()
	q := &s.quick
	q.paths, q.places = nil, map[string]place{}
	for _, p := range found {
		q.paths = append(q.paths, p.path)
		q.places[p.path] = p
	}
	q.ignored = make([]bool, len(q.paths))
	q.hits, q.rankedQ, q.cursor, q.top = rankQuick(q.paths, q.ignored, ""), "", 0, 0
}

// linkSearch is where a name in a terminal's output is looked for: root
// is the workspace, bases the folders it may be relative to, repos the
// trees and files the paths it may be the end of.
type linkSearch struct {
	root                string
	bases, repos, files []string
}

// maxPlaces is how many matches are offered.
const maxPlaces = 50

// find is the files links name: those of the first that names any, as
// given before as the end of a longer path.
func (l linkSearch) find(ctx context.Context, links []term.Link) []place {
	for _, shorten := range []bool{false, true} {
		for _, k := range links {
			path := filepath.FromSlash(k.Path)
			if shorten { // a diff's a/ and b/
				rest, ok := strings.CutPrefix(k.Path, "a/")
				if !ok {
					rest, ok = strings.CutPrefix(k.Path, "b/")
				}
				if !ok {
					continue
				}
				path = filepath.FromSlash(rest)
			}
			var at []string
			switch home, err := filepathHome(); {
			case filepath.IsAbs(path):
				at = []string{path}
			case strings.HasPrefix(path, "~/"):
				if err == nil {
					at = []string{filepath.Join(home, path[2:])}
				}
			default:
				for _, b := range l.bases {
					if filepath.IsAbs(b) {
						at = append(at, filepath.Join(b, path))
					}
				}
			}
			if found := l.places(at, k); len(found) > 0 {
				return found
			}
		}
	}
	for _, k := range links {
		p := filepath.ToSlash(filepath.Clean(filepath.FromSlash(k.Path)))
		if !filepath.IsLocal(filepath.FromSlash(p)) || !strings.ContainsAny(p, "./") || ctx.Err() != nil {
			continue
		}
		var at []string
		for _, f := range l.files {
			if strings.HasSuffix(filepath.ToSlash(f), "/"+p) {
				at = append(at, f)
			}
		}
		seen := map[string]bool{}
		for _, r := range l.repos {
			if !seen[r] {
				seen[r] = true
				at = append(at, vcs.Find(ctx, r, p)...)
			}
		}
		if found := l.places(at, k); len(found) > 0 {
			return found
		}
	}
	return nil
}

// places are the files among paths, each once, at k's position.
func (l linkSearch) places(paths []string, k term.Link) []place {
	var out []place
	seen := map[string]bool{}
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() || seen[realPath(p)] || len(out) == maxPlaces {
			continue
		}
		seen[realPath(p)] = true
		out = append(out, place{path: nameIn(l.root, p), line: k.Line, col: k.Col})
	}
	return out
}
