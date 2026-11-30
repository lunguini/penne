package app

import (
	"bytes"
	"context"
	"image"
	_ "image/gif" // pictures a README may show
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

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
	idMarkdownBar     = "md.bar"
	idMarkdownToggle  = "md.toggle"
	markdownPrefix    = "md:" // the rendered nodes' IDs: markdown.LinkPrefix, HeadingPrefix
	actFollowLink     = "md.follow"
)

// markdownSyncLimit bounds parsing and fenced-code highlighting on the
// event loop. Only an explicit pre-frame snapshot bypasses it.
const markdownSyncLimit = 8 << 10

// mdDoc is a file's text, parsed, as of a version of it.
type mdDoc struct {
	version uint64
	doc     markdown.Doc
	pending bool
}

// mdImage is a picture a rendered file shows: loading, loaded (img),
// or failed (nil once done).
type mdImage struct {
	img  image.Image
	done bool
}

// markdownExts are a Markdown file's extensions, in lower case without the
// dot: the one rule for which files are Markdown. A tab can show them
// rendered (isMarkdown), and fileIcon gives them the Markdown icon.
var markdownExts = []string{"md", "markdown", "mdown", "mkd"}

// isMarkdown reports a path a tab can show rendered.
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

// previewable reports whether this pane has a Markdown file to render.
func (v paneView) previewable() bool {
	t := v.pane.shownTab()
	return t.terminal == nil && isMarkdown(t.path) && v.file.ready()
}

// rendered reports whether the pane shows its Markdown file rendered.
func (v paneView) rendered() bool {
	return v.pane.shownTab().rendered && v.previewable()
}

func (s *State) previewShown() bool { return s.paneView(s.pane).rendered() }

