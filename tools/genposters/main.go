// Command genposters renders the offline demo posters used by the fallback
// candidate list. Build-time helper only; it is not part of the server binary.
package main

import (
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

type poster struct {
	name  string
	title string
	sub   string
	from  color.RGBA
	to    color.RGBA
}

func main() {
	out := "internal/web/static/demo"
	if len(os.Args) > 1 {
		out = os.Args[1]
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		log.Fatal(err)
	}
	posters := []poster{
		{"poster-1.jpg", "SPIRITED AWAY", "2001 / GHIBLI", color.RGBA{0x1b, 0x3a, 0x5c, 0xff}, color.RGBA{0x0c, 0x15, 0x22, 0xff}},
		{"poster-2.jpg", "PARASITE", "2019 / CANNES", color.RGBA{0x3c, 0x2a, 0x2a, 0xff}, color.RGBA{0x12, 0x0e, 0x0e, 0xff}},
		{"poster-3.jpg", "THE DARK KNIGHT", "2008 / GOTHAM", color.RGBA{0x1f, 0x2a, 0x33, 0xff}, color.RGBA{0x07, 0x0a, 0x0d, 0xff}},
		{"poster-4.jpg", "YOUR NAME", "2016 / TOKYO", color.RGBA{0x4a, 0x30, 0x4f, 0xff}, color.RGBA{0x13, 0x0d, 0x1a, 0xff}},
	}
	for _, p := range posters {
		img := render(p)
		f, err := os.Create(filepath.Join(out, p.name))
		if err != nil {
			log.Fatal(err)
		}
		if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 82}); err != nil {
			log.Fatal(err)
		}
		f.Close()
		log.Printf("wrote %s", filepath.Join(out, p.name))
	}

	// A tiny PNG keeps the image pipeline testable from Go tests.
	canvas := image.NewRGBA(image.Rect(0, 0, 120, 180))
	for y := 0; y < 180; y++ {
		for x := 0; x < 120; x++ {
			canvas.Set(x, y, color.RGBA{R: uint8(x * 2), G: uint8(y), B: 0x80, A: 0xff})
		}
	}
	pf, err := os.Create(filepath.Join(out, "sample.png"))
	if err != nil {
		log.Fatal(err)
	}
	if err := png.Encode(pf, canvas); err != nil {
		log.Fatal(err)
	}
	pf.Close()
}

func render(p poster) image.Image {
	const w, h = 400, 600
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		t := float64(y) / float64(h-1)
		c := color.RGBA{
			R: mix(p.from.R, p.to.R, t),
			G: mix(p.from.G, p.to.G, t),
			B: mix(p.from.B, p.to.B, t),
			A: 0xff,
		}
		draw.Draw(img, image.Rect(0, y, w, y+1), &image.Uniform{C: c}, image.Point{}, draw.Src)
	}
	frame := color.RGBA{R: 0xf0, G: 0xc9, B: 0x87, A: 0x66}
	for x := 0; x < w; x++ {
		img.Set(x, 24, frame)
		img.Set(x, h-25, frame)
	}
	for y := 0; y < h; y++ {
		img.Set(23, y, frame)
		img.Set(w-24, y, frame)
	}

	y := 210
	for _, line := range wrap(p.title, 12) {
		drawText(img, 44, y, 3, line, color.RGBA{R: 0xf6, G: 0xef, B: 0xe2, A: 0xff})
		y += 44
	}
	drawText(img, 44, y+14, 2, p.sub, color.RGBA{R: 0xe5, G: 0xb5, B: 0x67, A: 0xff})
	drawText(img, 44, h-72, 1, "OFFLINE DEMO POSTER", color.RGBA{R: 0xa8, G: 0xa2, B: 0x96, A: 0xff})
	return img
}

func mix(a, b uint8, t float64) uint8 {
	return uint8(float64(a)*(1-t) + float64(b)*t)
}

func wrap(s string, per int) []string {
	var lines []string
	cur := ""
	for _, word := range strings.Fields(s) {
		if cur != "" && len(cur)+len(word)+1 > per {
			lines = append(lines, cur)
			cur = word
			continue
		}
		if cur == "" {
			cur = word
		} else {
			cur += " " + word
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// drawText renders ASCII text with the built-in bitmap font, scaled up.
func drawText(dst draw.Image, x, y, scale int, s string, c color.RGBA) {
	small := image.NewRGBA(image.Rect(0, 0, 7*len(s), 13))
	d := &font.Drawer{
		Dst:  small,
		Src:  &image.Uniform{C: c},
		Face: basicfont.Face7x13,
		Dot:  fixed.P(0, 11),
	}
	d.DrawString(s)
	box := image.Rect(x, y, x+small.Bounds().Dx()*scale, y+small.Bounds().Dy()*scale)
	draw.NearestNeighbor.Scale(dst, box, small, small.Bounds(), draw.Over, nil)
}
