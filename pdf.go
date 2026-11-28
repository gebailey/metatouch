package main

import (
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const pdfScan = 1 << 20 // bytes examined at each end of the file

var pdfDateRe = map[string]*regexp.Regexp{}

func init() {
	for _, k := range []string{"ModDate", "CreationDate"} {
		pdfDateRe[k] = regexp.MustCompile(`/` + k + `\s*\(\s*(?:D:)?(\d{4,14})(Z|[+-]\d\d(?:'?\d\d'?)?)?`)
	}
}

func parsePDFDate(digits, tz string) (time.Time, bool) {
	for len(digits) < 14 {
		// missing month/day default to 1, the rest to 0
		switch len(digits) {
		case 4, 6:
			digits += "01"
		default:
			digits += "00"
		}
	}
	v := func(a, b int) int { n, _ := strconv.Atoi(digits[a:b]); return n }
	loc := naiveLoc
	switch {
	case strings.HasPrefix(tz, "Z"):
		loc = time.UTC
	case tz != "":
		tz = strings.ReplaceAll(tz, "'", "")
		secs := 0
		if len(tz) >= 3 {
			h, _ := strconv.Atoi(tz[1:3])
			secs = h * 3600
		}
		if len(tz) >= 5 {
			m, _ := strconv.Atoi(tz[3:5])
			secs += m * 60
		}
		if tz[0] == '-' {
			secs = -secs
		}
		loc = time.FixedZone("", secs)
	}
	t := time.Date(v(0, 4), time.Month(v(4, 6)), v(6, 8), v(8, 10), v(10, 12), v(12, 14), 0, loc)
	// reject out-of-range fields that time.Date would silently normalise
	if int(t.Month()) != v(4, 6) || t.Day() != v(6, 8) {
		return time.Time{}, false
	}
	return t, true
}

// pdfDate first follows the xref chain to the Info dictionary (which may live
// in a compressed object stream). If that fails, it falls back to looking for
// /ModDate (then /CreationDate) in plain text near the end, then the start, of
// the file. The last occurrence wins so incremental updates are honoured.
func pdfDate(f *os.File, size int64) (time.Time, string, error) {
	if t, src, ok := pdfInfoDate(f, size); ok {
		return t, src, nil
	}
	n := int64(pdfScan)
	if size < n {
		n = size
	}
	head := make([]byte, n)
	if _, err := io.ReadFull(io.NewSectionReader(f, 0, n), head); err != nil {
		return time.Time{}, "", err
	}
	bufs := [][]byte{head}
	if size > n {
		tail := make([]byte, n)
		if _, err := f.ReadAt(tail, size-n); err != nil && err != io.EOF {
			return time.Time{}, "", err
		}
		bufs = [][]byte{tail, head}
	}
	for _, key := range []string{"ModDate", "CreationDate"} {
		for _, b := range bufs {
			ms := pdfDateRe[key].FindAllSubmatch(b, -1)
			for i := len(ms) - 1; i >= 0; i-- {
				if t, ok := parsePDFDate(string(ms[i][1]), string(ms[i][2])); ok {
					return t, "PDF /" + key, nil
				}
			}
		}
	}
	return time.Time{}, "", errNoDate
}
