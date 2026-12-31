package main

import "math/bits"

// Hi-SCoA compression, ported from ../src/hiscoa-compress.c (Alexey Galakhov, GPLv3).

type bitWriter struct {
	buf []byte
	acc uint32
	n   uint
}

func (w *bitWriter) push(v uint32, count uint) {
	for i := count; i > 0; i-- {
		w.acc = w.acc<<1 | (v>>(i-1))&1
		if w.n++; w.n == 8 {
			w.buf = append(w.buf, byte(w.acc)^0x43)
			w.acc, w.n = 0, 0
		}
	}
}

func matchLen(in []byte, pos, diff, line int) int {
	if pos < diff {
		return 0
	}
	p := pos
	for in[p] == in[p-diff] {
		p++
		if p >= len(in) || p >= pos+512+127 || p%line == 0 {
			break
		}
	}
	return p - pos
}

// Offsets sent to the printer in hiscoaParams must agree with these.
var hiscoaParams = []byte{1, 4, 1, 1, 0, 0xF9, 0, 0}

func compressBand(in []byte, line int) []byte {
	w := &bitWriter{buf: make([]byte, 0, len(in)/2)}
	origin := [6]int{line, 0, line - 7, 1, 0, 4}
	var recent [16]byte
	nrecent := 0
	for pos := 0; pos < len(in); {
		best, cmd := 0, 0
		for c, o := range origin {
			if o != 0 {
				if l := matchLen(in, pos, o, line); l > best {
					best, cmd = l, c
				}
			}
		}
		if best > 1 {
			l := uint32(best)
			if l > 127 {
				v := l / 128
				nb := uint(bits.Len32(v) - 1)
				w.push(0xFC, 8)
				w.push(uint32(nb), 2)
				w.push(^v, nb)
				l %= 128
			}
			w.push(0xFFFFFFFE, uint(cmd)+1)
			if cmd == 2 {
				w.push(0, 1)
			}
			switch l {
			case 0:
				w.push(0x3F, 6)
			case 1:
				w.push(0, 2)
			case 2:
				w.push(3, 3)
			case 3:
				w.push(2, 3)
			default:
				nb := uint(bits.Len32(l) - 1)
				w.push(0xFFFFFFFE, nb)
				w.push(^l, nb)
			}
			if cmd == 2 {
				origin[0], origin[2] = origin[2], origin[0]
			}
			if cmd == 5 {
				origin[3], origin[5] = origin[5], origin[3]
			}
			pos += best
			continue
		}
		b := in[pos]
		pos++
		found := -1
		for i := 0; i < nrecent; i++ {
			if recent[i] == b {
				found = i
				break
			}
		}
		if found >= 0 {
			copy(recent[1:found+1], recent[:found])
			recent[0] = b
			w.push(0x20|uint32(15-found), 6)
			continue
		}
		if nrecent < 16 {
			nrecent++
		}
		copy(recent[1:nrecent], recent[:nrecent-1])
		recent[0] = b
		if b == 0 {
			w.push(0xFD, 8)
		} else {
			w.push(0xD00|uint32(b), 12)
		}
	}
	w.push(0xFE, 8)
	w.push(0, 2)
	w.push(0xFFFFFFFF, uint(32-(len(w.buf)*8+int(w.n))%32))
	return w.buf
}
