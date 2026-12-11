package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
)

func TestMarkdownRemoteImagesLoadOffLoopAndCacheByURL(t *testing.T) {
	t.Parallel()
	const good = "https://images.example.test/shared.png"
	const bad = "https://images.example.test/missing.png"
	const note = "https://images.example.test/note.png"
	pic := image.NewRGBA(image.Rect(0, 0, 8, 4))
	var calls atomic.Int32
	fetch := func(_ context.Context, src string) (image.Image, error) {
		calls.Add(1)
		if src == bad {
			return nil, errors.New("offline")
		}
		return pic, nil
	}
	text := "See note[^n].\n\n![first](" + good + ")\n\n![again](" + good + ")\n\n![fallback](" + bad + ")\n\n[^n]: ![note](" + note + ")\n\n    note back link.\n"
	d := openMarkdown(t, map[string]string{"images.md": text}, "images.md", func(d *deps) {
		d.fetchMarkdownImage = fetch
	})
	s := d.State()
	s.line = 16 // pictures load only for a window
	d.Resize(160, 50)
	d.Settle()
	if got := calls.Load(); got != 3 {
		t.Fatalf("fetch calls = %d, want one per URL including the footnote", got)
	}
	if m := s.mdImages[good]; m == nil || !m.done || m.img != pic {
		t.Errorf("successful image was not kept: %+v", m)
	}
	if m := s.mdImages[bad]; m == nil || !m.done || m.img != nil {
		t.Errorf("failed image was not cached as a failure: %+v", m)
	}
	if m := s.mdImages[note]; m == nil || !m.done || m.img != pic {
		t.Errorf("footnote image was not loaded: %+v", m)
	}
	if !strings.Contains(shown(d), pictureMark+"fallback") {
		t.Errorf("failed remote image did not show its alt text:\n%s", shown(d))
	}
}

func TestDecodeRemoteMarkdownImageCapsBytes(t *testing.T) {
	t.Parallel()
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	data := append([]byte(nil), encoded.Bytes()...)
	img, err := decodeRemoteMarkdownImage(&http.Response{
		StatusCode: http.StatusOK, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data)),
	})
	if err != nil || img.Bounds().Dx() != 2 {
		t.Fatalf("decoded remote image = %v, %v", img, err)
	}
	for _, src := range []string{"file:///tmp/image.png", "/relative/image.png"} {
		if _, err := readRemoteMarkdownImage(context.Background(), src); err == nil {
			t.Errorf("accepted non-http image URL %q", src)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := readRemoteMarkdownImage(ctx, "https://images.example.test/image.png"); err == nil {
		t.Fatal("ignored a canceled fetch context")
	}

	large := &http.Response{StatusCode: http.StatusOK, ContentLength: maxRemoteImageBytes + 1, Body: io.NopCloser(strings.NewReader("x"))}
	if _, err := decodeRemoteMarkdownImage(large); err == nil {
		t.Fatal("accepted an image response above the byte cap")
	}
	if _, err := decodeRemoteMarkdownImage(&http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}); err == nil {
		t.Fatal("accepted an unsuccessful response")
	}
}

// A line that is only a picture shows its caption off the caret's line
// and the picture under it in a window; on the caret's line its source.
// A click under the picture lands on the line after it.
func TestMarkdownPictureUnderItsLine(t *testing.T) {
	t.Parallel()
	var png bytes.Buffer
	if err := pngEncode(&png, 40, 20); err != nil {
		t.Fatal(err)
	}
	d := openMarkdown(t, map[string]string{"a.md": "# Top\n\n![a cat](cat.png)\n\nafter\n", "cat.png": png.String()}, "a.md")
	s := d.State()
	s.line = 16
	d.Resize(160, 50)
	d.Settle()
	if m := s.mdImages[s.paneView(s.pane).file.openFile.path]; m != nil {
		t.Fatalf("keyed by the Markdown file: %+v", m)
	}
	v := s.paneView(s.pane)
	if _, ok := v.picture(2); !ok {
		t.Fatalf("picture not loaded: %+v", s.mdImages)
	}
	frame := shown(d)
	if !strings.Contains(frame, pictureMark+"a cat") || strings.Contains(frame, "![a cat]") {
		t.Errorf("off the caret's line the picture's line is its caption:\n%s", frame)
	}
	s.line = 16 // the terminal driver's layout set it back
	below := v.pictures()
	if len(below) != 1 || below[2] == nil {
		t.Fatalf("pictures under rows = %v, want one under row 2", below)
	}
	root := View(s, flatte.RenderContext{Width: 160, Height: 50, Graphical: true}).Root
	if !strings.Contains(fmt.Sprintf("%#v", root), "Below:map[int]layout.Node{2:") {
		t.Error("the window's code grid carries no picture under row 2")
	}
	// The caret on the line shows its source; the picture stays under it.
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 2}, false)
	if got := v.lineText(2); got != "![a cat](cat.png)" {
		t.Errorf("caret line shows %q", got)
	}
	if v.pictures()[2] == nil {
		t.Error("the picture left when the caret came to its line")
	}
}

