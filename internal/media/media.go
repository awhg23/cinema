// Package media turns uploaded posters into two WebP files (400px / 800px
// wide). WebP is produced with a pure-Go lossless encoder, so the binary stays
// static; if that encoding fails the processor falls back to JPEG, which the
// standard library can always write.
package media

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"image/draw" // alias below keeps x/image/draw for scaling

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // registers the WebP decoder

	"github.com/HugoSmits86/nativewebp"

	_ "image/gif"
	_ "image/png"
)

// Target boxes. Widths are fixed; heights cap very tall artwork.
const (
	SmallWidth  = 400
	SmallHeight = 600
	LargeWidth  = 800
	LargeHeight = 1200
)

// Errors returned to the HTTP layer for user-facing messages.
var (
	ErrTooLarge    = errors.New("media: file exceeds the upload limit")
	ErrUnsupported = errors.New("media: unsupported image type")
	ErrDimensions  = errors.New("media: image dimensions out of range")
)

// Processor writes posters below Root.
type Processor struct {
	Root     string
	MaxBytes int64
	Format   string // "webp" or "jpeg"
}

// Result describes the stored files.
type Result struct {
	Path400 string // relative to Root, e.g. "1a2b3c/400.webp"
	Path800 string
	Format  string
	Width   int // dimensions of the large variant
	Height  int
}

// New prepares the media root and validates the requested format.
func New(root string, maxBytes int64, format string) (*Processor, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("media: empty root")
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format != "webp" && format != "jpeg" {
		return nil, fmt.Errorf("media: unknown format %q", format)
	}
	if maxBytes <= 0 {
		maxBytes = 8 << 20
	}
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, fmt.Errorf("media: create root: %w", err)
	}
	return &Processor{Root: root, MaxBytes: maxBytes, Format: format}, nil
}

var allowedTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
	"image/gif":  true,
}

// Process validates, resizes and stores the poster. The returned paths are
// relative to the media root.
func (p *Processor) Process(r io.Reader) (Result, error) {
	data, err := readLimited(r, p.MaxBytes)
	if err != nil {
		return Result{}, err
	}
	if len(data) < 64 {
		return Result{}, ErrUnsupported
	}
	if !allowedTypes[http.DetectContentType(data[:512])] {
		return Result{}, ErrUnsupported
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Result{}, ErrUnsupported
	}
	if err := checkDimensions(cfg.Width, cfg.Height); err != nil {
		return Result{}, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Result{}, ErrUnsupported
	}
	if err := checkDimensions(img.Bounds().Dx(), img.Bounds().Dy()); err != nil {
		return Result{}, err
	}

	dir, err := randomDir()
	if err != nil {
		return Result{}, err
	}
	absDir := filepath.Join(p.Root, dir)
	if err := os.MkdirAll(absDir, 0o750); err != nil {
		return Result{}, fmt.Errorf("media: create poster dir: %w", err)
	}

	res := Result{Format: p.Format}
	small := fitBox(img, SmallWidth, SmallHeight)
	large := fitBox(img, LargeWidth, LargeHeight)
	res.Width, res.Height = large.Bounds().Dx(), large.Bounds().Dy()

	smallPath, actualFormat, err := p.write(absDir, "400", small)
	if err != nil {
		os.RemoveAll(absDir)
		return Result{}, err
	}
	largePath, _, err := p.write(absDir, "800", large)
	if err != nil {
		os.RemoveAll(absDir)
		return Result{}, err
	}
	res.Path400 = filepath.ToSlash(filepath.Join(dir, smallPath))
	res.Path800 = filepath.ToSlash(filepath.Join(dir, largePath))
	res.Format = actualFormat
	return res, nil
}

// write encodes one variant, preferring WebP with a JPEG fallback.
func (p *Processor) write(dir, name string, img image.Image) (string, string, error) {
	if p.Format == "webp" {
		var buf bytes.Buffer
		if err := nativewebp.Encode(&buf, img, &nativewebp.Options{CompressionLevel: nativewebp.DefaultCompression}); err == nil && buf.Len() > 32 {
			fn := name + ".webp"
			if err := writeFileAtomic(filepath.Join(dir, fn), buf.Bytes()); err != nil {
				return "", "", err
			}
			return fn, "webp", nil
		}
		// Fall through: JPEG keeps the service working if the encoder rejects
		// an exotic input.
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, toRGBA(img), &jpeg.Options{Quality: 82}); err != nil {
		return "", "", fmt.Errorf("media: encode jpeg: %w", err)
	}
	fn := name + ".jpg"
	if err := writeFileAtomic(filepath.Join(dir, fn), buf.Bytes()); err != nil {
		return "", "", err
	}
	return fn, "jpeg", nil
}

// Remove deletes stored files (best effort) — used when a poster is replaced.
func (p *Processor) Remove(relPaths ...string) {
	dirs := map[string]bool{}
	for _, rel := range relPaths {
		abs, err := p.Abs(rel)
		if err != nil {
			continue
		}
		os.Remove(abs)
		dirs[filepath.Dir(abs)] = true
	}
	for dir := range dirs {
		// Only remove now-empty poster directories.
		if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
			os.Remove(dir)
		}
	}
}

// Abs resolves a relative media path, refusing anything outside Root.
func (p *Processor) Abs(rel string) (string, error) {
	if rel == "" || strings.Contains(rel, "\x00") {
		return "", errors.New("media: empty path")
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if filepath.IsAbs(clean) || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) || clean == ".." {
		return "", errors.New("media: path escapes root")
	}
	abs := filepath.Join(p.Root, clean)
	rootAbs, err := filepath.Abs(p.Root)
	if err != nil {
		return "", err
	}
	fileAbs, err := filepath.Abs(abs)
	if err != nil {
		return "", err
	}
	if fileAbs != rootAbs && !strings.HasPrefix(fileAbs, rootAbs+string(os.PathSeparator)) {
		return "", errors.New("media: path escapes root")
	}
	return fileAbs, nil
}

func readLimited(r io.Reader, max int64) ([]byte, error) {
	if max <= 0 {
		max = 8 << 20
	}
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, fmt.Errorf("media: read upload: %w", err)
	}
	if int64(len(data)) > max {
		return nil, ErrTooLarge
	}
	return data, nil
}

func checkDimensions(w, h int) error {
	if w < 60 || h < 60 || w > 8000 || h > 8000 {
		return ErrDimensions
	}
	if int64(w)*int64(h) > 40_000_000 {
		return ErrDimensions
	}
	return nil
}

func fitBox(src image.Image, boxW, boxH int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	scale := math.Min(float64(boxW)/float64(w), float64(boxH)/float64(h))
	if scale >= 1 {
		return toRGBA(src)
	}
	nw := int(math.Round(float64(w) * scale))
	nh := int(math.Round(float64(h) * scale))
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	return dst
}

func toRGBA(src image.Image) *image.RGBA {
	if rgba, ok := src.(*image.RGBA); ok {
		return rgba
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func randomDir() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("media: random dir: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return fmt.Errorf("media: create temp file: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("media: write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("media: sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("media: close temp file: %w", err)
	}
	if err := os.Chmod(name, 0o640); err != nil {
		return fmt.Errorf("media: chmod temp file: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("media: rename temp file: %w", err)
	}
	return nil
}
