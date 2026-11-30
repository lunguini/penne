package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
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
	s.line = 16 // loadMarkdownImages runs only for a graphical preview
	d.Send(mdPreviewKey)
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
	if !strings.Contains(frameText(d.Frame()), "fallback") {
		t.Errorf("failed remote image did not show its alt text:\n%s", frameText(d.Frame()))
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
