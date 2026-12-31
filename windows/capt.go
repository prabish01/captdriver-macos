package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// Canon CAPT protocol for the LBP2900, ported from ../src/prn_lbp2900.c,
// ../src/capt-command.c and ../src/capt-status.c (GPLv3).

// link is a two-way connection to the printer.
type link interface {
	Write(p []byte) error
	// Read returns the next packet, or an error after the timeout.
	Read(timeout time.Duration) ([]byte, error)
	Close() error
}

const (
	cmdStatus   = 0xE0A0
	cmdXStatus  = 0xA0A8
	cmdIdent    = 0xA1A1
	cmdJobBegin = 0xA2A0
	cmdStart0   = 0xA3A2
	cmdData     = 0xC0A0
	cmdDataEnd  = 0xC0A4
	cmdParms    = 0xD0A9
	cmdFire     = 0xE0A7
	cmdJobEnd   = 0xE0A9
	cmdJobSetup = 0xE1A1
	cmdGPIO     = 0xE1A2
)

var errNoPaper = errors.New("the printer is out of paper")

type printer struct {
	ctx    context.Context
	l      link
	st     [64]byte // last status, short replies keep the older tail
	job    uint16
	tick   time.Duration // one "second"; tests make it shorter
	notify func(reason string)
}

func le16(b []byte) uint16 { return binary.LittleEndian.Uint16(b) }

func packet(cmd uint16, payload []byte) []byte {
	b := make([]byte, 4, 4+len(payload))
	binary.LittleEndian.PutUint16(b, cmd)
	binary.LittleEndian.PutUint16(b[2:], uint16(len(payload)+4))
	return append(b, payload...)
}

func (p *printer) sleep(n int) error {
	t := time.NewTimer(time.Duration(n) * p.tick)
	defer t.Stop()
	select {
	case <-p.ctx.Done():
		return p.ctx.Err()
	case <-t.C:
		return nil
	}
}

func bcd(v uint16) int {
	return int(v>>12)*1000 + int(v>>8&15)*100 + int(v>>4&15)*10 + int(v&15)
}

func (p *printer) call(cmd uint16, payload []byte) ([]byte, error) {
	if err := p.l.Write(packet(cmd, payload)); err != nil {
		return nil, fmt.Errorf("cannot send to printer: %w", err)
	}
	var r []byte
	for {
		b, err := p.l.Read(15 * time.Second)
		if err != nil {
			return nil, fmt.Errorf("no reply from printer: %w", err)
		}
		r = append(r, b...)
		if len(r) < 4 {
			continue
		}
		if le16(r) != cmd {
			return nil, fmt.Errorf("bad reply from printer: % X", r[:4])
		}
		// some models send the size as BCD
		if n := le16(r[2:]); len(r) >= int(n) || len(r) == bcd(n) {
			return r[4:], nil
		}
	}
}

func (p *printer) status() error {
	r, err := p.call(cmdStatus, nil)
	if err != nil {
		return err
	}
	copy(p.st[:], r)
	if p.bit(0, 8) {
		if r, err = p.call(cmdXStatus, nil); err != nil {
			return err
		}
		copy(p.st[:], r)
	}
	return nil
}

func (p *printer) bit(at, n int) bool { return le16(p.st[at:])>>n&1 == 1 }
func (p *printer) noPaper() bool      { return p.bit(0, 1) || p.bit(8, 14) }
func (p *printer) running() bool      { return p.bit(8, 2) || p.bit(8, 7) }
func (p *printer) decoding() uint16   { return le16(p.st[14:]) }
func (p *printer) printing() uint16   { return le16(p.st[16:]) }
func (p *printer) out() uint16        { return le16(p.st[18:]) }
func (p *printer) completed() uint16  { return le16(p.st[20:]) }
func (p *printer) received() uint16   { return le16(p.st[34:]) }

// until polls the status once a second until ok, for at most limit seconds.
func (p *printer) until(what string, limit int, ok func() bool) error {
	for i := 0; ; i++ {
		if err := p.status(); err != nil {
			return err
		}
		if ok() {
			return nil
		}
		if i >= limit {
			return fmt.Errorf("the printer stopped responding (%s)", what)
		}
		if err := p.sleep(1); err != nil {
			return err
		}
	}
}

func (p *printer) ready() error {
	return p.until("busy", 120, func() bool { return !p.bit(0, 7) })
}

func (p *printer) jobSetup(kind byte, page uint16) error {
	b := make([]byte, 72)
	binary.LittleEndian.PutUint16(b[4:], page)
	b[16], b[17] = kind, 1
	binary.LittleEndian.PutUint16(b[18:], p.job)
	copy(b[20:], []byte{0xC4, 0xFF, 0x88, 0xFF})
	t := time.Now()
	binary.LittleEndian.PutUint16(b[24:], uint16(t.Year()-1900))
	copy(b[26:], []byte{byte(t.Month()) - 1, byte(t.Day()), byte(t.Hour()), byte(t.Minute()), byte(t.Second()), 1})
	_, err := p.call(cmdJobSetup, b)
	return err
}

func (p *printer) steps(fs ...func() error) error {
	for _, f := range fs {
		if err := f(); err != nil {
			return err
		}
	}
	return nil
}

func (p *printer) do(cmd uint16, payload []byte) func() error {
	return func() error { _, err := p.call(cmd, payload); return err }
}

