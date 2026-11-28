package main

import (
	"encoding/binary"
	"os"
	"time"
	"unicode/utf16"
)

// OLE2 / Compound File Binary (legacy .doc, .xls, .ppt, .msi): the dates live
// in the "\x05SummaryInformation" property set stream.

const (
	oleMaxStream = 16 << 20
	oleEndChain  = 0xFFFFFFFE
	oleMaxSector = 0xFFFFFFFA

	olePropCreate   = 12 // PIDSI_CREATE_DTM
	olePropLastSave = 13 // PIDSI_LASTSAVE_DTM
	oleVTFiletime   = 64
)

var oleMagic = "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"

type oleFile struct {
	f          *os.File
	size       int64
	secSize    int64
	miniSize   int64
	cutoff     uint32
	fat        []uint32
	miniFat    []uint32
	miniStream []byte
}

func (o *oleFile) sector(id uint32) ([]byte, bool) {
	off := (int64(id) + 1) * o.secSize
	if id >= oleMaxSector || off+o.secSize > o.size {
		return nil, false
	}
	b := make([]byte, o.secSize)
	if n, _ := o.f.ReadAt(b, off); n < len(b) {
		return nil, false
	}
	return b, true
}

// chain follows a FAT chain from start, reading at most limit bytes.
func (o *oleFile) chain(start uint32, limit int64) []byte {
	var out []byte
	for id, n := start, int64(0); id < oleMaxSector && int64(len(out)) < limit; id = o.fat[min(int(id), len(o.fat)-1)] {
		if int(id) >= len(o.fat) || n > o.size/o.secSize {
			break
		}
		s, ok := o.sector(id)
		if !ok {
			break
		}
		out = append(out, s...)
		n++
	}
	return out
}

func (o *oleFile) miniChain(start uint32, size int64) []byte {
	var out []byte
	for id, n := start, int64(0); id < oleMaxSector && int64(len(out)) < size; n++ {
		off := int64(id) * o.miniSize
		if int(id) >= len(o.miniFat) || off+o.miniSize > int64(len(o.miniStream)) || n > int64(len(o.miniFat)) {
			break
		}
		out = append(out, o.miniStream[off:off+o.miniSize]...)
		id = o.miniFat[id]
	}
	return out
}

func oleDate(f *os.File, size int64) (time.Time, string, error) {
	var h [512]byte
	if n, _ := f.ReadAt(h[:], 0); n < 512 || string(h[:8]) != oleMagic {
		return time.Time{}, "", errNoDate
	}
	le := binary.LittleEndian
	shift, mshift := le.Uint16(h[0x1e:]), le.Uint16(h[0x20:])
	if shift < 7 || shift > 16 || mshift > shift {
		return time.Time{}, "", errNoDate
	}
	o := &oleFile{f: f, size: size, secSize: 1 << shift, miniSize: 1 << mshift, cutoff: le.Uint32(h[0x38:])}

	// FAT sector list: 109 entries in the header, the rest via DIFAT sectors.
	nfat := le.Uint32(h[0x2c:])
	var fatIDs []uint32
	for i := 0; i < 109; i++ {
		fatIDs = append(fatIDs, le.Uint32(h[0x4c+4*i:]))
	}
	difat := le.Uint32(h[0x44:])
	for i, nd := 0, le.Uint32(h[0x48:]); i < int(nd) && difat < oleMaxSector; i++ {
		s, ok := o.sector(difat)
		if !ok {
			break
		}
		for j := 0; j+4 <= len(s)-4; j += 4 {
			fatIDs = append(fatIDs, le.Uint32(s[j:]))
		}
		difat = le.Uint32(s[len(s)-4:])
	}
	for i, id := range fatIDs {
		if i >= int(nfat) {
			break
		}
		s, ok := o.sector(id)
		if !ok {
			return time.Time{}, "", errNoDate
		}
		for j := 0; j+4 <= len(s); j += 4 {
			o.fat = append(o.fat, le.Uint32(s[j:]))
		}
	}
	if len(o.fat) == 0 {
		return time.Time{}, "", errNoDate
	}

	dir := o.chain(le.Uint32(h[0x30:]), 1<<24)
	var root, summary []byte
	for i := 0; i+128 <= len(dir); i += 128 {
		e := dir[i : i+128]
		nlen := int(le.Uint16(e[64:]))
		if nlen < 2 || nlen > 64 {
			continue
		}
		u := make([]uint16, nlen/2-1)
		for j := range u {
			u[j] = le.Uint16(e[2*j:])
		}
		switch {
		case e[66] == 5 && root == nil:
			root = e
		case e[66] == 2 && string(utf16.Decode(u)) == "\x05SummaryInformation":
			summary = e
		}
	}
	if summary == nil {
		return time.Time{}, "", errNoDate
	}
	ssize := int64(le.Uint32(summary[120:]))
	if ssize > oleMaxStream {
		return time.Time{}, "", errNoDate
	}
	var data []byte
	if uint32(ssize) < o.cutoff {
		if root == nil {
			return time.Time{}, "", errNoDate
		}
		o.miniStream = o.chain(le.Uint32(root[116:]), int64(le.Uint32(root[120:])))
		mf := o.chain(le.Uint32(h[0x3c:]), 1<<24)
		for j := 0; j+4 <= len(mf); j += 4 {
			o.miniFat = append(o.miniFat, le.Uint32(mf[j:]))
		}
		data = o.miniChain(le.Uint32(summary[116:]), ssize)
	} else {
		data = o.chain(le.Uint32(summary[116:]), ssize)
	}
	if int64(len(data)) < ssize {
		return time.Time{}, "", errNoDate
	}
	return oleSummaryDate(data[:ssize])
}

// oleSummaryDate parses a property set stream and returns the last-saved
// time, else the creation time.
func oleSummaryDate(b []byte) (time.Time, string, error) {
	le := binary.LittleEndian
	if len(b) < 48 || le.Uint16(b) != 0xFFFE || le.Uint32(b[24:]) < 1 {
		return time.Time{}, "", errNoDate
	}
	sec := int64(le.Uint32(b[44:]))
	if sec+8 > int64(len(b)) {
		return time.Time{}, "", errNoDate
	}
	nprops := int64(le.Uint32(b[sec+4:]))
	found := map[uint32]time.Time{}
	for i := int64(0); i < nprops && sec+8+8*i+8 <= int64(len(b)); i++ {
		id := le.Uint32(b[sec+8+8*i:])
		if id != olePropCreate && id != olePropLastSave {
			continue
		}
		p := sec + int64(le.Uint32(b[sec+8+8*i+4:]))
		if p < 0 || p+12 > int64(len(b)) || le.Uint32(b[p:]) != oleVTFiletime {
			continue
		}
		ft := le.Uint64(b[p+4:])
		// FILETIME: 100ns ticks since 1601-01-01 UTC. Zero means unset.
		const epochDiff = 11644473600
		secs := int64(ft/10000000) - epochDiff
		if ft == 0 || secs <= 0 || secs > 1<<35 {
			continue
		}
		found[id] = time.Unix(secs, 0).UTC()
	}
	if t, ok := found[olePropLastSave]; ok {
		return t, "SummaryInformation last saved", nil
	}
	if t, ok := found[olePropCreate]; ok {
		return t, "SummaryInformation created", nil
	}
	return time.Time{}, "", errNoDate
}
