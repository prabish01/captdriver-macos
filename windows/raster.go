package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
)

// page is a 1-bit page ready for the printer: line bytes per row, 1 = black.
type page struct {
	bits          []byte
	line          int
	grey          []byte // per 8x8 cell: number of pixels that were neither black nor white
	width, height int    // printable pixels
}

const (
	marginPt = 14 // 5 mm that the printer cannot print on
	marginPx = 118
	maxDim   = 12000
)

type paper struct {
	name string // PWG name
	w, h int    // 1/100 mm
	pw   int    // points
	ph   int
}

var papers = []paper{
	{"iso_a4_210x297mm", 21000, 29700, 595, 842},
	{"na_letter_8.5x11in", 21590, 27940, 612, 792},
	{"na_legal_8.5x14in", 21590, 35560, 612, 1008},
	{"iso_a5_148x210mm", 14800, 21000, 420, 595},
	{"jis_b5_182x257mm", 18200, 25700, 516, 729},
}

func (p paper) printable() (int, int) {
	return int((float64(p.pw) - 28.3465) * 600 / 72), int((float64(p.ph) - 28.3465) * 600 / 72)
}

func paperFor(wPt, hPt float64) paper {
	best, bd := papers[0], 1e9
	for _, p := range papers {
		dw, dh := wPt-float64(p.pw), hPt-float64(p.ph)
		if d := dw*dw + dh*dh; d < bd {
			best, bd = p, d
		}
	}
	return best
}

// gray is an 8-bit image, 255 = white.
type gray struct {
	pix  []byte
	w, h int
	dpi  int
}

func (g *gray) rotate() *gray {
	r := &gray{pix: make([]byte, len(g.pix)), w: g.h, h: g.w, dpi: g.dpi}
	for y := 0; y < g.h; y++ {
		for x, v := range g.pix[y*g.w : (y+1)*g.w] {
			r.pix[x*r.w+r.w-1-y] = v
		}
	}
	return r
}

// render places a full-page image on paper at 600 dpi and turns greys into dots.
func (g *gray) render() *page {
	if g.w > g.h {
		g = g.rotate()
	}
	pt := 72 / float64(g.dpi)
	pp := paperFor(float64(g.w)*pt, float64(g.h)*pt)
	w, h := pp.printable()
	pg := &page{line: pp.pw, width: w, height: h}
	pg.bits = make([]byte, pg.line*h)
	pg.grey = make([]byte, pg.line*((h+7)/8))
	rowBytes := (w + 7) / 8
	shift := 0
	if pg.line > rowBytes {
		shift = (pg.line - rowBytes) / 2
	}
	w = min(w, (pg.line-shift)*8)
	xs := make([]int, w)
	for x := range xs {
		xs[x] = (x + marginPx) * g.dpi / 600
	}
	for y := 0; y < h; y++ {
		sy := (y + marginPx) * g.dpi / 600
		if sy >= g.h {
			break
		}
		src := g.pix[sy*g.w : (sy+1)*g.w]
		dst := pg.bits[y*pg.line+shift:]
		grey := pg.grey[y/8*pg.line+shift:]
		for x, sx := range xs {
			if sx >= g.w {
				break
			}
			v := src[sx]
			if v >= 32 && v < 224 {
				grey[x>>3]++
			}
			if v < 252 && int(255-v)*64 > int(dots[y&7][x&7])*255+127 {
				dst[x>>3] |= 0x80 >> (x & 7)
			}
		}
	}
	return pg
}

func luma(p []byte) byte {
	return byte((299*int(p[0]) + 587*int(p[1]) + 114*int(p[2]) + 500) / 1000)
}

// unpack reads the line-repeat + PackBits data shared by Apple and PWG raster.
// 0x80 means "rest of the line is white" in Apple raster only.
func unpack(r *bufio.Reader, w, h, bypp, dpi int, apple, blackIsHigh bool) (*gray, error) {
	if w < 1 || h < 1 || w > maxDim || h > maxDim*2 || dpi < 72 || dpi > 1200 {
		return nil, fmt.Errorf("unsupported page size %dx%d at %d dpi", w, h, dpi)
	}
	g := &gray{pix: make([]byte, w*h), w: w, h: h, dpi: dpi}
	conv := func(p []byte) byte {
		v := p[0]
		if bypp == 3 {
			v = luma(p)
		}
		if blackIsHigh {
			v = 255 - v
		}
		return v
	}
	px := make([]byte, bypp)
	for y := 0; y < h; {
		rep, err := r.ReadByte()
		if err != nil {
			return nil, io.ErrUnexpectedEOF
		}
		line := g.pix[y*w : (y+1)*w]
		for x := 0; x < w; {
			c, err := r.ReadByte()
			if err != nil {
				return nil, io.ErrUnexpectedEOF
			}
			if c == 0x80 && apple {
				for ; x < w; x++ {
					line[x] = 255
				}
				break
			}
			n := int(c) + 1
			if c >= 0x80 {
				n = 257 - int(c)
			}
			if n > w-x {
				return nil, errors.New("damaged page data")
			}
			for i := 0; i < n; i++ {
				if i == 0 || c >= 0x80 {
					if _, err := io.ReadFull(r, px); err != nil {
						return nil, io.ErrUnexpectedEOF
					}
				}
				line[x+i] = conv(px)
			}
			x += n
		}
		for i := 1; i <= int(rep) && y+i < h; i++ {
			copy(g.pix[(y+i)*w:], line)
		}
		y += int(rep) + 1
	}
	return g, nil
}