// canPreview reports whether the current tab is a Markdown file that can
// be shown rendered.
func (s *State) canPreview() bool {
	return s.paneView(s.pane).previewable()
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

// ShowRendered prepares a rendered preview before the snapshot's first frame.
func (s *State) ShowRendered() {
	if !s.canPreview() {
		return
	}
	s.activePane().shownTabRef().rendered = true
	s.syncMarkdown(flatte.Effects[State]{}, true)
}

// markdownDoc reads only the parse Handle prepared for f's current version.
func (s *State) markdownDoc(f *openFile) markdown.Doc {
	if f == nil || !f.ready() {
		return markdown.Doc{}
	}
	if d := s.mdDocs[f.path]; d != nil && !d.pending && d.version == f.doc.Version() {
		return d.doc
	}
	return markdown.Doc{}
}

func (s *State) markdownPending(f *openFile) bool {
	if f == nil || !f.ready() {
		return false
	}
	d := s.mdDocs[f.path]
	return d == nil || d.pending || d.version != f.doc.Version()
}

// syncMarkdown keeps every rendered tab's parse current and starts
// loading the pictures it shows. Large parses run off the loop; eager is
// only for the snapshot path, which has no event loop to receive a result.
func (s *State) syncMarkdown(fx flatte.Effects[State], eager bool) {
	keep := map[string]bool{}
	keepImages := map[string]bool{}
	for i := range s.panes {
		v := s.paneView(i)
		if !v.rendered() {
			continue
		}
		f := v.file.openFile
		keep[f.path] = true
		d := s.mdDocs[f.path]
		version := f.doc.Version()
		if d == nil || d.version != version || (eager && d.pending) {
			text := f.doc.Text().String()
			if eager || len(text) <= markdownSyncLimit {
				flatte.Cancel(fx, "markdown.parse:"+f.path)
				d = s.putMarkdownDoc(f.path, &mdDoc{version: version, doc: markdown.Parse(text)})
			} else {
				d = s.putMarkdownDoc(f.path, &mdDoc{version: version, pending: true})
				file, captured, name := f, text, f.path
				flatte.Latest(fx, "markdown.parse:"+name,
					func(ctx context.Context) (markdown.Doc, error) {
						if err := ctx.Err(); err != nil {
							return markdown.Doc{}, err
						}
						return markdown.Parse(captured), nil
					},
					func(s *State, parsed markdown.Doc, err error) {
						s.acceptMarkdownParse(file, version, parsed, err, fx)
					})
			}
		}
		if d == nil || d.pending {
			continue
		}
		eachMarkdownImage(d.doc, func(src string) {
			if key, _, ok := s.markdownImageKey(f.path, src); ok {
				keepImages[key] = true
			}
		})
		if eager {
			s.syncMarkdownImages(f.path, d.doc, fx, true)
		} else if s.line > 0 { // a window draws pictures; a terminal shows their descriptions
			s.syncMarkdownImages(f.path, d.doc, fx, false)
		}
	}
	for p := range s.mdDocs {
		if !keep[p] {
			flatte.Cancel(fx, "markdown.parse:"+p)
			delete(s.mdDocs, p)
		}
	}
	for key := range s.mdImages {
		if !keepImages[key] {
			delete(s.mdImages, key)
		}
	}
}

func (s *State) acceptMarkdownParse(f *openFile, version uint64, d markdown.Doc, err error, fx flatte.Effects[State]) {
	current := s.mdDocs[f.path]
	if err != nil || s.files[f.path] != f || f.doc.Version() != version || !s.showsMarkdown(f) {
		if current != nil && current.version == version {
			delete(s.mdDocs, f.path)
		}
		return
	}
	s.putMarkdownDoc(f.path, &mdDoc{version: version, doc: d})
	if s.line > 0 {
		s.syncMarkdownImages(f.path, d, fx, false)
	}
}

func (s *State) showsMarkdown(f *openFile) bool {
	for i := range s.panes {
		v := s.paneView(i)
		if v.rendered() && v.file.openFile == f {
			return true
		}
	}
	return false
}

func eachMarkdownImage(d markdown.Doc, visit func(string)) {
	var blocks func([]markdown.Block)
	blocks = func(bs []markdown.Block) {
		for _, b := range bs {
			if b.Kind == markdown.Image {
				visit(b.Src)
			}
			blocks(b.Blocks)
			for _, item := range b.Items {
				blocks(item.Blocks)
			}
		}
	}
	blocks(d.Blocks)
	for _, note := range d.Footnotes {
		blocks(note.Blocks)
	}
}

func (s *State) syncMarkdownImages(file string, d markdown.Doc, fx flatte.Effects[State], eager bool) {
	eachMarkdownImage(d, func(src string) {
		key, remote, ok := s.markdownImageKey(file, src)
		if !ok {
			return
		}
		if eager {
			if remote {
				return
			}
			img, _ := readImage(key)
			if s.mdImages == nil {
				s.mdImages = map[string]*mdImage{}
			}
			s.mdImages[key] = &mdImage{img: img, done: true}
			return
		}
		if s.mdImages[key] != nil {
			return
		}
		if s.mdImages == nil {
			s.mdImages = map[string]*mdImage{}
		}
		s.mdImages[key] = &mdImage{}
		imageKey, isRemote := key, remote
		flatte.Go(fx, "markdown.image", func(ctx context.Context) (image.Image, error) {
			if isRemote {
				return s.deps.fetchMarkdownImage(ctx, imageKey)
			}
			return readImage(imageKey)
		}, func(s *State, img image.Image, err error) {
			if m := s.mdImages[imageKey]; m != nil {
				m.img, m.done = img, true
				if err != nil {
					m.img = nil
				}
			}
		})
	})
}

// Image limits keep a rendered Markdown document from reading unbounded data.
const (
	maxImageBytes       = 32 << 20
	maxRemoteImageBytes = 16 << 20
	remoteImageTimeout  = 10 * time.Second
)

func readRemoteMarkdownImage(ctx context.Context, src string) (image.Image, error) {
	u, err := url.Parse(src)
	if err != nil || u.Host == "" || !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return nil, os.ErrInvalid
	}
	u.Scheme = strings.ToLower(u.Scheme)
	ctx, cancel := context.WithTimeout(ctx, remoteImageTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: remoteImageTimeout}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return decodeRemoteMarkdownImage(resp)
}

