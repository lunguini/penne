package app

import (
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
)

// Markdown links of a live tab (internal/app/live.go): following one, and
// resolving a local file it names.

// markdownExts are a Markdown file's extensions, in lower case without the
// dot: the one rule for which files are Markdown. A tab shows them live
// (isMarkdown), and fileIcon gives them the Markdown icon.
var markdownExts = []string{"md", "markdown", "mdown", "mkd"}

// isMarkdown reports a path a tab can show live.
func isMarkdown(p string) bool {
	if isPage(p) {
		return false
	}
	ext := strings.ToLower(path.Ext(p))
	return ext != "" && slices.Contains(markdownExts, ext[1:])
}

// shownTabRef is the pane's shown tab, to change in place (nil: none).
func (p *paneState) shownTabRef() *paneTab {
	if p == nil || p.shown < 0 || p.shown >= len(p.tabs) {
		return nil
	}
	return &p.tabs[p.shown]
}

// linkItems is the context menu's items for the link under p, when there
// is one: open it, copy it.
func (s *State) linkItems(v paneView, p buffer.Pos) []flatte.MenuItem {
	dest, ok := v.linkAt(p)
	if !ok {
		return nil
	}
	return []flatte.MenuItem{action(actFollowLink, dest, "Open "+dest), action(actCopy, dest, "Copy "+dest), menuSep}
}

// followLink opens dest, as the current Markdown file names it: a web
// address in the browser, "#anchor" at its heading, a file in the
// workspace in a tab.
func (s *State) followLink(dest string, fx flatte.Effects[State]) {
	f := s.currentFile()
	switch {
	case strings.HasPrefix(dest, "#"):
		s.scrollToHeading(strings.TrimPrefix(dest, "#"))
	case strings.HasPrefix(dest, "http://"), strings.HasPrefix(dest, "https://"), strings.HasPrefix(dest, "mailto:"):
		s.openURL(dest, fx)
	case strings.Contains(dest, "://"):
		s.notice = "Cannot open " + dest
	default:
		file, target, abs, ok := s.markdownFileReference(f.path, dest)
		if !ok {
			return
		}
		if fi, err := os.Stat(abs); err != nil || fi.IsDir() {
			s.notice = "No file " + file
			return
		}
		s.reveal(target)
		s.openTab(target, true, fx)
	}
}

// scrollToHeading puts the caret at the heading an "#anchor" link names.
func (s *State) scrollToHeading(anchor string) {
	v := s.paneView(s.pane)
	d := v.file.decoration()
	if d == nil {
		s.notice = "No heading #" + anchor
		return
	}
	for i := range d.Lines {
		if d.Lines[i].Anchor == anchor {
			v.file.doc.SetCursor(buffer.Pos{Line: i}, false)
			s.ensureVisible()
			return
		}
	}
	s.notice = "No heading #" + anchor
}

// markdownFileReference resolves a local link or image reference once. It
// returns the decoded name, the tab path, and the path to read from disk.
func (s *State) markdownFileReference(file, ref string) (name, target, abs string, ok bool) {
	name, _, _ = strings.Cut(ref, "#")
	if unescaped, err := url.PathUnescape(name); err == nil {
		name = unescaped
	}
	if name == "" {
		return "", "", "", false
	}
	if filepath.IsAbs(name) {
		abs = filepath.Clean(name)
		return name, s.markdownTabPath(abs), abs, true
	}
	target = path.Clean(path.Join(path.Dir(file), filepath.ToSlash(name)))
	abs = filepath.Join(filepath.Dir(s.copyPath(file)), filepath.FromSlash(name))
	if filepath.IsAbs(file) || strings.HasPrefix(target, "../") {
		target = s.markdownTabPath(abs)
	}
	return name, target, abs, true
}

func (s *State) markdownTabPath(abs string) string {
	if rel, ok := within(s.root, abs); ok {
		return rel
	}
	return abs
}
