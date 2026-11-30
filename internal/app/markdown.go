package app

import (
	"context"
	"image"
	_ "image/gif" // pictures a README may show
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/fonts"
	"github.com/lunguini/penne/internal/markdown"
	"github.com/lunguini/penne/internal/syntax"
)

// A Markdown file's tab shows its source or, rendered, what it reads as:
// paneTab.rendered, toggled by mMarkdownPreview or the tab strip's button.
// The rendered view is read-only; it follows the text as it changes.
const (
	idMarkdownView    = "md.view"
	idMarkdownContent = "md.content"
	idMarkdownToggle  = "md.toggle"
	markdownPrefix    = "md:" // the rendered nodes' IDs: markdown.LinkPrefix, HeadingPrefix
	actFollowLink     = "md.follow"
)

// mdDoc is a file's text, parsed, as of a version of it.
type mdDoc struct {
	version uint64
	doc     markdown.Doc
}

// mdImage is a local picture a rendered file shows: loading, loaded (img),
// or failed (nil once done).
type mdImage struct {
	img  image.Image
	done bool
}

// isMarkdown reports a path a tab can show rendered.
func isMarkdown(p string) bool {
	if isPage(p) {
		return false
	}
	switch strings.ToLower(path.Ext(p)) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return true
	}
	return false
}

// shownTabRef is the pane's shown tab, to change in place (nil: none).
func (p *paneState) shownTabRef() *paneTab {
	if p == nil || p.shown < 0 || p.shown >= len(p.tabs) {
		return nil
	}
	return &p.tabs[p.shown]
}

// rendered reports whether the pane shows its Markdown file rendered.
func (v paneView) rendered() bool {
	t := v.pane.shownTab()
	return t.rendered && t.terminal == nil && isMarkdown(t.path) && v.file.ready()
}

func (s *State) previewShown() bool { return s.paneView(s.pane).rendered() }

// canPreview reports whether the current tab is a Markdown file that can
// be shown rendered.
func (s *State) canPreview() bool {
	t := s.activePane().shownTab()
	return t.terminal == nil && isMarkdown(t.path) && s.currentFile().ready()
}

// toggleMarkdownPreview turns the current tab between source and
// rendered.
func (s *State) toggleMarkdownPreview() {
	if !s.canPreview() {
		return
	}
	t := s.activePane().shownTabRef()
	t.rendered = !t.rendered
	s.focus.Select(int(PaneEditor))
}

// markdownItem is Markdown Preview, ticked while the tab is rendered.
func (s *State) markdownItem() flatte.MenuItem {
	item := s.commandItem(mMarkdownPreview)
	item.Checked = s.previewShown()
	item.Disabled = !s.canPreview()
	return item
}

// ShowRendered shows the open Markdown file rendered, its pictures read
// now (a snapshot draws one frame, before any would load).
func (s *State) ShowRendered() {
	if !s.canPreview() {
		return
	}
	s.activePane().shownTabRef().rendered = true
	f := s.currentFile().openFile
	d := markdown.Parse(f.doc.Text().String())
	s.mdDocs = map[string]*mdDoc{f.path: {version: f.doc.Version(), doc: d}}
	s.readMarkdownImages(f.path, d.Blocks)
}

func (s *State) readMarkdownImages(file string, bs []markdown.Block) {
	for _, b := range bs {
		if abs, ok := s.markdownImagePath(file, b.Src); b.Kind == markdown.Image && ok {
			img, _ := readImage(abs)
			if s.mdImages == nil {
				s.mdImages = map[string]*mdImage{}
			}
			s.mdImages[abs] = &mdImage{img: img, done: true}
		}
		s.readMarkdownImages(file, b.Blocks)
		for _, it := range b.Items {
			s.readMarkdownImages(file, it.Blocks)
		}
	}
}

