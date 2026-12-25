package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/term"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// A file is named by its path in the workspace or, outside it, by its
// absolute path. Files of other repositories open beside the workspace's:
// the tree, the terminals and the agents stay.

// readIn reads a file as named.
func readIn(root, path string) (workspace.File, error) {
	if filepath.IsAbs(path) {
		return workspace.ReadPath(path)
	}
	return workspace.ReadFile(root, path)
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
	case s.folderOf(path) != nil:
		return s.folderOf(path).name
	case filepath.IsAbs(path):
		return filepath.Base(filepath.Dir(path))
	}
	return ""
}

// trail is path's folder as the breadcrumb shows it: from its project's
// folder, when that is known.
func (s *State) trail(path string) string {
	dir := parentPath(path)
	if !filepath.IsAbs(path) {
		return dir
	}
	top, name := "", ""
	if f, ok := s.files[path]; ok && f.origin.Top != "" {
		top, name = f.origin.Top, s.originName(path)
	} else if f := s.folderOf(path); f != nil {
		top, name = f.path, f.name
	}
	if rest, ok := strings.CutPrefix(dir, top); ok && top != "" && (rest == "" || rest[0] == '/') {
		return name + rest
	}
	return s.tildePath(dir)
}

// place is a position in a file, counted from 1 (Line 0: none), or in a
// diff: path is then its tab (diffTab) and line the working side's.
type place struct {
	path      string
	line, col int
	end       int          // the column a selection from col runs to, on line (0: none)
	anchor    string       // a Markdown heading to go to instead, as a "#anchor" link names it
	utf16     bool         // col counts UTF-16 units, as a server does, not bytes
	onDisk    bool         // line is one of the file on disk, where a stale tab may have another (docLine)
	view      int          // the pane it was in (paneState.viewID), in the history (0: none)
	scroll    *placeScroll // how the view stood around it, in the history (nil: centred on it)

	// In a diff (diffplace.go): the other side's line there, whether that is
	// the one the place is on (a removed line), and the agent session the
	// diff reviews.
	old    int
	left   bool
	review string
}

// placeScroll is how the view stood around a place of the history: above is
// how many lines its top was over the place's (negative: under it), and the
// rest is viewPos's. It goes with the place as lines come and go above it.
type placeScroll struct {
	above int
	viewPos
}

// scrolledAt is pos as the scroll around line (from 1).
func scrolledAt(pos viewPos, line int) *placeScroll {
	return &placeScroll{above: line - 1 - pos.scroll, viewPos: pos}
}

// same reports p and q the same place, however far either is scrolled.
func (p place) same(q place) bool {
	p.scroll, q.scroll = nil, nil
	return p == q
}

// openAt shows p in a preview tab, at its position, as a jump: Go Back
// returns to where the caret was.
func (s *State) openAt(p place, fx flatte.Effects[State]) {
	if here := s.caretPlace(); here.path != "" && here.path == p.path && here.line == p.line && here.col == p.col {
		s.openPlace(p, fx) // already there
		return
	}
	s.navigationWatch.asked = true // followNavigation records where the caret was
	s.openPlace(p, fx)
}

// openPlace shows p in a preview tab, at its position. A file already
// open is checked against the disk at once: an agent may have changed it
// since.
func (s *State) openPlace(p place, fx flatte.Effects[State]) {
	if _, ok := diffOf(p.path); ok {
		s.openDiffPlace(p, fx)
		return
	}
	if isPage(p.path) {
		s.openListPlace(p, fx)
		return
	}
	if !filepath.IsAbs(p.path) {
		s.follow(p.path)
	}
	if s.jumps == nil {
		s.jumps = map[string]place{}
	}
	s.jumps[p.path] = p
	s.openTab(p.path, false, fx)
	if f, ok := s.files[p.path]; ok && f.ready() {
		s.jump(f)
		f.asked = p
		s.checkDisk([]*openFile{f}, fx)
	}
}

// jump goes to the position f was opened at, once.
func (s *State) jump(f *openFile) {
	p, ok := s.jumps[f.path]
	if !ok || !f.ready() {
		return
	}
	delete(s.jumps, f.path)
	if p.anchor != "" {
		i, ok := headingLine(f, p.anchor)
		if !ok {
			s.notice = "No heading #" + p.anchor
			return
		}
		p.line, p.col = i+1, 1
	}
	if p.line <= 0 {
		return
	}
	if p.onDisk {
		p.line = f.docLine(p.line-1) + 1
	}
	at := buffer.Pos{Line: min(p.line, f.doc.Lines()) - 1}
	if text := f.doc.Line(at.Line); p.col > 1 {
		at.Col = min(p.col-1, len(text))
		if p.utf16 {
			at.Col = lsp.ByteColumn(text, uint32(p.col-1))
		}
		for at.Col > 0 && at.Col < len(text) && text[at.Col]&0xC0 == 0x80 {
			at.Col-- // within a character
		}
	}
	if view := s.viewForFile(f); view != nil {
		view.Reveal(at.Line)
		view.SetCursor(at, false)
		if text := f.doc.Line(at.Line); p.end > p.col {
			view.SetCursor(buffer.Pos{Line: at.Line, Col: min(p.end-1, len(text))}, true) // a found match, selected
		}
	}
	if p.scroll != nil && s.showsFile(f) { // Go Back: as it was
		pos := p.scroll.viewPos
		pos.scroll = min(max(at.Line-p.scroll.above, 0), f.doc.Lines()-1)
		s.activePane().viewPos = pos
		s.clampScroll()
		s.followNavigation()
		return
	}
	if s.showsFile(f) {
		s.activePane().scroll, s.activePane().frac, s.activePane().col = s.paneView(s.pane).advance(at.Line, -(max(s.editorRows, 1)/2)), 0, 0
	}
	if v := s.paneView(s.pane); s.showsFile(f) && v.tall() { // centred by real heights
		v.centreTall(v.rowOf(at), max(s.editorRows, 1)/2)
	} else if s.showsFile(f) && s.softWrap() { // centred by rows
		r, _ := s.step(s.rowOf(at), -max(s.editorRows, 1)/2)
		s.setTop(r)
	}
	if s.showsFile(f) {
		s.clampScroll()
		s.followColumn()
	}
	s.followNavigation() // a jump that landed after its file loaded is one too
}

