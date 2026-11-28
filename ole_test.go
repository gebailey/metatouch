package main

import (
	"encoding/binary"
	"os"
	"testing"
	"time"
	"unicode/utf16"
)

func oleProps(create, save time.Time) []byte {
	le := binary.LittleEndian
	ft := func(t time.Time) uint64 {
		if t.IsZero() {
			return 0
		}
		return uint64(t.Unix()+11644473600) * 10000000
	}
	b := make([]byte, 48+8+16+24)
	le.PutUint16(b, 0xFFFE)
	le.PutUint32(b[24:], 1)
	le.PutUint32(b[44:], 48)
	le.PutUint32(b[48:], uint32(len(b)-48))
	le.PutUint32(b[52:], 2)
	le.PutUint32(b[56:], olePropCreate)
	le.PutUint32(b[60:], 24)
	le.PutUint32(b[64:], olePropLastSave)
	le.PutUint32(b[68:], 36)
	le.PutUint32(b[72:], oleVTFiletime)
	le.PutUint64(b[76:], ft(create))
	le.PutUint32(b[84:], oleVTFiletime)
	le.PutUint64(b[88:], ft(save))
	return b
}

func dirEntry(name string, typ byte, start, size uint32) []byte {
	e := make([]byte, 128)
	u := utf16.Encode([]rune(name))
	for i, c := range u {
		binary.LittleEndian.PutUint16(e[2*i:], c)
	}
	binary.LittleEndian.PutUint16(e[64:], uint16(2*len(u)+2))
	e[66] = typ
	binary.LittleEndian.PutUint32(e[116:], start)
	binary.LittleEndian.PutUint32(e[120:], size)
	return e
}

// buildOLE makes a minimal v3 compound file. With mini=true the property
// stream lives in the mini stream, otherwise in a regular sector.
func buildOLE(props []byte, mini bool) []byte {
	le := binary.LittleEndian
	const end, fatSect = 0xFFFFFFFE, 0xFFFFFFFD
	h := make([]byte, 512)
	copy(h, oleMagic)
	le.PutUint16(h[0x1c:], 0xFFFE)
	le.PutUint16(h[0x1e:], 9)
	le.PutUint16(h[0x20:], 6)
	le.PutUint32(h[0x2c:], 1) // one FAT sector
	le.PutUint32(h[0x30:], 1) // directory at sector 1
	le.PutUint32(h[0x38:], 4096)
	le.PutUint32(h[0x3c:], end)
	le.PutUint32(h[0x44:], end)
	for i := 0; i < 109; i++ {
		le.PutUint32(h[0x4c+4*i:], 0xFFFFFFFF)
	}
	le.PutUint32(h[0x4c:], 0) // FAT is sector 0

	sectors := make([][]byte, 5)
	for i := range sectors {
		sectors[i] = make([]byte, 512)
	}
	fat := make([]uint32, 128)
	for i := range fat {
		fat[i] = 0xFFFFFFFF
	}
	fat[0], fat[1] = fatSect, end
	var dir []byte
	if mini {
		// sector 2: mini stream container, 3: mini FAT
		le.PutUint32(h[0x3c:], 3)
		le.PutUint32(h[0x40:], 1)
		fat[2], fat[3] = end, end
		msz := (len(props) + 63) &^ 63
		copy(sectors[2], props)
		mf := make([]uint32, 128)
		for i := range mf {
			mf[i] = 0xFFFFFFFF
		}
		for i := 0; i < msz/64; i++ {
			mf[i] = uint32(i + 1)
		}
		mf[msz/64-1] = end
		for i, v := range mf {
			le.PutUint32(sectors[3][4*i:], v)
		}
		dir = append(dir, dirEntry("Root Entry", 5, 2, 512)...)
		dir = append(dir, dirEntry("\x05SummaryInformation", 2, 0, uint32(len(props)))...)
	} else {
		le.PutUint32(h[0x38:], 16)
		fat[2] = end
		copy(sectors[2], props)
		dir = append(dir, dirEntry("Root Entry", 5, end, 0)...)
		dir = append(dir, dirEntry("\x05SummaryInformation", 2, 2, uint32(len(props)))...)
	}
	copy(sectors[1], dir)
	for i, v := range fat {
		le.PutUint32(sectors[0][4*i:], v)
	}
	out := h
	for _, s := range sectors[:4] {
		out = append(out, s...)
	}
	return out
}

func TestOLE(t *testing.T) {
	create := time.Date(2006, 11, 17, 19, 44, 0, 0, time.UTC)
	save := time.Date(2006, 11, 17, 19, 48, 0, 0, time.UTC)
	for _, mini := range []bool{false, true} {
		check(t, tmpFile(t, "a.doc", buildOLE(oleProps(create, save), mini)), save)
		check(t, tmpFile(t, "b.doc", buildOLE(oleProps(create, time.Time{}), mini)), create)
	}
}

func TestOLENoDate(t *testing.T) {
	p := tmpFile(t, "c.doc", buildOLE(oleProps(time.Time{}, time.Time{}), false))
	f := mustOpen(t, p)
	defer f.Close()
	if _, _, err := oleDate(f, int64(len(buildOLE(oleProps(time.Time{}, time.Time{}), false)))); err != errNoDate {
		t.Fatalf("got %v, want errNoDate", err)
	}
	// Truncated and garbage input must not panic.
	data := buildOLE(oleProps(time.Now(), time.Now()), true)
	for n := 0; n < len(data); n += 97 {
		f := mustOpen(t, tmpFile(t, "t.doc", data[:n]))
		oleDate(f, int64(n))
		f.Close()
	}
}

func mustOpen(t *testing.T, p string) *os.File {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	return f
}