// markdownDoc is f's text parsed: the one kept for its version, else
// parsed now (a frame drawn before the loop has kept one).
func (s *State) markdownDoc(f *openFile) markdown.Doc {
	if d := s.mdDocs[f.path]; d != nil && d.version == f.doc.Version() {
		return d.doc
	}
	return markdown.Parse(f.doc.Text().String())
}

// syncMarkdown keeps every rendered tab's parse current and starts
// loading the local pictures it shows (Handle runs it after each event,
// so View only reads).
func (s *State) syncMarkdown(fx flatte.Effects[State]) {
	keep := map[string]bool{}
	for i := range s.panes {
		v := s.paneView(i)
		if !v.rendered() {
			continue
		}
		f := v.file.openFile
		keep[f.path] = true
		d := s.mdDocs[f.path]
		if d == nil || d.version != f.doc.Version() {
			if s.mdDocs == nil {
				s.mdDocs = map[string]*mdDoc{}
			}
			d = &mdDoc{version: f.doc.Version(), doc: markdown.Parse(f.doc.Text().String())}
			s.mdDocs[f.path] = d
		}
		if s.line > 0 { // a terminal shows pictures as their descriptions
			s.loadMarkdownImages(f.path, d.doc.Blocks, fx)
		}
	}
	for p := range s.mdDocs {
		if !keep[p] {
			delete(s.mdDocs, p)
		}
	}
}

func (s *State) loadMarkdownImages(file string, bs []markdown.Block, fx flatte.Effects[State]) {
	for _, b := range bs {
		switch b.Kind {
		case markdown.Image:
			abs, ok := s.markdownImagePath(file, b.Src)
			if !ok || s.mdImages[abs] != nil {
				continue
			}
			if s.mdImages == nil {
				s.mdImages = map[string]*mdImage{}
			}
			s.mdImages[abs] = &mdImage{}
			flatte.Go(fx, "markdown.image", func(context.Context) (image.Image, error) { return readImage(abs) },
				func(s *State, img image.Image, err error) {
					if m := s.mdImages[abs]; m != nil {
						m.img, m.done = img, true
						if err != nil {
							m.img = nil
						}
					}
				})
		case markdown.Quote:
			s.loadMarkdownImages(file, b.Blocks, fx)
		case markdown.List:
			for _, it := range b.Items {
				s.loadMarkdownImages(file, it.Blocks, fx)
			}
		}
	}
}

// maxImageBytes bounds a picture a preview reads.
const maxImageBytes = 32 << 20

