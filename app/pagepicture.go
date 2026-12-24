package main

// The preview picture of a line, for whoever gets its link in a message: its
// code in its colour, where it goes, whose it is and the shape of its route.

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

const (
	previewW, previewH = 1200, 630 // what WhatsApp, Telegram and the others show whole
	previewMargin      = 72
	previewShape       = 470 // side of the square the route is drawn in
	previewsKept       = 24
)

var (
	previewPaper = color.RGBA{0x11, 0x13, 0x15, 0xff}
	previewInk   = color.RGBA{0xf3, 0xf4, 0xf6, 0xff}
	previewSoft  = color.RGBA{0xa8, 0xaf, 0xb8, 0xff}
	previewGreen = color.RGBA{0x34, 0xd3, 0x99, 0xff}
)

type previewFonts struct{ bold, regular *opentype.Font }

var pageFonts = sync.OnceValue(func() previewFonts {
	bold, e1 := opentype.Parse(gobold.TTF)
	regular, e2 := opentype.Parse(goregular.TTF)
	if e1 != nil || e2 != nil {
		panic("the fonts of the preview pictures cannot be read")
	}
	return previewFonts{bold, regular}
})

// canvas draws text and shapes on a picture.
type canvas struct {
	img *image.RGBA
	r   vector.Rasterizer
}

func hexColor(hex string) color.RGBA {
	r, g, b := hexRGB(hex)
	return color.RGBA{r, g, b, 0xff}
}

func (c *canvas) fill(ink color.Color) {
	c.r.Draw(c.img, c.img.Bounds(), image.NewUniform(ink), image.Point{})
	b := c.img.Bounds()
	c.r.Reset(b.Dx(), b.Dy())
}

// disc adds a circle, clockwise like every shape here: they join and never cut
// each other out.
func (c *canvas) disc(x, y, radius float32) {
	const k = 0.5523
	q := radius * k
	c.r.MoveTo(x+radius, y)
	c.r.CubeTo(x+radius, y+q, x+q, y+radius, x, y+radius)
	c.r.CubeTo(x-q, y+radius, x-radius, y+q, x-radius, y)
	c.r.CubeTo(x-radius, y-q, x-q, y-radius, x, y-radius)
	c.r.CubeTo(x+q, y-radius, x+radius, y-q, x+radius, y)
	c.r.ClosePath()
}

func (c *canvas) box(x, y, w, h, radius float32) {
	const k = 0.4477
	q := radius * k
	c.r.MoveTo(x+radius, y)
	c.r.LineTo(x+w-radius, y)
	c.r.CubeTo(x+w-q, y, x+w, y+q, x+w, y+radius)
	c.r.LineTo(x+w, y+h-radius)
	c.r.CubeTo(x+w, y+h-q, x+w-q, y+h, x+w-radius, y+h)
	c.r.LineTo(x+radius, y+h)
	c.r.CubeTo(x+q, y+h, x, y+h-q, x, y+h-radius)
	c.r.LineTo(x, y+radius)
	c.r.CubeTo(x, y+q, x+q, y, x+radius, y)
	c.r.ClosePath()
}

func (c *canvas) stroke(pts [][2]float32, width float32) {
	half := width / 2
	for i, p := range pts {
		c.disc(p[0], p[1], half)
		if i == 0 {
			continue
		}
		o := pts[i-1]
		dx, dy := p[0]-o[0], p[1]-o[1]
		n := float32(math.Hypot(float64(dx), float64(dy)))
		if n == 0 {
			continue
		}
		dx, dy = dx/n*half, dy/n*half
		c.r.MoveTo(o[0]+dy, o[1]-dx)
		c.r.LineTo(p[0]+dy, p[1]-dx)
		c.r.LineTo(p[0]-dy, p[1]+dx)
		c.r.LineTo(o[0]-dy, o[1]+dx)
		c.r.ClosePath()
	}
}

func previewFace(f *opentype.Font, size float64) font.Face {
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic(err) // the sizes are ours
	}
	return face
}

func (c *canvas) text(face font.Face, x, y int, ink color.Color, s string) {
	d := font.Drawer{Dst: c.img, Src: image.NewUniform(ink), Face: face, Dot: fixed.P(x, y)}
	d.DrawString(s)
}

// wrapped splits a text in lines of a width, at most so many of them.
func wrapped(face font.Face, s string, width, most int) []string {
	var lines []string
	line := ""
	for _, w := range strings.Fields(s) {
		next := strings.TrimSpace(line + " " + w)
		if line != "" && font.MeasureString(face, next).Ceil() > width {
			lines = append(lines, line)
			next = w
		}
		line = next
	}
	lines = append(lines, line)
	if len(lines) > most {
		lines = lines[:most]
		lines[most-1] += "…"
	}
	for i, l := range lines {
		for font.MeasureString(face, l).Ceil() > width {
			r := []rune(strings.TrimSuffix(l, "…"))
			l = strings.TrimSpace(string(r[:len(r)-1])) + "…"
		}
		lines[i] = l
	}
	return lines
}

