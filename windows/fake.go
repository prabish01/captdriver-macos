package main

import (
	"encoding/binary"
	"errors"
	"io"
	"sync"
	"time"
)

// fakeLink behaves like an LBP2900 and records what it is sent. It is used by
// the tests and by "-fake file", so the program can be tried without a printer.
type fakeLink struct {
	mu       sync.Mutex
	rec      io.Writer
	in       []byte
	replies  [][]byte
	dec      uint16
	done     uint16
	sheets   int // -1 = never runs out
	held     int // bytes of the current page
	overflow bool
	waits    int
	patience int // status checks until somebody loads paper
	fired    bool
}

func (f *fakeLink) reply(cmd uint16, b []byte) {
	r := packet(cmd, b)
	f.replies = append(f.replies, r[:min(6, len(r))])
	if len(r) > 6 {
		f.replies = append(f.replies, r[6:])
	}
}

func (f *fakeLink) Write(p []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rec != nil {
		if _, err := f.rec.Write(p); err != nil {
			return err
		}
	}
	f.in = append(f.in, p...)
	for len(f.in) >= 4 && len(f.in) >= int(le16(f.in[2:])) {
		cmd, n := le16(f.in), int(le16(f.in[2:]))
		f.in = f.in[n:]
		empty := f.sheets == 0
		if empty && f.fired {
			if f.waits++; f.waits > f.patience { // somebody loads paper
				f.sheets, empty, f.fired = 1, false, false
			}
		}
		switch cmd {
		case cmdData:
			if f.held += n - 4; f.held > 2000*1024 {
				f.overflow = true
			}
		case cmdDataEnd:
			f.dec++
			f.held = 0
		case cmdParms:
		case cmdStatus:
			s := uint16(0x8B00)
			if empty {
				s |= 2
			}
			f.reply(cmd, binary.LittleEndian.AppendUint16(nil, s))
		case cmdXStatus:
			x := make([]byte, 52)
			x[1], x[10] = 0x8A, 0x80
			if empty {
				x[0] = 2
			}
			for i, v := range []uint16{f.dec, f.done, f.done, f.done} {
				binary.LittleEndian.PutUint16(x[14+2*i:], v)
			}
			binary.LittleEndian.PutUint16(x[34:], f.dec)
			f.reply(cmd, x)
		case cmdFire:
			f.fired = empty
			if !empty {
				f.done = f.dec
				if f.sheets > 0 {
					f.sheets--
				}
				f.waits = 0
			}
			f.reply(cmd, []byte{0, 0})
		case cmdJobBegin:
			f.reply(cmd, []byte{0, 0, 1, 0})
		default:
			f.reply(cmd, []byte{0, 0})
		}
	}
	return nil
}

func (f *fakeLink) Read(time.Duration) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.replies) == 0 {
		return nil, errors.New("timeout")
	}
	r := f.replies[0]
	f.replies = f.replies[1:]
	return r, nil
}

func (f *fakeLink) Close() error { return nil }
