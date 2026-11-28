package main

import (
	"encoding/binary"
	"io"
	"os"
	"time"
)

type span struct{ start, end int64 }

// findBox scans sibling boxes in [start,end) for one of the given type and
// returns the span of its payload.
func findBox(r io.ReaderAt, start, end int64, want string) (span, bool) {
	for pos := start; pos+8 <= end; {
		var h [16]byte
		if n, _ := r.ReadAt(h[:8], pos); n < 8 {
			break
		}
		sz, hdr := int64(binary.BigEndian.Uint32(h[:4])), int64(8)
		switch sz {
		case 1:
			if n, _ := r.ReadAt(h[8:16], pos+8); n < 8 {
				return span{}, false
			}
			sz, hdr = int64(binary.BigEndian.Uint64(h[8:16])), 16
		case 0:
			sz = end - pos
		}
		if sz < hdr {
			break
		}
		if pos+sz > end {
			sz = end - pos // tolerate truncated files
		}
		if string(h[4:8]) == want {
			return span{pos + hdr, pos + sz}, true
		}
		pos += sz
	}
	return span{}, false
}

// mp4Date reads the movie header (mvhd) modification time, falling back to
// creation time. Also handles QuickTime .mov.
func mp4Date(f *os.File, size int64) (time.Time, string, error) {
	moov, ok := findBox(f, 0, size, "moov")
	if !ok {
		return time.Time{}, "", errNoDate
	}
	mvhd, ok := findBox(f, moov.start, moov.end, "mvhd")
	if !ok {
		return time.Time{}, "", errNoDate
	}
	var b [24]byte
	if n, _ := f.ReadAt(b[:], mvhd.start); n < 12 {
		return time.Time{}, "", errNoDate
	}
	var created, modified uint64
	if b[0] == 1 {
		created, modified = binary.BigEndian.Uint64(b[4:]), binary.BigEndian.Uint64(b[12:])
	} else {
		created, modified = uint64(binary.BigEndian.Uint32(b[4:])), uint64(binary.BigEndian.Uint32(b[8:]))
	}
	v, src := modified, "mvhd modification time"
	if v == 0 {
		v, src = created, "mvhd creation time"
	}
	epoch := time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	if v == 0 || v > 1<<40 {
		return time.Time{}, "", errNoDate
	}
	t := epoch.Add(time.Duration(v) * time.Second)
	if t.Year() < 1971 { // implausible; likely a Unix-epoch value or zero
		return time.Time{}, "", errNoDate
	}
	return t, src, nil
}
