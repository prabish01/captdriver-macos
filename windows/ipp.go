package main

import (
	"encoding/binary"
	"errors"
	"io"
)

// Minimal IPP (RFC 8010) encoding.

const (
	tagOperation = 1
	tagJob       = 2
	tagEnd       = 3
	tagPrinter   = 4
	tagUnsup     = 5

	tInt      = 0x21
	tBool     = 0x22
	tEnum     = 0x23
	tDate     = 0x31
	tRes      = 0x32
	tRange    = 0x33
	tBegin    = 0x34
	tEndCol   = 0x37
	tText     = 0x41
	tName     = 0x42
	tKeyword  = 0x44
	tURI      = 0x45
	tScheme   = 0x46
	tCharset  = 0x47
	tLang     = 0x48
	tMime     = 0x49
	tMember   = 0x4A
	tOctets   = 0x30
	tNoValue  = 0x13
	maxHeader = 1 << 20
)

type attr struct {
	name string
	vals []value
}

type value struct {
	tag byte
	b   []byte
	col []attr
}

func strs(name string, tag byte, vs ...string) attr {
	a := attr{name: name}
	for _, v := range vs {
		a.vals = append(a.vals, value{tag: tag, b: []byte(v)})
	}
	return a
}

func i32(v int) []byte { return binary.BigEndian.AppendUint32(nil, uint32(int32(v))) }

func ints(name string, tag byte, vs ...int) attr {
	a := attr{name: name}
	for _, v := range vs {
		a.vals = append(a.vals, value{tag: tag, b: i32(v)})
	}
	return a
}

func boolean(name string, v bool) attr {
	b := []byte{0}
	if v {
		b[0] = 1
	}
	return attr{name, []value{{tag: tBool, b: b}}}
}

func rng(name string, lo, hi int) attr {
	return attr{name, []value{{tag: tRange, b: append(i32(lo), i32(hi)...)}}}
}

func res(name string, dpi int) attr {
	return attr{name, []value{{tag: tRes, b: append(append(i32(dpi), i32(dpi)...), 3)}}}
}

func cols(name string, cs ...[]attr) attr {
	a := attr{name: name}
	for _, c := range cs {
		a.vals = append(a.vals, value{tag: tBegin, col: c})
	}
	return a
}

type msg struct {
	out []byte
}

func (m *msg) raw(tag byte, name string, b []byte) {
	m.out = append(m.out, tag)
	m.out = binary.BigEndian.AppendUint16(m.out, uint16(len(name)))
	m.out = append(m.out, name...)
	m.out = binary.BigEndian.AppendUint16(m.out, uint16(len(b)))
	m.out = append(m.out, b...)
}

func (m *msg) val(name string, v value) {
	if v.tag != tBegin {
		m.raw(v.tag, name, v.b)
		return
	}
	m.raw(tBegin, name, nil)
	for _, a := range v.col {
		m.raw(tMember, "", []byte(a.name))
		for _, x := range a.vals {
			m.val("", x)
		}
	}
	m.raw(tEndCol, "", nil)
}

func (m *msg) add(as ...attr) {
	for _, a := range as {
		for i, v := range a.vals {
			if i == 0 {
				m.val(a.name, v)
			} else {
				m.val("", v)
			}
		}
	}
}

type request struct {
	major, minor byte
	op           uint16
	id           uint32
	attrs        map[string][]value
}

func (r *request) str(name string) string {
	if v := r.attrs[name]; len(v) > 0 {
		return string(v[0].b)
	}
	return ""
}

func (r *request) int(name string, def int) int {
	if v := r.attrs[name]; len(v) > 0 && len(v[0].b) == 4 {
		return int(int32(binary.BigEndian.Uint32(v[0].b)))
	}
	return def
}

func readRequest(in io.Reader) (*request, error) {
	total := 0
	read := func(n int) ([]byte, error) {
		if total += n; total > maxHeader {
			return nil, errors.New("request header too large")
		}
		b := make([]byte, n)
		_, err := io.ReadFull(in, b)
		return b, err
	}
	h, err := read(8)
	if err != nil {
		return nil, err
	}
	r := &request{h[0], h[1], binary.BigEndian.Uint16(h[2:]), binary.BigEndian.Uint32(h[4:]), map[string][]value{}}
	last, depth := "", 0
	for {
		t, err := read(1)
		if err != nil {
			return nil, err
		}
		if t[0] == tagEnd {
			return r, nil
		}
		if t[0] < 0x10 {
			last = ""
			continue
		}
		field := func() ([]byte, error) {
			l, err := read(2)
			if err != nil {
				return nil, err
			}
			return read(int(binary.BigEndian.Uint16(l)))
		}
		name, err := field()
		if err != nil {
			return nil, err
		}
		v, err := field()
		if err != nil {
			return nil, err
		}
		switch {
		case t[0] == tBegin:
			depth++
		case t[0] == tEndCol:
			depth--
			continue
		}
		if depth > 0 && len(name) == 0 {
			continue // collection members are not needed
		}
		if len(name) > 0 {
			last = string(name)
		}
		r.attrs[last] = append(r.attrs[last], value{tag: t[0], b: v})
	}
}