func readImage(abs string) (image.Image, error) {
	fi, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if fi.Size() > maxImageBytes {
		return nil, os.ErrInvalid
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}

// markdownImagePath is where src, as file names it, is on disk; ok is
// false for a web address.
func (s *State) markdownImagePath(file, src string) (string, bool) {
	if src == "" || strings.Contains(src, "://") || strings.HasPrefix(src, "data:") {
		return "", false
	}
	if u, err := url.PathUnescape(src); err == nil {
		src = u
	}
	src, _, _ = strings.Cut(src, "#")
	if filepath.IsAbs(src) {
		return filepath.Clean(src), true
	}
	return filepath.Join(filepath.Dir(s.copyPath(file)), filepath.FromSlash(src)), true
}

// markdownBody is the rendered view of v's file.
func (v paneView) markdownBody(g bool, p *theme.Palette) layout.Node {
	s, f := v.state, v.file
	t := v.pane.shownTab()
	pal := codePaletteOf(p)
	st := codeStyle{kinds: pal.kinds, tabs: f.doc.Tabs()}
	o := markdown.Options{
		Graphical: g, Palette: p, ID: v.id(markdownPrefix),
		WidthPoints: s.pointRects[v.id(idMarkdownView)].W,
		Code: func(lines []string, spans [][]syntax.Span) string {
			out := make([]string, len(lines))
			for i, l := range lines {
				var sp []syntax.Span
				if i < len(spans) {
					sp = spans[i]
				}
				out[i] = renderLine(l, sp, lineSel{}, st)
			}
			return strings.Join(out, "\n")
		},
		Image: func(src string) image.Image {
			abs, ok := s.markdownImagePath(f.path, src)
			if m := s.mdImages[abs]; ok && m != nil {
				return m.img
			}
			return nil
		},
	}
	o.MonoFont = fonts.Mono
	if mono := strings.TrimSpace(s.settings.cfg.Appearance.CodeFont); mono != "" {
		o.MonoFont = mono
	}
	return s.scrolled(layout.Scroll{
		NodeBase: layout.NodeBase{ID: v.id(idMarkdownView), W: layout.Grow(1), H: layout.Grow(1)},
		Child: layout.Col{NodeBase: layout.NodeBase{ID: v.id(idMarkdownContent), W: layout.Grow(1)}, Children: []layout.Node{
			markdown.Render(s.markdownDoc(f.openFile), o),
		}},
	}, glide{at: v.markdownPlace(t.mdScroll.at)})
}

// markdownPlace is at within v's rendered text as last laid out; before
// it has been, at itself.
func (v paneView) markdownPlace(at float64) float64 {
	if _, ok := v.state.rects[v.id(idMarkdownView)]; !ok {
		return at
	}
	return v.state.clampGlide(at, v.id(idMarkdownView), v.id(idMarkdownContent))
}

// clampMarkdownScroll keeps each rendered view's place within its text as
// last laid out (a text that shrank leaves no place past its end).
func (s *State) clampMarkdownScroll() {
	for i := range s.panes {
		v := s.paneView(i)
		if !v.rendered() {
			continue
		}
		t := s.panes[i].shownTabRef()
		t.mdScroll.at = v.markdownPlace(t.mdScroll.at)
	}
}

// markdownToggle is the tab strip's button between source and rendered.
func (v paneView) markdownToggle() layout.Node {
	a := kit.Action{ID: v.id(idMarkdownToggle), Icon: layout.IconNone, Glyph: "M↓", Tooltip: "Show Preview  " + v.state.chord(mMarkdownPreview)}
	if v.rendered() {
		a.Color, a.Tooltip = layout.ColorAccent, "Show Source  "+v.state.chord(mMarkdownPreview)
	}
	return a.Layout()
}

// markdownID reports an ID in a rendered view, any pane's.
func markdownID(id string) bool {
	_, base, _ := paneOf(id)
	return base == idMarkdownView || base == idMarkdownContent || strings.HasPrefix(base, markdownPrefix)
}

// overMarkdown reports a target in a rendered view, and which pane's.
func (s *State) overMarkdown(target string) (int, string, bool) {
	i, base, other := paneOf(target)
	if !other {
		i = s.pane
	}
	if base != idMarkdownView && base != idMarkdownContent && !strings.HasPrefix(base, markdownPrefix) {
		return 0, "", false
	}
	if i < 0 || i >= len(s.panes) || !s.paneView(i).rendered() {
		return 0, "", false
	}
	return i, base, true
}

// mouseMarkdown scrolls a rendered view and follows its links.
func (s *State) mouseMarkdown(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Target == idMarkdownToggle && m.Button == flatte.MouseLeft && m.Action == flatte.MousePress {
		s.toggleMarkdownPreview()
		return true
	}
	i, base, ok := s.overMarkdown(m.Target)
	if !ok {
		return false
	}
	t := s.panes[i].shownTabRef()
	prefix := ""
	if i != s.pane {
		prefix = paneID(i)
	}
	switch m.Button {
	case flatte.MouseWheelUp, flatte.MouseWheelDown:
		s.glideBy(&t.mdScroll, m, prefix+idMarkdownView, prefix+idMarkdownContent)
		return true
	case flatte.MouseLeft:
		if m.Action != flatte.MousePress {
			return true
		}
		if i != s.pane {
			s.activatePane(i)
		}
		s.focus.Select(int(PaneEditor))
		if n, ok := rowOf(base, markdownPrefix+markdown.LinkPrefix); ok {
			s.followMarkdownLinks(n, fx)
		}
		return true
	}
	return false
}

// followMarkdownLinks opens a clicked text's link; a text with several
// lists them in its context menu instead.
func (s *State) followMarkdownLinks(n int, fx flatte.Effects[State]) {
	links := s.markdownLinks(n)
	switch len(links) {
	case 0:
	case 1:
		s.followLink(links[0], fx)
	default:
		s.notice = "Right-click for this text's " + strconv.Itoa(len(links)) + " links"
	}
}

func (s *State) markdownLinks(n int) []string {
	d := s.markdownDoc(s.currentFile().openFile)
	if n < 0 || n >= len(d.Links) {
		return nil
	}
	return d.Links[n]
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
		file, _, _ := strings.Cut(dest, "#")
		if u, err := url.PathUnescape(file); err == nil {
			file = u
		}
		target := path.Clean(path.Join(path.Dir(f.path), file))
		if filepath.IsAbs(f.path) || strings.HasPrefix(target, "../") {
			target = filepath.Join(filepath.Dir(s.copyPath(f.path)), filepath.FromSlash(file))
		}
		if fi, err := os.Stat(s.copyPath(target)); err != nil || fi.IsDir() {
			s.notice = "No file " + file
			return
		}
		s.reveal(target)
		s.openTab(target, true, fx)
	}
}

