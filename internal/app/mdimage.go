package app

import (
	"bytes"
	"context"
	"image"
	_ "image/gif" // pictures a Markdown file may show
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/livemd"
	"github.com/lunguini/penne/internal/markdown"
)

// The pictures a live Markdown tab shows under their lines in a window:
// loaded once per path or address, off the loop, within the byte and time
// limits below (the rules the rendered preview had).

// mdImage is a picture a rendered file shows: loading, loaded (img),
// or failed (nil once done).
type mdImage struct {
	shownPicture
	done bool
}

// shownPicture is a picture as a window draws it, prepared once
// (markdown.PreparePicture): density is its pixels a point.
type shownPicture struct {
	img     image.Image
	density float64
}

// showPicture prepares img, at density pixels a point, to be drawn every
// frame (off the loop: a big photo takes a while).
func showPicture(img image.Image, density float64) shownPicture {
	img, density = markdown.PreparePicture(img, density)
	return shownPicture{img, density}
}

// ok reports whether p has a picture to draw.
func (p shownPicture) ok() bool {
	return p.img != nil && p.img.Bounds().Dx() > 0 && p.img.Bounds().Dy() > 0
}

// syncMarkdownImages starts loading the pictures pics, each once: off
// the loop, or at once from disk when eager (the snapshot, which has no
// loop; it shows no remote pictures).
func (s *State) syncMarkdownImages(pics []pictureKey, fx flatte.Effects[State], eager bool) {
	for _, p := range pics {
		key, remote := p.key, p.remote
		if eager {
			if remote {
				continue
			}
			img, _ := readImage(key)
			if s.mdImages == nil {
				s.mdImages = map[string]*mdImage{}
			}
			s.mdImages[key] = &mdImage{shownPicture: showPicture(img, 1), done: true}
			s.drawn++
			continue
		}
		if s.mdImages[key] != nil {
			continue
		}
		if s.mdImages == nil {
			s.mdImages = map[string]*mdImage{}
		}
		s.mdImages[key] = &mdImage{}
		imageKey, isRemote := key, remote
		fetch := s.deps.fetchMarkdownImage
		flatte.Go(fx, "markdown.image", func(ctx context.Context) (shownPicture, error) {
			var img image.Image
			var err error
			if isRemote {
				img, err = fetch(ctx, imageKey)
			} else {
				img, err = readImage(imageKey)
			}
			if err != nil {
				return shownPicture{}, err
			}
			return showPicture(img, 1), nil
		}, func(s *State, p shownPicture, err error) {
			if m := s.mdImages[imageKey]; m != nil {
				s.drawn++
				m.shownPicture, m.done = p, true
				if err != nil {
					m.shownPicture = shownPicture{}
				}
			}
		})
	}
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

// pictureCaption is what a line that is only a picture shows off the
// caret's line: its description (in a window, the picture follows it).
func pictureCaption(l livemd.Line) string {
	alt := l.Alt
	if alt == "" {
		alt = l.Src
	}
	return pictureMark + alt
}

// picture is the loaded picture line i of v's live file shows under it in
// a window; nil for a line that names none, while it loads, and after a
// failure (its caption stays).
func (v paneView) picture(i int) (shownPicture, bool) {
	l := v.line(i)
	if l.Src == "" || !v.live() {
		return shownPicture{}, false
	}
	key, _, ok := v.state.markdownImageKey(v.file.path, l.Src)
	if m := v.state.mdImages[key]; ok && m != nil && m.ok() {
		return m.shownPicture, true
	}
	return shownPicture{}, false
}

// pictures is the pictures under the rows in view, by row (layout.Text's
// Below): each under its line's last row.
func (v paneView) pictures() map[int]layout.Node {
	if !v.live() || v.state.line <= 0 {
		return nil
	}
	var out map[int]layout.Node
	rows := v.rowLines()
	for k, line := range rows {
		if k+1 < len(rows) && rows[k+1] == line {
			continue // the picture goes under the line's last row
		}
		if p, ok := v.picture(line); ok {
			if out == nil {
				out = map[int]layout.Node{}
			}
			out[k] = markdown.Picture(p.img, v.line(line).Alt, p.density)
		} else if m := v.diagram(line); m != nil {
			if out == nil {
				out = map[int]layout.Node{}
			}
			out[k] = v.diagramNode(line, m)
		} else if b := v.table(line); b != nil {
			if out == nil {
				out = map[int]layout.Node{}
			}
			out[k] = v.tableNode(b)
		} else if room := v.fenceLabelRoom(line); room > 0 {
			if out == nil {
				out = map[int]layout.Node{}
			}
			out[k] = &layout.Spacer{NodeBase: layout.NodeBase{H: layout.Points(int(math.Round(room * v.state.line)))}}
		}
	}
	return out
}

// pictureRoom is the room under line i in lines: its picture's height at
// the code view's text width as last laid out (Handle's view of what View
// lays out), 0 without one or in a terminal.
func (v paneView) pictureRoom(i int) float64 {
	if v.state.line <= 0 {
		return 0
	}
	if p, ok := v.picture(i); ok {
		return markdown.PictureHeight(p.img, v.textPoints(), p.density) / v.state.line
	}
	if m := v.diagram(i); m != nil {
		return v.diagramRoom(m)
	}
	if b := v.table(i); b != nil {
		return v.tableRoom(b)
	}
	return v.fenceLabelRoom(i)
}

// hasBelow reports whether line i has a picture, a diagram or a table
// under it.
func (v paneView) hasBelow(i int) bool {
	_, pic := v.picture(i)
	return pic || v.diagram(i) != nil || v.table(i) != nil
}

// textPoints is the code view's text width in points, as last laid out:
// its body without the gutter.
func (v paneView) textPoints() float64 {
	id := v.id(idEditorBody)
	pr, cr := v.state.pointRects[id], v.state.rects[id]
	if pr.W <= 0 || cr.W <= 0 {
		return 0
	}
	column := pr.W / float64(cr.W)
	return max(pr.W-column*float64(v.state.gutterCols(v.file.doc.Lines())), 0)
}

// pictureKey is a picture a live file names, resolved (markdownImageKey).
type pictureKey struct {
	key    string
	remote bool
}

// livePictures is the pictures a live file's decoration names, resolved
// once for the decoration, file and root they were resolved in: every
// event syncs them, and a long file names many.
type livePictures struct {
	doc        *livemd.Doc
	file, root string
	keys       []pictureKey
}

// livePictures is f's pictures, resolved, from f's last decoration.
func (s *State) livePictures(f *openFile) []pictureKey {
	d, root := f.live, s.rootAbs()
	if p := d.pics; p.doc == d.doc && p.file == f.path && p.root == root {
		return p.keys
	}
	d.pics = livePictures{doc: d.doc, file: f.path, root: root}
	for _, l := range d.doc.Lines {
		if key, remote, ok := s.markdownImageKey(f.path, l.Src); ok {
			d.pics.keys = append(d.pics.keys, pictureKey{key, remote})
		}
	}
	return d.pics.keys
}