func decodeRemoteMarkdownImage(resp *http.Response) (image.Image, error) {
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices || resp.ContentLength > maxRemoteImageBytes {
		return nil, os.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRemoteImageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxRemoteImageBytes {
		return nil, os.ErrInvalid
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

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
	_, _, abs, ok := s.markdownFileReference(file, src)
	return abs, ok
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

func (s *State) markdownImageKey(file, src string) (key string, remote, ok bool) {
	if src == "" {
		return "", false, false
	}
	u, err := url.Parse(src)
	if err == nil && u.Scheme != "" {
		switch strings.ToLower(u.Scheme) {
		case "http", "https":
			if u.Host == "" {
				return "", false, false
			}
			u.Scheme = strings.ToLower(u.Scheme)
			u.Fragment, u.RawFragment = "", ""
			return u.String(), true, true
		default:
			return "", false, false
		}
	}
	abs, ok := s.markdownImagePath(file, src)
	return abs, false, ok
}

// markdownBody is the rendered view of v's file.
func (v paneView) markdownBody(g bool, p *theme.Palette) layout.Node {
	s, f := v.state, v.file
	t := v.pane.shownTab()
	pal := codePaletteOf(p)
	st := codeStyle{kinds: pal.kinds, tabs: f.doc.Tabs()}
	o := markdown.Options{
		Graphical: g, Palette: p, ID: v.id(markdownPrefix), LinePoints: s.line,
		OffsetX: func(line int) int {
			return t.mdAcross[line].at
		},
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
			key, _, ok := s.markdownImageKey(f.path, src)
			if m := s.mdImages[key]; ok && m != nil {
				return m.img
			}
			return nil
		},
	}
	o.MonoFont = fonts.Mono
	if mono := strings.TrimSpace(s.settings.cfg.Appearance.CodeFont); mono != "" {
		o.MonoFont = mono
	}
	var content layout.Node
	if s.markdownPending(f.openFile) {
		content = layout.Label{Text: "Preparing preview…", Style: layout.TextStyle{Role: layout.TextSubtle}}
	} else {
		content = markdown.Render(s.markdownDoc(f.openFile), o)
	}
	return s.scrolled(layout.Scroll{
		NodeBase: layout.NodeBase{ID: v.id(idMarkdownView), W: layout.Grow(1), H: layout.Grow(1)},
		Child: layout.Col{NodeBase: layout.NodeBase{ID: v.id(idMarkdownContent), W: layout.Grow(1)}, Children: []layout.Node{
			content,
		}},
	}, glide{at: v.markdownPlace(t.mdScroll.at)})
}

func (v paneView) markdownBar() layout.Node {
	return v.state.markdownBarAt(v)
}

func (s *State) markdownBarAt(v paneView) layout.ScrollBar {
	visible, total := s.glideLines(v.id(idMarkdownView), v.id(idMarkdownContent))
	return layout.ScrollBar{
		NodeBase: layout.NodeBase{ID: v.id(idMarkdownBar)},
		Offset:   int(math.Floor(v.pane.shownTab().mdScroll.at)),
		Visible:  max(int(math.Ceil(visible)), 1),
		Total:    max(int(math.Ceil(total)), 1),
	}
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
	return markdownViewID(base)
}

func markdownViewID(base string) bool {
	return base == idMarkdownView || base == idMarkdownContent || base == idMarkdownBar || strings.HasPrefix(base, markdownPrefix)
}

// overMarkdown reports a target in a rendered view, and which pane's.
func (s *State) overMarkdown(target string) (int, string, bool) {
	i, base, other := paneOf(target)
	if !other {
		i = s.pane
	}
	if !markdownViewID(base) {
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
		if m.Mod.Contains(flatte.ModShift) {
			if line, ok := s.markdownBlockAt(i, base, m); ok {
				s.scrollMarkdownBlock(i, line, m)
				return true
			}
		}
		s.glideBy(&t.mdScroll, m, prefix+idMarkdownView, prefix+idMarkdownContent)
		return true
	case flatte.MouseWheelLeft, flatte.MouseWheelRight:
		if line, ok := s.markdownBlockAt(i, base, m); ok {
			s.scrollMarkdownBlock(i, line, m)
		}
		return true
	case flatte.MouseLeft:
		if m.Action != flatte.MousePress {
			return true
		}
		if base == idMarkdownBar {
			s.focus.Select(int(PaneEditor))
			s.barDrag = true
			s.scrollToMarkdownBar(i, m)
			if i != s.pane {
				s.activatePane(i)
			}
			return true
		}
		if i != s.pane {
			s.activatePane(i)
		}
		s.focus.Select(int(PaneEditor))
		if group, link, ok := markdownLinkTarget(base); ok {
			s.followMarkdownLink(group, link, fx)
		}
		return true
	}
	return false
}

func markdownBlockLine(base string) (int, bool) {
	suffix := strings.TrimPrefix(base, markdownPrefix+markdown.BlockPrefix)
	if suffix == base || strings.Contains(suffix, ":") {
		return 0, false
	}
	line, err := strconv.Atoi(suffix)
	return line, err == nil
}

func (s *State) markdownBlockAt(i int, base string, m flatte.MouseEvent) (int, bool) {
	if line, ok := markdownBlockLine(base); ok {
		return line, true
	}
	v := s.paneView(i)
	prefix := v.id(markdownPrefix + markdown.BlockPrefix)
	x, y := float64(m.X), float64(m.Y)
	if m.HasPrecise {
		x, y = m.Point()
	}
	for id, r := range s.rects {
		if !strings.HasPrefix(id, prefix) || strings.Contains(strings.TrimPrefix(id, prefix), ":") {
			continue
		}
		if x < float64(r.X) || x >= float64(r.X+r.W) || y < float64(r.Y) || y >= float64(r.Y+r.H) {
			continue
		}
		line, err := strconv.Atoi(strings.TrimPrefix(id, prefix))
		if err == nil {
			return line, true
		}
	}
	return 0, false
}

func (s *State) scrollMarkdownBlock(i, line int, m flatte.MouseEvent) {
	v := s.paneView(i)
	blockID := v.id(markdownPrefix + markdown.BlockPrefix + strconv.Itoa(line))
	contentID := v.id(markdownPrefix + markdown.BlockContentPrefix + strconv.Itoa(line))
	view, content := s.rects[blockID], s.rects[contentID]
	if view.W <= 0 {
		return
	}
	t := s.panes[i].shownTabRef()
	if t.mdAcross == nil {
		t.mdAcross = map[int]mdBlockScroll{}
	}
	state := t.mdAcross[line]
	n := m.ScrollLines()
	switch m.Button {
	case flatte.MouseWheelLeft, flatte.MouseWheelRight:
		if !m.HasPrecise {
			n *= wheelCols
		}
	case flatte.MouseWheelUp, flatte.MouseWheelDown:
		if !m.HasPrecise {
			n *= lineCols
		}
	}
	state.wheel += n
	step := int(state.wheel)
	state.wheel -= float64(step)
	state.at = across(state.at, step, view.W, max(content.W, view.W))
	state.at = min(state.at, max(content.W-view.W, 0))
	t.mdAcross[line] = state
}

func (s *State) scrollToMarkdownBar(i int, m flatte.MouseEvent) {
	v := s.paneView(i)
	id := s.markdownLayoutID(v, idMarkdownBar)
	r, ok := s.rects[id]
	if (!ok || r.H <= 0) && m.TargetRect.H > 0 {
		r = m.TargetRect
	}
	if r.H <= 0 {
		return
	}
	viewID := s.markdownLayoutID(v, idMarkdownView)
	contentID := s.markdownLayoutID(v, idMarkdownContent)
	visible, total := s.glideLines(viewID, contentID)
	bar := layout.ScrollBar{
		Offset:  int(math.Floor(v.pane.shownTab().mdScroll.at)),
		Visible: max(int(math.Ceil(visible)), 1),
		Total:   max(int(math.Ceil(total)), 1),
	}
	if !m.HasPrecise {
		v.pane.shownTabRef().mdScroll.at = float64(bar.OffsetAt(m.Y-r.Y, r.H))
	} else {
		_, y := m.Point()
		at := (y-float64(r.Y))/float64(r.H)*total - visible/2
		v.pane.shownTabRef().mdScroll.at = min(max(at, 0), max(total-visible, 0))
	}
	v.pane.shownTabRef().mdScroll.at = s.clampGlide(v.pane.shownTabRef().mdScroll.at, viewID, contentID)
}

func (s *State) markdownLayoutID(v paneView, base string) string {
	id := v.id(base)
	if _, ok := s.rects[id]; ok {
		return id
	}
	if _, ok := s.pointRects[id]; ok {
		return id
	}
	other := paneID(v.index) + base
	if _, ok := s.rects[other]; ok {
		return other
	}
	if _, ok := s.pointRects[other]; ok {
		return other
	}
	return id
}

func markdownLinkTarget(base string) (group, link int, ok bool) {
	suffix := strings.TrimPrefix(base, markdownPrefix+markdown.LinkPrefix)
	if suffix == base {
		return 0, 0, false
	}
	groupText, linkText, found := strings.Cut(suffix, ":")
	if !found {
		return 0, 0, false
	}
	group, groupErr := strconv.Atoi(groupText)
	link, linkErr := strconv.Atoi(linkText)
	return group, link, groupErr == nil && linkErr == nil && group >= 0 && link >= 0
}

// followMarkdownLink opens the destination of the clicked run.
func (s *State) followMarkdownLink(group, link int, fx flatte.Effects[State]) {
	links := s.markdownLinkTargets(group)
	if link >= 0 && link < len(links) {
		s.followLink(links[link], fx)
	}
}

func (s *State) markdownLinkTargets(group int) []string {
	d := s.markdownDoc(s.currentFile().openFile)
	if group < 0 || group >= len(d.LinkTargets) {
		return nil
	}
	return d.LinkTargets[group]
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
	if n, _, ok := markdownLinkTarget(base); ok {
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
	view, _ := s.glideLines(idMarkdownView, idMarkdownContent)
	page := max(view-1, 1)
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

// putMarkdownDoc caches d as path's parse and returns it.
func (s *State) putMarkdownDoc(path string, d *mdDoc) *mdDoc {
	if s.mdDocs == nil {
		s.mdDocs = map[string]*mdDoc{}
	}
	s.mdDocs[path] = d
	return d
}
