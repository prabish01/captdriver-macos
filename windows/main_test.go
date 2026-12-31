package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"math/rand"
	"os"
	"testing"
	"time"
)

func testPrinter(f *fakeLink) *printer {
	return &printer{ctx: context.Background(), l: f, tick: time.Millisecond, notify: func(string) {}}
}

func printFile(p *printer, data []byte) error {
	if err := p.beginJob(); err != nil {
		return err
	}
	if err := readPages(bytes.NewReader(data), p.printPage); err != nil {
		return err
	}
	return p.endJob()
}

func noisePage() []byte {
	b := append([]byte("UNIRAST\x00"), 0, 0, 0, 1)
	h := make([]byte, 32)
	h[0] = 8
	binary.BigEndian.PutUint32(h[12:], 4960)
	binary.BigEndian.PutUint32(h[16:], 7016)
	binary.BigEndian.PutUint32(h[20:], 600)
	b = append(b, h...)
	r := rand.New(rand.NewSource(1))
	for y := 0; y < 7016; y++ {
		b = append(b, 0)
		for x := 0; x < 4960; x += 124 {
			b = append(b, 257-124)
			for i := 0; i < 124; i++ {
				b = append(b, byte(r.Intn(256)))
			}
		}
	}
	return b
}

// The worst possible picture must still fit in the printer's memory.
func TestNoiseFits(t *testing.T) {
	f := &fakeLink{sheets: -1}
	if err := printFile(testPrinter(f), noisePage()); err != nil {
		t.Fatal(err)
	}
	if f.done != 1 || f.overflow {
		t.Fatalf("pages %d, overflow %v", f.done, f.overflow)
	}
}

func TestPaperRunsOut(t *testing.T)       { testPaper(t, 12) }
func TestPaperLoadedQuickly(t *testing.T) { testPaper(t, 0) }

func testPaper(t *testing.T, patience int) {
	f := &fakeLink{sheets: 1, patience: patience}
	blank := append([]byte("UNIRAST\x00"), 0, 0, 0, 0)
	for i := 0; i < 2; i++ {
		h := make([]byte, 32)
		h[0] = 8
		binary.BigEndian.PutUint32(h[12:], 4960)
		binary.BigEndian.PutUint32(h[16:], 7016)
		binary.BigEndian.PutUint32(h[20:], 600)
		blank = append(blank, h...)
		for y := 0; y < 7016; y += 256 {
			blank = append(blank, 255, 0x80)
		}
	}
	if err := printFile(testPrinter(f), blank); err != nil {
		t.Fatal(err)
	}
	if f.done != 2 {
		t.Fatalf("printed %d of 2 pages", f.done)
	}
}

func TestDamagedFiles(t *testing.T) {
	n := noisePage()
	for name, b := range map[string][]byte{"junk": []byte("hello"), "empty": nil, "cut": n[:len(n)/2], "no pages": n[:12]} {
		if err := readPages(bytes.NewReader(b), func(*page) error { return nil }); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// CAPT_IN=file.urf CAPT_OUT=file.capt go test -run TestFile
func TestFile(t *testing.T) {
	in := os.Getenv("CAPT_IN")
	if in == "" {
		t.Skip()
	}
	data, err := os.ReadFile(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(os.Getenv("CAPT_OUT"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	f := &fakeLink{sheets: -1, rec: out}
	if err := printFile(testPrinter(f), data); err != nil {
		t.Fatal(err)
	}
	t.Log("pages", f.done, "overflow", f.overflow)
}
