package main

import (
	"encoding/binary"
	"io"
	"os"
	"time"
)

// pngDate prefers the tIME chunk (last modification, UTC) and falls back to
// an eXIf chunk.
func pngDate(f *os.File, _ int64) (time.Time, string, error) {
	if _, err := f.Seek(8, io.SeekStart); err != nil {
		return time.Time{}, "", err
	}
	var exifT time.Time
	var exifSrc string
	for {
		var hdr [8]byte
		if _, err := io.ReadFull(f, hdr[:]); err != nil {
			break
		}
		n := int64(binary.BigEndian.Uint32(hdr[:4]))
		switch string(hdr[4:]) {
		case "tIME":
			var d [7]byte
			if n != 7 {
				break
			}
			if _, err := io.ReadFull(f, d[:]); err != nil {
				return time.Time{}, "", errNoDate
			}
			y, mo, dy := int(binary.BigEndian.Uint16(d[:2])), int(d[2]), int(d[3])
			t := time.Date(y, time.Month(mo), dy, int(d[4]), int(d[5]), int(d[6]), 0, time.UTC)
			if int(t.Month()) != mo || t.Day() != dy {
				return time.Time{}, "", errNoDate
			}
			return t, "tIME chunk", nil
		case "eXIf":
			if n <= 1<<20 {
				buf := make([]byte, n)
				if _, err := io.ReadFull(f, buf); err != nil {
					return time.Time{}, "", errNoDate
				}
				if t, src, err := parseExif(buf); err == nil && exifT.IsZero() {
					exifT, exifSrc = t, src
				}
				f.Seek(4, io.SeekCurrent)
				continue
			}
		case "IEND":
			if !exifT.IsZero() {
				return exifT, exifSrc, nil
			}
			return time.Time{}, "", errNoDate
		}
		if _, err := f.Seek(n+4, io.SeekCurrent); err != nil {
			break
		}
	}
	if !exifT.IsZero() {
		return exifT, exifSrc, nil
	}
	return time.Time{}, "", errNoDate
}