func (p *printer) beginJob() error {
	return p.steps(
		p.do(cmdIdent, nil),
		func() error { return p.sleep(1) },
		p.status,
		p.do(cmdStart0, nil),
		func() error {
			r, err := p.call(cmdJobBegin, []byte{0, 0, 0x1E, 0, 0, 0, 0, 0})
			if err == nil && len(r) >= 4 {
				p.job = le16(r[2:])
			}
			return err
		},
		p.do(cmdGPIO, append([]byte{0x13}, make([]byte, 15)...)),
		p.ready,
		func() error { return p.jobSetup(1, 0) },
		p.ready,
	)
}

func (p *printer) endJob() error {
	// With an empty tray the printer may never report the last page as
	// completed, so do not hold up everybody else's jobs for long.
	idle := 0
	err := p.until("finishing", 90, func() bool {
		if p.noPaper() && !p.running() && p.printing() == p.decoding() {
			idle++
		} else {
			idle = 0
		}
		return p.completed() == p.decoding() || idle > 10
	})
	if err != nil {
		return err
	}
	return p.steps(
		func() error { return p.jobSetup(4, p.completed()) },
		p.do(cmdJobEnd, binary.LittleEndian.AppendUint16(nil, p.job)))
}

// abort returns the printer to idle after an error or a cancelled job.
func (p *printer) abort() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p.ctx = ctx
	_ = p.steps(p.status,
		p.do(cmdGPIO, make([]byte, 12)),
		func() error { return p.jobSetup(4, p.completed()) },
		p.do(cmdJobEnd, binary.LittleEndian.AppendUint16(nil, p.job)))
}

var uninitialised = []uint16{0xE0A3, 0xE0A2, 0xE0A4}

func (p *printer) printPage(pg *page) error {
	bands, size, _ := compressPage(pg)
	if size > maxPageBytes {
		return errors.New("the page is too complex for the printer's memory")
	}
	if err := p.status(); err != nil {
		return err
	}
	if p.bit(0, 5) || p.bit(0, 4) {
		for _, c := range uninitialised {
			if _, err := p.call(c, nil); err != nil {
				return err
			}
		}
		if err := p.steps(p.ready,
			p.do(0xE0A5, []byte{0xEE, 0xDB, 0xEA, 0xAD, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}),
			p.ready); err != nil {
			return err
		}
	}
	if err := p.until("memory full", 300, func() bool { return !p.bit(0, 2) }); err != nil {
		return err
	}

	pp := []byte{0, 0, 0x30, 0x2A, 2, 0, 0, 0, 0, 0x1C, 0x1C, 0x1C, 0, 0x11, 4, 0, 1, 1, 2, 0, 0, 0}
	for _, v := range []int{marginPt, marginPt, pg.line, pg.height, pg.width, pg.height} {
		pp = binary.LittleEndian.AppendUint16(pp, uint16(v))
	}
	pp = append(pp, 0, 0, 1, 0, 0, 0)
	var multi []byte
	multi = append(multi, packet(0xD0A0, pp)...)
	multi = append(multi, packet(0xD0A4, hiscoaParams)...)
	multi = append(multi, packet(0xD0A1, nil)...)
	multi = append(multi, packet(0xD0A2, nil)...)
	if err := p.l.Write(packet(cmdParms, multi)); err != nil {
		return err
	}
	for i, b := range bands {
		if i%16 == 15 {
			if err := p.ready(); err != nil {
				return err
			}
		}
		if err := p.l.Write(packet(cmdData, b)); err != nil {
			return err
		}
	}
	if err := p.l.Write(packet(cmdDataEnd, nil)); err != nil {
		return err
	}

	if err := p.sleep(1); err != nil {
		return err
	}
	if err := p.until("receiving", 120, func() bool { return p.received() == p.decoding() }); err != nil {
		return err
	}
	n := p.decoding()
	fire := func() error {
		return p.steps(p.do(cmdFire, binary.LittleEndian.AppendUint16(nil, n)), p.ready,
			func() error { return p.jobSetup(6, n) })
	}
	if err := p.steps(func() error { return p.jobSetup(2, n) }, p.ready, fire); err != nil {
		return err
	}

	idle := 0 // paper was loaded just after we asked to print: ask again
	for waited := 0; ; waited++ {
		if err := p.status(); err != nil {
			return err
		}
		if p.out() == n {
			return nil
		}
		if p.noPaper() && !p.running() {
			if p.printing() == n {
				return nil // the last sheet went through, the tray is now empty
			}
			// The printer already holds this page. Sending it again would stack
			// two copies in its memory, so wait for paper and print the held one.
			p.notify("media-empty")
			err := p.steps(
				p.do(cmdGPIO, []byte{0, 0, 1, 2, 1, 0, 0, 0, 0, 0, 1, 0}),
				func() error {
					if err := p.until("paper", 1800, func() bool { return p.bit(8, 5) || !p.noPaper() }); err != nil {
						if p.ctx.Err() != nil {
							return err
						}
						return errNoPaper
					}
					return nil
				},
				p.do(cmdGPIO, make([]byte, 12)),
				func() error { return p.sleep(2) },
				p.status)
			if err != nil {
				return err
			}
			p.notify("")
			waited = 0
			if p.printing() != n {
				if err := p.steps(p.ready, fire); err != nil {
					return err
				}
			}
			continue
		}
		if idle++; p.running() || p.noPaper() || p.printing() == n {
			idle = 0
		} else if idle == 20 {
			if err := p.steps(p.ready, fire); err != nil {
				return err
			}
		}
		if waited > 180 {
			return errors.New("the printer stopped responding (printing)")
		}
		if err := p.sleep(1); err != nil {
			return err
		}
	}
}