// scrollToHeading brings the heading anchor names to the view's top.
func (s *State) scrollToHeading(anchor string) {
	t := s.activePane().shownTabRef()
	h, ok := s.rects[markdownPrefix+markdown.HeadingPrefix+anchor]
	content, okC := s.rects[idMarkdownContent]
	if !ok || !okC || t == nil {
		s.notice = "No heading #" + anchor
		return
	}
	at := float64(h.Y - content.Y)
	if ph, ok := s.pointRects[markdownPrefix+markdown.HeadingPrefix+anchor]; ok && s.line > 0 {
		at = (ph.Y - s.pointRects[idMarkdownContent].Y) / s.line
	}
	t.mdScroll.at = s.clampGlide(at, idMarkdownView, idMarkdownContent)
}

// markdownMenu is the context menu of a rendered text: its links, then
// what switches back to the source.
func (s *State) markdownMenu(base string) []flatte.MenuItem {
	var items []flatte.MenuItem
	if n, ok := rowOf(base, markdownPrefix+markdown.LinkPrefix); ok {
		for _, l := range s.markdownLinks(n) {
			items = append(items, action(actFollowLink, l, "Open "+l))
		}
		for _, l := range s.markdownLinks(n) {
			items = append(items, action(actCopy, l, "Copy "+l))
		}
		items = append(items, menuSep)
	}
	return append(items, s.markdownItem())
}

// previewKey scrolls a rendered view by keys; it takes every key but the
// menu's chords, so nothing types into a text not shown.
func (s *State) previewKey(k flatte.KeyEvent) bool {
	t := s.activePane().shownTabRef()
	page := max(float64(s.rects[idMarkdownView].H-1), 1)
	if v, ok := s.pointRects[idMarkdownView]; ok && s.line > 0 {
		page = max(v.H/s.line-1, 1)
	}
	at := t.mdScroll.at
	switch {
	case k.Key == flatte.KeyUp && primary(k), k.Key == flatte.KeyHome:
		at = 0
	case k.Key == flatte.KeyDown && primary(k), k.Key == flatte.KeyEnd:
		at = 1 << 30
	case k.Key == flatte.KeyUp:
		at--
	case k.Key == flatte.KeyDown:
		at++
	case k.Key == flatte.KeyPageUp, k.Key == flatte.KeyCharacter && k.Rune == ' ' && k.Mod.Contains(flatte.ModShift):
		at -= page
	case k.Key == flatte.KeyPageDown, k.Key == flatte.KeyCharacter && k.Rune == ' ':
		at += page
	case k.Key == flatte.KeyCharacter && primary(k):
		return false
	}
	t.mdScroll.at = s.clampGlide(at, idMarkdownView, idMarkdownContent)
	return true
}
