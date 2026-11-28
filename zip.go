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

// odfDateRe matches the ODF last-modified date (<dc:date>), which is the
// modification time; <meta:creation-date> is only used as a fallback.
var (
	odfModRe    = regexp.MustCompile(`<dc:date[^>]*>\s*([^<\s]+)\s*</dc:date>`)
	odfCreateRe = regexp.MustCompile(`<meta:creation-date[^>]*>\s*([^<\s]+)\s*</meta:creation-date>`)
)

// parseXMLDate parses an xsd:dateTime. ODF writers often omit the zone, in
// which case naiveLoc applies; fractional seconds are accepted.
func parseXMLDate(s string) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04:05", s, naiveLoc); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func zipMember(zr *zip.Reader, name string) []byte {
	for _, zf := range zr.File {
		if zf.Name != name {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return nil
		}
		defer rc.Close()
		b, _ := io.ReadAll(io.LimitReader(rc, 1<<20))
		return b
	}
	return nil
}

// zipDate uses the OOXML modified date for docx/xlsx/pptx, the ODF meta.xml
// date for odt/ods/odp, and otherwise the newest entry time (like `zip -o`).
func zipDate(f *os.File, size int64) (time.Time, string, error) {
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return time.Time{}, "", err
	}
	if b := zipMember(zr, "docProps/core.xml"); b != nil {
		if m := ooxmlModRe.FindSubmatch(b); m != nil {
			if t, err := time.Parse(time.RFC3339, string(m[1])); err == nil {
				return t, "OOXML dcterms:modified", nil
			}
		}
	}
	if b := zipMember(zr, "meta.xml"); b != nil {
		for _, c := range []struct {
			re   *regexp.Regexp
			desc string
		}{{odfModRe, "ODF dc:date"}, {odfCreateRe, "ODF meta:creation-date"}} {
			if m := c.re.FindSubmatch(b); m != nil {
				if t, ok := parseXMLDate(string(m[1])); ok {
					return t, c.desc, nil
				}
			}
		}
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
