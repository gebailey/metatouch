package main

import (
	"os"
	"time"
)

const (
	isoSectorSize = 2048
	isoFirstVD    = 16 * isoSectorSize // volume descriptors follow a 32 KiB system area
	isoMaxVD      = 32                 // descriptors to scan for the primary one
)

// isIso reports whether f carries an ISO 9660 volume descriptor, whose
// "CD001" magic sits at offset 32769 (past the 1024 bytes detect() sees).
func isIso(f *os.File) bool {
	var b [5]byte
	n, _ := f.ReadAt(b[:], isoFirstVD+1)
	return n == 5 && string(b[:]) == "CD001"
}

// isoDate returns the Primary Volume Descriptor's modification date, else
// its creation date. ISO 9660 has no per-image "last written" field other
// than these; mkisofs/xorriso set both (and the root directory record) to the
// time the image was mastered, so modification is used first as the closest
// analogue of an mtime. Expiration and effective dates are user-chosen
// policy dates, not build times, so they are ignored.
func isoDate(f *os.File, size int64) (time.Time, string, error) {
	var pvd [isoSectorSize]byte
	found := false
	for i := 0; i < isoMaxVD; i++ {
		if n, _ := f.ReadAt(pvd[:], isoFirstVD+int64(i)*isoSectorSize); n < isoSectorSize ||
			string(pvd[1:6]) != "CD001" {
			break
		}
		if pvd[0] == 1 {
			found = true
			break
		}
		if pvd[0] == 255 { // terminator
			break
		}
	}
	if !found {
		return time.Time{}, "", errNoDate
	}
	if t, ok := isoDecTime(pvd[830 : 830+17]); ok {
		return t, "volume modification date", nil
	}
	if t, ok := isoDecTime(pvd[813 : 813+17]); ok {
		return t, "volume creation date", nil
	}
	return time.Time{}, "", errNoDate
}

// isoDecTime parses the 17-byte "dec-datetime" format: YYYYMMDDHHMMSSCC as
// ASCII digits plus a signed zone offset in 15-minute units from GMT. An
// all-"0" (or blank) value means "not specified".
func isoDecTime(b []byte) (time.Time, bool) {
	var v [14]int
	for i := range v {
		if b[i] < '0' || b[i] > '9' {
			return time.Time{}, false
		}
		v[i] = int(b[i] - '0')
	}
	num := func(i, n int) int {
		x := 0
		for _, d := range v[i : i+n] {
			x = x*10 + d
		}
		return x
	}
	year, mon, day := num(0, 4), num(4, 2), num(6, 2)
	hour, min, sec := num(8, 2), num(10, 2), num(12, 2)
	if year == 0 || mon < 1 || mon > 12 || day < 1 || day > 31 || hour > 23 || min > 59 || sec > 59 {
		return time.Time{}, false
	}
	off := int(int8(b[16])) * 15 * 60
	loc := time.FixedZone("", off)
	return time.Date(year, time.Month(mon), day, hour, min, sec, 0, loc), true
}
