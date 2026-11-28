package main

import (
	"archive/zip"
	"encoding/binary"
	"io"
	"os"
	"regexp"
	"time"
)

var ooxmlModRe = regexp.MustCompile(`<dcterms:modified[^>]*>\s*([^<\s]+)\s*</dcterms:modified>`)

// hasExtTime reports whether a zip entry carries a UTC extended timestamp
// (Info-ZIP 0x5455 or NTFS 0x000a) rather than only a DOS local time.
func hasExtTime(extra []byte) bool {
	for len(extra) >= 4 {
		id := binary.LittleEndian.Uint16(extra)
		sz := int(binary.LittleEndian.Uint16(extra[2:]))
		if id == 0x5455 || id == 0x000a {
			return true
		}
		if 4+sz > len(extra) {
			break
		}
		extra = extra[4+sz:]
	}
	return false
}

func entryTime(zf *zip.File) (time.Time, bool) {
	m := zf.Modified
	if m.Year() < 1980 {
		return time.Time{}, false
	}
	if hasExtTime(zf.Extra) {
		return m, true
	}
	// DOS time is wall-clock local time; Go labels it UTC.
	return time.Date(m.Year(), m.Month(), m.Day(), m.Hour(), m.Minute(), m.Second(), 0, naiveLoc), true
}

// zipDate uses the OOXML modified date for docx/xlsx/pptx, and otherwise the
// newest entry time (like `zip -o`).
func zipDate(f *os.File, size int64) (time.Time, string, error) {
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return time.Time{}, "", err
	}
	for _, zf := range zr.File {
		if zf.Name != "docProps/core.xml" {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			break
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 1<<20))
		rc.Close()
		if m := ooxmlModRe.FindSubmatch(b); m != nil {
			if t, err := time.Parse(time.RFC3339, string(m[1])); err == nil {
				return t, "OOXML dcterms:modified", nil
			}
		}
		break
	}
	var best time.Time
	for _, zf := range zr.File {
		if t, ok := entryTime(zf); ok && t.After(best) {
			best = t
		}
	}
	if best.IsZero() {
		return time.Time{}, "", errNoDate
	}
	return best, "newest entry", nil
}
