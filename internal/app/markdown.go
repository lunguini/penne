package app

import (
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/livemd"
	"github.com/lunguini/penne/internal/markdown"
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
		s.scrollToHeading(dest[1:])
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
		if _, anchor, ok := strings.Cut(dest, "#"); ok && anchor != "" {
			if s.jumps == nil {
				s.jumps = map[string]place{}
			}
			s.jumps[target] = place{path: target, anchor: unescapeAnchor(anchor)} // its heading, once loaded
		}
		s.reveal(target)
		s.openTab(target, true, fx)
		if f, ok := s.files[target]; ok && f.ready() {
			s.jump(f)
		}
	}
}

// unescapeAnchor is a link's #anchor as written in the heading: "%20" a
// space.
func unescapeAnchor(anchor string) string {
	if a, err := url.PathUnescape(anchor); err == nil {
		return a
	}
	return anchor
}

// headingLine is the line of f's heading anchor (unescaped) names.
func headingLine(f *openFile, anchor string) (int, bool) {
	d := f.decoration()
	if d == nil { // not shown live: parsed for the look-up
		text := f.doc.Text().String()
		d = livemd.New(text, markdown.Parse(text))
	}
	return d.Heading(anchor)
}

// scrollToHeading puts the caret at the heading an "#anchor" link names.
func (s *State) scrollToHeading(anchor string) {
	f := s.currentFile()
	anchor = unescapeAnchor(anchor)
	if i, ok := headingLine(f.openFile, anchor); ok {
		f.doc.SetCursor(buffer.Pos{Line: i}, false)
		s.ensureVisible()
		return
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

// listMarker is a list item's marker as typed: its indent, a bullet or a
// number and its delimiter, the space after it, and a task's box.
var listMarker = regexp.MustCompile(`^([ \t]*)(?:([-*+])|(\d{1,9})([.)]))([ \t]+)(\[[ xX]\][ \t]+)?`)

// listEnter is Enter at col of a list item's line: after its marker, the
// next item's marker on the new line (a number counted on, a task's box
// unticked); on an item with nothing after its marker, the line emptied,
// ending the list (end true). ok is false before the marker, where Enter
// is a plain line break.
func listEnter(line string, col int) (next string, end, ok bool) {
	m := listMarker.FindStringSubmatch(line)
	if m == nil || col < len(m[0]) {
		return "", false, false
	}
	if strings.TrimSpace(line[len(m[0]):]) == "" {
		return "", true, true
	}
	bullet := m[2]
	if bullet == "" {
		n, _ := strconv.Atoi(m[3])
		bullet = strconv.Itoa(n+1) + m[4]
	}
	next = m[1] + bullet + m[5]
	if box := m[6]; box != "" {
		next += "[ ]" + box[3:]
	}
	return next, false, true
}

// newline is Enter at each selection of d, the current pane's: in a live
// Markdown list item it continues or ends the list (listEnter), elsewhere
// it breaks the line, indented like it. All of it is one undo step.
func (s *State) newline(d *editor.View) editor.Edit {
	v := s.paneView(s.pane)
	if !v.live() {
		return d.Newline()
	}
	s.parseSmall(v.file.openFile) // the item lines as typed so far
	sels, _ := d.Sels()
	own := make([]editor.Replacement, len(sels))
	list := false
	for k, sel := range sels {
		from, to := sel.Range()
		line := d.Line(from.Line)
		own[k] = editor.Replacement{From: from, To: to, Text: "\n" + editor.Indent(line, from.Col)}
		// An empty item that follows a paragraph line does not parse as
		// one (it cannot interrupt the paragraph), so only its marker
		// outside code tells it.
		l := v.line(from.Line)
		next, end, ok := listEnter(line, from.Col)
		switch {
		case !ok || l.Code || l.Plain || !end && !l.Bullet:
			continue
		case end && sel.Empty():
			own[k] = editor.Replacement{From: buffer.Pos{Line: from.Line}, To: buffer.Pos{Line: from.Line, Col: len(line)}}
		case !end:
			own[k].Text = "\n" + next
		}
		list = true
	}
	if !list {
		return d.Newline()
	}
	return d.ReplaceEach(own, nil)
}
