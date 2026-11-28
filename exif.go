package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"strings"
	"time"
)

type ifdEntry struct {
	typ  uint16
	long uint32 // raw value field (LONG values / offsets)
	data []byte // ASCII payload
}

type tiffReader struct {
	b []byte
	o binary.ByteOrder
}

func (r tiffReader) ifd(off uint32) map[uint16]ifdEntry {
	m := map[uint16]ifdEntry{}
	if uint64(off)+2 > uint64(len(r.b)) {
		return m
	}
	n := int(r.o.Uint16(r.b[off:]))
	for i := 0; i < n; i++ {
		p := uint64(off) + 2 + uint64(i)*12
		if p+12 > uint64(len(r.b)) {
			break
		}
		e := r.b[p : p+12]
		ent := ifdEntry{typ: r.o.Uint16(e[2:]), long: r.o.Uint32(e[8:])}
		if cnt := r.o.Uint32(e[4:]); ent.typ == 2 { // ASCII
			if cnt <= 4 {
				ent.data = e[8 : 8+cnt]
			} else if uint64(ent.long)+uint64(cnt) <= uint64(len(r.b)) {
				ent.data = r.b[ent.long : ent.long+cnt]
			}
		}
		m[r.o.Uint16(e)] = ent
	}
	return m
}

func ascii(m map[uint16]ifdEntry, tag uint16) string {
	d := m[tag].data
	if i := bytes.IndexByte(d, 0); i >= 0 {
		d = d[:i]
	}
	return strings.TrimSpace(string(d))
}

// parseExif extracts the best date from a TIFF/EXIF block.
func parseExif(b []byte) (time.Time, string, error) {
	if len(b) < 8 {
		return time.Time{}, "", errNoDate
	}
	var o binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		o = binary.LittleEndian
	case "MM":
		o = binary.BigEndian
	default:
		return time.Time{}, "", errNoDate
	}
	if o.Uint16(b[2:]) != 42 {
		return time.Time{}, "", errNoDate
	}
	r := tiffReader{b, o}
	ifd0 := r.ifd(o.Uint32(b[4:]))
	var exif map[uint16]ifdEntry
	if e, ok := ifd0[0x8769]; ok {
		exif = r.ifd(e.long)
	}
	cands := []struct {
		name    string
		m       map[uint16]ifdEntry
		tag     uint16
		offsetT uint16
	}{
		{"DateTimeOriginal", exif, 0x9003, 0x9011},
		{"DateTimeDigitized", exif, 0x9004, 0x9012},
		{"DateTime", ifd0, 0x0132, 0x9010},
	}
	for _, c := range cands {
		s := ascii(c.m, c.tag)
		if s == "" {
			continue
		}
		loc := naiveLoc
		if off, err := time.Parse("-07:00", ascii(exif, c.offsetT)); err == nil {
			_, secs := off.Zone()
			loc = time.FixedZone("", secs)
		}
		t, err := time.ParseInLocation("2006:01:02 15:04:05", s, loc)
		if err != nil {
			continue // blank or zeroed dates such as 0000:00:00 00:00:00
		}
		return t, "EXIF " + c.name, nil
	}
	return time.Time{}, "", errNoDate
}

func jpegDate(f *os.File, _ int64) (time.Time, string, error) {
	br := bufio.NewReader(f)
	var soi [2]byte
	if _, err := io.ReadFull(br, soi[:]); err != nil {
		return time.Time{}, "", err
	}
	for {
		b, err := br.ReadByte()
		if err != nil {
			return time.Time{}, "", errNoDate
		}
		if b != 0xFF {
			return time.Time{}, "", errNoDate // lost sync; malformed
		}
		m, err := br.ReadByte()
		for err == nil && m == 0xFF { // fill bytes
			m, err = br.ReadByte()
		}
		if err != nil || m == 0xDA || m == 0xD9 { // start of scan / EOI
			return time.Time{}, "", errNoDate
		}
		if m == 0x01 || (m >= 0xD0 && m <= 0xD7) { // markers without a length
			continue
		}
		var lb [2]byte
		if _, err := io.ReadFull(br, lb[:]); err != nil {
			return time.Time{}, "", errNoDate
		}
		l := int(binary.BigEndian.Uint16(lb[:])) - 2
		if l < 0 {
			return time.Time{}, "", errNoDate
		}
		if m != 0xE1 {
			if _, err := br.Discard(l); err != nil {
				return time.Time{}, "", errNoDate
			}
			continue
		}
		buf := make([]byte, l)
		if _, err := io.ReadFull(br, buf); err != nil {
			return time.Time{}, "", errNoDate
		}
		if bytes.HasPrefix(buf, []byte("Exif\x00\x00")) {
			if t, src, err := parseExif(buf[6:]); err == nil {
				return t, src, nil
			}
		}
	}
}