// readPages calls f for every page of an Apple raster, PWG raster or JPEG file.
func readPages(in io.Reader, f func(*page) error) error {
	r := bufio.NewReaderSize(in, 1<<16)
	magic, _ := r.Peek(8)
	n := 0
	switch {
	case bytes.Equal(magic, []byte("UNIRAST\x00")):
		r.Discard(12)
		for ; ; n++ {
			var hd [32]byte
			if _, err := io.ReadFull(r, hd[:]); err == io.EOF {
				break
			} else if err != nil {
				return err
			}
			if hd[0] != 8 && hd[0] != 24 {
				return fmt.Errorf("unsupported colour depth %d", hd[0])
			}
			be := binary.BigEndian
			g, err := unpack(r, int(be.Uint32(hd[12:])), int(be.Uint32(hd[16:])), int(hd[0])/8, int(be.Uint32(hd[20:])), true, false)
			if err != nil {
				return err
			}
			if err := f(g.render()); err != nil {
				return err
			}
		}
	case bytes.HasPrefix(magic, []byte("RaS2")):
		r.Discard(4)
		for ; ; n++ {
			var hd [1796]byte
			if _, err := io.ReadFull(r, hd[:]); err == io.EOF {
				break
			} else if err != nil {
				return err
			}
			u := func(at int) int { return int(binary.BigEndian.Uint32(hd[at:])) }
			depth, space := u(388), u(400)
			if depth != 8 && depth != 24 || space != 18 && space != 19 && space != 1 && space != 3 && space != 0 {
				return fmt.Errorf("unsupported page type (%d bit, colour space %d)", depth, space)
			}
			g, err := unpack(r, u(372), u(376), depth/8, u(276), false, space == 3)
			if err != nil {
				return err
			}
			if err := f(g.render()); err != nil {
				return err
			}
		}
	case bytes.HasPrefix(magic, []byte{0xFF, 0xD8}):
		var head bytes.Buffer
		cfg, err := jpeg.DecodeConfig(io.TeeReader(r, &head))
		if err != nil {
			return err
		}
		if cfg.Width*cfg.Height > 120e6 {
			return errors.New("the picture is too large")
		}
		img, err := jpeg.Decode(io.MultiReader(&head, r))
		if err != nil {
			return err
		}
		n = 1
		if err := f(placePhoto(img).render()); err != nil {
			return err
		}
	default:
		return errors.New("unsupported file format")
	}
	if n == 0 {
		return errors.New("the job has no pages")
	}
	return nil
}

// placePhoto fits a picture on the printable part of an A4 page.
func placePhoto(img image.Image) *gray {
	b := img.Bounds()
	src := &gray{pix: make([]byte, b.Dx()*b.Dy()), w: b.Dx(), h: b.Dy(), dpi: 600}
	for y := 0; y < src.h; y++ {
		for x := 0; x < src.w; x++ {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			src.pix[y*src.w+x] = byte((299*r + 587*g + 114*bl) / 1000 >> 8)
		}
	}
	if src.w > src.h {
		src = src.rotate()
	}
	pw, ph := papers[0].printable()
	W, H := 4960, 7016
	w, h := pw, src.h*pw/src.w
	if h > ph {
		w, h = src.w*ph/src.h, ph
	}
	w, h = max(w, 1), max(h, 1)
	out := &gray{pix: bytes.Repeat([]byte{255}, W*H), w: W, h: H, dpi: 600}
	x0, y0 := (W-w)/2, (H-h)/2
	for y := 0; y < h; y++ {
		sy0, sy1 := y*src.h/h, max((y+1)*src.h/h, y*src.h/h+1)
		for x := 0; x < w; x++ {
			sx0, sx1 := x*src.w/w, max((x+1)*src.w/w, x*src.w/w+1)
			sum := 0
			for sy := sy0; sy < sy1; sy++ {
				for _, v := range src.pix[sy*src.w+sx0 : sy*src.w+sx1] {
					sum += int(v)
				}
			}
			out.pix[(y0+y)*W+x0+x] = byte(sum / ((sy1 - sy0) * (sx1 - sx0)))
		}
	}
	return out
}
