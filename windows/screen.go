package main

import "math/bits"

// Dot patterns, see ../src/screen.c. Regular dots keep photo pages small enough
// for the printer's 2 MB memory; pages that do not fit come out cut off or tiled.

const (
	maxPageBytes = 1400 * 1024
	bandLines    = 70
	screenLevels = 6
)

var dots = [8][8]uint8{
	{4, 16, 48, 57, 58, 54, 22, 6},
	{18, 28, 33, 43, 45, 34, 30, 20},
	{50, 32, 25, 11, 13, 27, 35, 52},
	{56, 41, 9, 1, 3, 15, 47, 59},
	{63, 55, 23, 7, 5, 17, 49, 60},
	{44, 39, 31, 21, 19, 29, 36, 42},
	{12, 26, 38, 53, 51, 37, 24, 10},
	{2, 14, 46, 62, 61, 40, 8, 0},
}

var levels = [screenLevels + 1]struct{ w, h, step int }{
	{1, 1, 1}, {1, 1, 2}, {1, 1, 4}, {2, 1, 4}, {2, 2, 4}, {4, 2, 4}, {8, 4, 8},
}

type cell struct{ black, edges int }

func isPhoto(cells []cell, cw, ch, x, y int) bool {
	black, edges, total := 0, 0, 0
	for j := max(y-1, 0); j <= min(y+1, ch-1); j++ {
		for i := max(x-1, 0); i <= min(x+1, cw-1); i++ {
			black += cells[j*cw+i].black
			edges += cells[j*cw+i].edges
			total += 64
		}
	}
	black = min(black, total-black)
	return black > 0 && edges*2 >= black*3
}

func screenPage(src, grey []byte, line, level int) []byte {
	cw, ch := line, len(src)/line/8
	lv := levels[level]
	cells := make([]cell, cw*ch)
	dst := append([]byte(nil), src...)
	for y := 0; y < ch; y++ {
		for x := 0; x < cw; x++ {
			c := &cells[y*cw+x]
			var prev byte
			for r := 0; r < 8; r++ {
				v := src[(y*8+r)*line+x]
				c.black += bits.OnesCount8(v)
				c.edges += bits.OnesCount8((v ^ v>>1) & 0x7F)
				if r > 0 {
					c.edges += bits.OnesCount8(v ^ prev)
				}
				prev = v
			}
		}
	}
	photo := make([]bool, cw*ch)
	for y := 0; y < ch; y++ {
		for x := 0; x < cw; x++ {
			photo[y*cw+x] = grey[y*cw+x] > 16 || isPhoto(cells, cw, ch, x, y)
		}
	}
	for y := 0; y < ch; y += lv.h {
		for x := 0; x < cw; x += lv.w {
			sum, n := 0, 0
			for j := y; j < min(y+lv.h, ch); j++ {
				for i := x; i < min(x+lv.w, cw); i++ {
					if photo[j*cw+i] {
						sum += cells[j*cw+i].black
						n++
					}
				}
			}
			if n == 0 {
				continue
			}
			tone := (sum + n*lv.step/2) / (n * lv.step) * lv.step
			for j := y; j < min(y+lv.h, ch); j++ {
				for i := x; i < min(x+lv.w, cw); i++ {
					if !photo[j*cw+i] {
						continue
					}
					for r := 0; r < 8; r++ {
						var v byte
						for b := 0; b < 8; b++ {
							v <<= 1
							if int(dots[r][b]) < tone {
								v |= 1
							}
						}
						dst[(j*8+r)*line+i] = v
					}
				}
			}
		}
	}
	return dst
}

func compressBands(page []byte, line int) (bands [][]byte, size int) {
	for start := 0; start < len(page); start += bandLines * line {
		b := compressBand(page[start:min(start+bandLines*line, len(page))], line)
		bands = append(bands, b)
		size += len(b)
	}
	return
}

// compressPage returns strips that fit in the printer's memory.
func compressPage(pg *page) ([][]byte, int, int) {
	bands, size := compressBands(pg.bits, pg.line)
	level := 0
	for size > maxPageBytes && level < screenLevels {
		level++
		bands, size = compressBands(screenPage(pg.bits, pg.grey, pg.line, level), pg.line)
	}
	return bands, size, level
}