// drawPreview makes the picture of a line, a PNG of some tens of KB.
func drawPreview(l *pageLine, path [][2]float64) []byte {
	c := &canvas{img: image.NewRGBA(image.Rect(0, 0, previewW, previewH))}
	c.r.Reset(previewW, previewH)
	c.box(0, 0, previewW, previewH, 0)
	c.fill(previewPaper)
	bg, ink := l.colors()

	textW := previewW - previewShape - 3*previewMargin
	hasShape := c.route(path, bg)
	if !hasShape {
		textW = previewW - 2*previewMargin
	}

	fonts := pageFonts()
	size := 92.0
	face := previewFace(fonts.bold, size)
	for font.MeasureString(face, l.Code).Ceil() > textW-64 && size > 30 {
		size -= 6
		face = previewFace(fonts.bold, size)
	}
	w := max(font.MeasureString(face, l.Code).Ceil()+64, 150)
	const badgeH = 132
	c.box(previewMargin, previewMargin, float32(w), badgeH, 28)
	c.fill(hexColor(bg))
	if contrastOf(bg, "#111315") < 1.6 {
		// A dark badge on the dark paper: its edge says where it is.
		c.box(previewMargin, previewMargin+badgeH-6, float32(w), 6, 3)
		c.fill(previewSoft)
	}
	code := font.MeasureString(face, l.Code).Ceil()
	c.text(face, previewMargin+(w-code)/2, previewMargin+badgeH/2+int(size*0.36), hexColor(ink), l.Code)

	name := previewFace(fonts.bold, 54)
	y := previewMargin + badgeH + 82
	if l.Name != "" && !strings.EqualFold(l.Name, l.Code) {
		for _, line := range wrapped(name, l.Name, textW, 3) {
			c.text(name, previewMargin, y, previewInk, line)
			y += 66
		}
	}
	small := previewFace(fonts.regular, 34)
	c.text(small, previewMargin, y+4, previewSoft, wrapped(small, l.Company, textW, 1)[0])
	brand := previewFace(fonts.bold, 38)
	c.text(brand, previewMargin, previewH-previewMargin+8, previewGreen, "Arribo!")

	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if enc.Encode(&out, c.img) != nil {
		return nil
	}
	return out.Bytes()
}

// route draws where the line goes, with a dot at each end.
func (c *canvas) route(pts [][2]float64, bg string) bool {
	if len(pts) < 2 {
		return false
	}
	minLat, maxLat, minLon, maxLon := pts[0][0], pts[0][0], pts[0][1], pts[0][1]
	for _, p := range pts {
		minLat, maxLat = math.Min(minLat, p[0]), math.Max(maxLat, p[0])
		minLon, maxLon = math.Min(minLon, p[1]), math.Max(maxLon, p[1])
	}
	k := math.Cos((minLat + maxLat) / 2 * math.Pi / 180)
	span := math.Max(maxLat-minLat, (maxLon-minLon)*k)
	if span == 0 {
		return false
	}
	scale := (previewShape - 40) / span
	left := previewW - previewMargin - previewShape/2 - (minLon+maxLon)/2*k*scale
	top := previewH/2 + (minLat+maxLat)/2*scale
	var out [][2]float32
	for i, p := range pts {
		q := [2]float32{float32(left + p[1]*k*scale), float32(top - p[0]*scale)}
		if i > 0 && i < len(pts)-1 {
			o := out[len(out)-1]
			if math.Hypot(float64(q[0]-o[0]), float64(q[1]-o[1])) < 2.5 {
				continue
			}
		}
		out = append(out, q)
	}
	if contrastOf(bg, "#111315") < 2 {
		c.stroke(out, 20)
		c.fill(previewSoft)
	}
	c.stroke(out, 13)
	c.fill(hexColor(bg))
	for _, end := range [][2]float32{out[0], out[len(out)-1]} {
		c.disc(end[0], end[1], 17)
		c.fill(previewInk)
		c.disc(end[0], end[1], 9)
		c.fill(previewPaper)
	}
	return true
}

// previews keeps the last pictures made, for one catalog.
var previews = struct {
	mu    sync.Mutex
	of    map[string][]byte
	order []string
}{of: map[string][]byte{}}

// linePath is the way a line goes, in its first direction. The routes of
// Mataró's buses are read once at the start and never change.
func (s *Server) linePath(l *pageLine) [][2]float64 {
	if rd := l.Dirs[0].rail; rd != nil {
		return rd.path()
	}
	if s.w.tracker != nil {
		if routes := s.w.tracker.routesByID[l.Ref]; len(routes) > 0 {
			return polylinePairs(routes[0])
		}
	}
	return nil
}

// previewOf is the picture of a line. Call it without the World lock.
func (s *Server) previewOf(l *pageLine) []byte {
	key := strings.Join([]string{l.Slug, l.Color, l.Ink, l.Name, l.Company}, "\x00")
	previews.mu.Lock()
	got := previews.of[key]
	previews.mu.Unlock()
	if got != nil {
		return got
	}
	got = drawPreview(l, s.linePath(l))
	previews.mu.Lock()
	defer previews.mu.Unlock()
	if previews.of[key] == nil && got != nil {
		if len(previews.order) >= previewsKept {
			delete(previews.of, previews.order[0])
			previews.order = previews.order[1:]
		}
		previews.of[key] = got
		previews.order = append(previews.order, key)
	}
	return got
}