// The pictures a live file names are resolved once per parse: an edit
// that names another picture resolves that one instead, in a file large
// enough to parse off the loop (the parse lands in the same liveDoc).
func TestMarkdownPicturesFollowEdits(t *testing.T) {
	t.Parallel()
	text := "# Top\n\n![a cat](cat.png)\n\n" + strings.Repeat("filler\n", markdownSyncLimit/len("filler\n")+1)
	d := flatest.StartWith(App(testState(t, restoreRoot(t, map[string]string{"a.md": text}))), flatest.Options{Width: 160, Height: 50})
	t.Cleanup(d.Close)
	d.Settle()
	d.Send(cmdKey('p'))
	typeText(d, "a.md")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	s := d.State()
	f := s.currentFile().openFile
	parsed := func(s *State) bool { return f.decoration() != nil && !f.live.pending }
	waitFor(t, d, "the parse", parsed)
	names := func() []string {
		var out []string
		for _, p := range s.livePictures(f) {
			out = append(out, filepath.Base(p.key))
		}
		return out
	}
	if got := names(); !slices.Equal(got, []string{"cat.png"}) {
		t.Fatalf("pictures %v, want cat.png", got)
	}
	live := f.live
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 2, Col: len("![a cat](")}, false)
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 2, Col: len("![a cat](cat")}, true)
	typeText(d, "dog")
	waitFor(t, d, "the parse of the edit", parsed)
	if f.live != live {
		t.Fatal("the off-loop parse should land in the same liveDoc")
	}
	if got := names(); !slices.Equal(got, []string{"dog.png"}) {
		t.Fatalf("pictures after the edit %v, want dog.png", got)
	}
}

// pngEncode writes a w×h PNG to b.
func pngEncode(b *bytes.Buffer, w, h int) error {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	img.Set(0, 0, color.White)
	return png.Encode(b, img)
}

// A click under a picture lands on the line after it, and one on the
// picture on the picture's line: rows take the picture's room.
func TestMarkdownClickMapsPastAPicture(t *testing.T) {
	t.Parallel()
	var png bytes.Buffer
	if err := pngEncode(&png, 160, 80); err != nil { // 80pt tall at its own width
		t.Fatal(err)
	}
	d := openMarkdown(t, map[string]string{"a.md": "intro\n\n![a cat](cat.png)\n\nafter\n", "cat.png": png.String()}, "a.md")
	s := d.State()
	s.line = 16
	d.Resize(160, 50)
	d.Settle()
	s.line = 16
	body := s.editorBody
	if s.pointRects == nil {
		s.pointRects = map[string]layout.PointRect{}
	}
	s.pointRects[idEditorBody] = layout.PointRect{W: float64(body.W) * 8, H: float64(body.H) * 16}
	v := s.paneView(s.pane)
	if room := v.pictureRoom(2); room != 5 { // 80pt over 16pt lines
		t.Fatalf("room under the picture's line = %v lines, want 5", room)
	}
	at := func(y float64) flatte.MouseEvent {
		px, py := float64(body.X)+10, float64(body.Y)+y
		return flatte.MouseEvent{X: int(px), Y: int(py), PreciseX: px, PreciseY: py, HasPrecise: true, Target: idEditorBody, TargetRect: body}
	}
	if _, y := s.codeCell(at(5), body); y != 2 { // on the picture: rows 0–2, then its 5 lines
		t.Errorf("on the picture: row %d, want 2", y)
	}
	if _, y := s.codeCell(at(8.5), body); y != 3 { // past 3 + 5
		t.Errorf("under the picture: row %d, want 3", y)
	}
}
