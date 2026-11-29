package main

import (
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	arMagic     = "!<arch>\n"
	arHeaderLen = 60
	debMaxScan  = 64 // members to inspect; real packages have 3-4
)

// debDate returns the newest member mtime from the ar container of a Debian
// package. dpkg-deb stamps every member with the build time (clamped by
// SOURCE_DATE_EPOCH), so this works without decompressing the xz/zstd
// members that the standard library cannot read.
func debDate(f *os.File, size int64) (time.Time, string, error) {
	var best int64
	pos := int64(len(arMagic))
	for i := 0; i < debMaxScan && pos+arHeaderLen <= size; i++ {
		var h [arHeaderLen]byte
		if n, _ := f.ReadAt(h[:], pos); n < arHeaderLen || string(h[58:]) != "`\n" {
			break
		}
		mtime, err1 := strconv.ParseInt(strings.TrimSpace(string(h[16:28])), 10, 64)
		msize, err2 := strconv.ParseInt(strings.TrimSpace(string(h[48:58])), 10, 64)
		if err2 != nil || msize < 0 {
			break
		}
		if err1 == nil && mtime > best {
			best = mtime
		}
		pos += arHeaderLen + msize + msize&1 // members are 2-byte aligned
	}
	if best <= 0 {
		return time.Time{}, "", errNoDate
	}
	return time.Unix(best, 0), "ar member mtime", nil
}
