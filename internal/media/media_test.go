package media

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/webp"
)

func gradientJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func newProcessor(t *testing.T, format string, max int64) *Processor {
	t.Helper()
	p, err := New(filepath.Join(t.TempDir(), "media"), max, format)
	if err != nil {
		t.Fatalf("new processor: %v", err)
	}
	return p
}

func TestProcessProducesTwoWebPFiles(t *testing.T) {
	p := newProcessor(t, "webp", 8<<20)
	res, err := p.Process(bytes.NewReader(gradientJPEG(t, 1200, 1800)))
	if err != nil {
		t.Fatalf("process: %v", err)
	}
	if res.Format != "webp" {
		t.Fatalf("expected webp, got %s", res.Format)
	}
	if !strings.HasSuffix(res.Path400, "/400.webp") || !strings.HasSuffix(res.Path800, "/800.webp") {
		t.Fatalf("unexpected paths: %s %s", res.Path400, res.Path800)
	}
	if res.Width != 800 || res.Height != 1200 {
		t.Fatalf("unexpected large dims: %dx%d", res.Width, res.Height)
	}

	for _, tc := range []struct {
		path string
		w, h int
	}{
		{res.Path400, 400, 600},
		{res.Path800, 800, 1200},
	} {
		abs, err := p.Abs(tc.path)
		if err != nil {
			t.Fatalf("abs: %v", err)
		}
		f, err := os.Open(abs)
		if err != nil {
			t.Fatalf("open %s: %v", tc.path, err)
		}
		img, err := webp.Decode(f)
		f.Close()
		if err != nil {
			t.Fatalf("decode %s: %v", tc.path, err)
		}
		if got := img.Bounds().Dx(); got != tc.w {
			t.Fatalf("%s width = %d, want %d", tc.path, got, tc.w)
		}
		if got := img.Bounds().Dy(); got != tc.h {
			t.Fatalf("%s height = %d, want %d", tc.path, got, tc.h)
		}
	}
}

func TestProcessDoesNotUpscale(t *testing.T) {
	p := newProcessor(t, "webp", 8<<20)
	res, err := p.Process(bytes.NewReader(gradientJPEG(t, 300, 450)))
	if err != nil {
		t.Fatalf("process: %v", err)
	}
	if res.Width != 300 || res.Height != 450 {
		t.Fatalf("unexpected dims: %dx%d", res.Width, res.Height)
	}
}

func TestProcessJPEGFallback(t *testing.T) {
	p := newProcessor(t, "jpeg", 8<<20)
	res, err := p.Process(bytes.NewReader(gradientJPEG(t, 900, 1350)))
	if err != nil {
		t.Fatalf("process: %v", err)
	}
	if res.Format != "jpeg" {
		t.Fatalf("expected jpeg, got %s", res.Format)
	}
	for _, path := range []string{res.Path400, res.Path800} {
		if !strings.HasSuffix(path, ".jpg") {
			t.Fatalf("unexpected path %s", path)
		}
	}
}

func TestProcessRejectsBadInput(t *testing.T) {
	p := newProcessor(t, "webp", 8<<20)

	if _, err := p.Process(strings.NewReader("not an image at all, just text padding padding padding padding")); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported, got %v", err)
	}

	tiny := image.NewRGBA(image.Rect(0, 0, 10, 10))
	var buf bytes.Buffer
	if err := png.Encode(&buf, tiny); err != nil {
		t.Fatalf("png: %v", err)
	}
	if _, err := p.Process(bytes.NewReader(buf.Bytes())); !errors.Is(err, ErrDimensions) {
		t.Fatalf("expected ErrDimensions, got %v", err)
	}

	small := newProcessor(t, "webp", 1024)
	if _, err := small.Process(bytes.NewReader(gradientJPEG(t, 400, 600))); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge, got %v", err)
	}
}

func TestAbsRejectsTraversal(t *testing.T) {
	p := newProcessor(t, "webp", 8<<20)
	for _, bad := range []string{"", "../etc/passwd", "/etc/passwd", "a/../../b"} {
		if _, err := p.Abs(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
	good, err := p.Abs("ab12/400.webp")
	if err != nil {
		t.Fatalf("abs good: %v", err)
	}
	if !strings.HasPrefix(good, p.Root) {
		t.Fatalf("abs escaped root: %s", good)
	}
}

func TestRemoveDeletesFiles(t *testing.T) {
	p := newProcessor(t, "webp", 8<<20)
	res, err := p.Process(bytes.NewReader(gradientJPEG(t, 500, 750)))
	if err != nil {
		t.Fatalf("process: %v", err)
	}
	p.Remove(res.Path400, res.Path800)
	for _, path := range []string{res.Path400, res.Path800} {
		abs, _ := p.Abs(path)
		if _, err := os.Stat(abs); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s should be gone, stat err=%v", path, err)
		}
	}
}