// linkAt is the text at at that is surely a link: an address, or a name with
// a folder, a line or an extension. A ⌘-press tries any word.
func linkAt(tm *terminal, at term.Pos) (term.Span, bool) {
	span, ok := tm.screen.LinkSpanAt(at)
	if !ok || tm.screen.URLAt(at) != "" {
		return span, ok
	}
	return span, slices.ContainsFunc(tm.screen.LinksAt(at), func(l term.Link) bool {
		ext := strings.TrimPrefix(filepath.Ext(l.Path), ".")
		return l.Line > 0 || strings.ContainsAny(l.Path, `/\`) || ext != "" && (ext[0] < '0' || ext[0] > '9')
	})
}

// terminalLinkMenu is what the menu over a terminal offers for the link
// under press.
func (s *State) terminalLinkMenu(tm *terminal, press flatte.MouseEvent) []flatte.MenuItem {
	r, ok := s.termRectOf(tm, idTermBody)
	if !ok || !r.Contains(press.X, press.Y) {
		return nil
	}
	x, y := s.termPointAt(press, r)
	at := tm.screen.At(tm.back, x, y)
	span, ok := linkAt(tm, at)
	if !ok {
		return nil
	}
	name := []rune(strings.Join(strings.Fields(tm.screen.SpanText(span)), ""))
	if n := len(name) - 48; n > 0 { // its end tells more
		name = append([]rune("…"), name[n:]...)
	}
	arg := strconv.Itoa(tm.id) + " " + strconv.Itoa(at.Line) + " " + strconv.Itoa(at.Col)
	return []flatte.MenuItem{action(actTermLink, arg, "Open "+string(name)), menuSep}
}

// openTerminalLink opens the link arg, of a terminalLinkMenu, names.
func (s *State) openTerminalLink(arg string, fx flatte.Effects[State]) {
	var id int
	var at term.Pos
	if _, err := fmt.Sscan(arg, &id, &at.Line, &at.Col); err != nil {
		return
	}
	for _, tm := range s.terms.list {
		if tm.id == id && tm.screen.HasLine(at) {
			s.openLink(tm, at, fx)
		}
	}
}

// openLink opens the file the terminal's text at at names: the one match,
// or the one chosen of several.
func (s *State) openLink(tm *terminal, at term.Pos, fx flatte.Effects[State]) {
	if u := tm.screen.URLAt(at); u != "" {
		s.openURL(u, fx) // a web address opens in the browser
		return
	}
	links := tm.screen.LinksAt(at)
	if len(links) == 0 {
		return
	}
	home, _ := s.deps.homeDir()
	look := linkSearch{root: s.rootAbs(), home: home, bases: []string{tm.restoreDir(), tm.dir}}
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
	for _, f := range s.folders {
		look.bases, look.repos = append(look.bases, f.path), append(look.repos, f.path)
	}
	look.bases, look.repos = append(look.bases, look.root), append(look.repos, look.root)
	s.openFound(look, links, fx)
}

// openFound opens the file a text's links name: the one match, or the one
// chosen of several.
func (s *State) openFound(look linkSearch, links []term.Link, fx flatte.Effects[State]) {
	root := s.root
	flatte.Latest(fx, "terminal.link",
		func(ctx context.Context) ([]place, error) { return look.find(ctx, links), ctx.Err() },
		func(s *State, found []place, err error) {
			switch {
			case err != nil || s.root != root:
			case len(found) == 0:
				s.notice = "No file found for " + links[0].Path
			case len(found) == 1:
				found[0].onDisk = true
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
	var candidates []quickCandidate
	q.places = map[string]place{}
	for _, p := range found {
		p.onDisk = true
		candidates = append(candidates, quickCandidate{path: p.path, label: p.path})
		q.places[p.path] = p
	}
	q.candidates = func() []quickCandidate { return candidates }
	result := rankQuickEntries(candidates, q.catalog, "", true)
	q.hits, q.entries, q.message, q.rankedQ, q.cursor, q.top = result.hits, result.entries, result.message, "", 0, 0
}

// linkSearch is where a name in a terminal's output is looked for: root
// is the workspace, bases the folders it may be relative to, repos the
// trees and files the paths it may be the end of; home is what ~ means
// ("" for nothing).
type linkSearch struct {
	root, home          string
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
			switch {
			case filepath.IsAbs(path):
				at = []string{path}
			case strings.HasPrefix(path, "~/"):
				if l.home != "" {
					at = []string{filepath.Join(l.home, path[2:])}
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
