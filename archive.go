package main

import (
	"archive/tar"
	"bufio"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"time"
)

// tarScanLimit caps how much decompressed data is read while walking a
// compressed tar, since every byte must be inflated to reach the next header.
const tarScanLimit = 4 << 30

var errTooBig = errors.New("archive too large to scan")

type limitedReader struct {
	r io.Reader
	n int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, errTooBig
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}

// isTar reports whether br is positioned at a tar header (ustar/GNU magic).
func isTar(br *bufio.Reader) bool {
	b, err := br.Peek(512)
	return err == nil && string(b[257:262]) == "ustar"
}

// tarNewest returns the newest non-zero entry mtime in a tar stream.
func tarNewest(r io.Reader) (time.Time, error) {
	var best time.Time
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return time.Time{}, err
		}
		if h.ModTime.Unix() > 0 && h.ModTime.After(best) {
			best = h.ModTime
		}
	}
	if best.IsZero() {
		return time.Time{}, errNoDate
	}
	return best, nil
}

func tarDate(f *os.File, size int64) (time.Time, string, error) {
	t, err := tarNewest(io.NewSectionReader(f, 0, size))
	return t, "newest entry", err
}

// compressedTarDate walks a decompressed stream if it holds a tar archive.
func compressedTarDate(r io.Reader) (time.Time, string, error) {
	br := bufio.NewReader(&limitedReader{r: r, n: tarScanLimit})
	if !isTar(br) {
		return time.Time{}, "", errNoDate
	}
	t, err := tarNewest(br)
	return t, "newest tar entry", err
}

// gzipDate prefers the gzip header MTIME. If it is unset (0) and the payload
// is a tar archive, the newest tar entry is used instead.
func gzipDate(f *os.File, size int64) (time.Time, string, error) {
	zr, err := gzip.NewReader(io.NewSectionReader(f, 0, size))
	if err != nil {
		return time.Time{}, "", err
	}
	if m := zr.Header.ModTime; m.Unix() > 0 {
		return m, "gzip MTIME", nil
	}
	return compressedTarDate(zr)
}

// bzip2Date has no header date, so it only handles tar payloads.
func bzip2Date(f *os.File, size int64) (time.Time, string, error) {
	return compressedTarDate(bzip2.NewReader(io.NewSectionReader(f, 0, size)))
}
