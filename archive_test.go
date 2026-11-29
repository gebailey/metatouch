package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"
)

func makeTar(mtimes ...time.Time) []byte {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for i, m := range mtimes {
		tw.WriteHeader(&tar.Header{Name: string(rune('a'+i)) + ".txt", Size: 1, Mode: 0o644, ModTime: m})
		tw.Write([]byte("x"))
	}
	tw.Close()
	return buf.Bytes()
}

func makeGzip(mtime time.Time, payload []byte) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.ModTime = mtime
	zw.Write(payload)
	zw.Close()
	return buf.Bytes()
}

func TestTarNewestEntry(t *testing.T) {
	d := makeTar(want.Add(-time.Hour), want, time.Time{}, want.Add(-48*time.Hour))
	check(t, tmpFile(t, "a.tar", d), want)
}

func TestGzipMtime(t *testing.T) {
	check(t, tmpFile(t, "a.gz", makeGzip(want, []byte("hello"))), want)
}

func TestTarGzPrefersGzipMtime(t *testing.T) {
	d := makeGzip(want, makeTar(want.Add(5*time.Hour)))
	check(t, tmpFile(t, "a.tar.gz", d), want)
}

func TestTarGzFallsBackToTar(t *testing.T) {
	d := makeGzip(time.Time{}, makeTar(want.Add(-time.Hour), want))
	check(t, tmpFile(t, "a.tar.gz", d), want)
}

func TestGzipNoDate(t *testing.T) {
	p := tmpFile(t, "a.gz", makeGzip(time.Time{}, []byte("not a tar")))
	f, _ := os.Open(p)
	defer f.Close()
	st, _ := f.Stat()
	if _, _, err := gzipDate(f, st.Size()); err != errNoDate {
		t.Fatalf("err = %v, want errNoDate", err)
	}
}

func TestTarBzip2(t *testing.T) {
	bz, err := exec.LookPath("bzip2")
	if err != nil {
		t.Skip("bzip2 not installed")
	}
	cmd := exec.Command(bz, "-c")
	cmd.Stdin = bytes.NewReader(makeTar(want.Add(-time.Hour), want))
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	check(t, tmpFile(t, "a.tar.bz2", out), want)
}

func makeDeb(mtimes ...time.Time) []byte {
	var buf bytes.Buffer
	buf.WriteString("!<arch>\n")
	for i, m := range mtimes {
		name := []string{"debian-binary", "control.tar.xz", "data.tar.xz"}[i%3]
		body := []byte("2.0\n")[:3+i%2] // odd and even sizes exercise padding
		fmt.Fprintf(&buf, "%-16s%-12d%-6d%-6d%-8s%-10d`\n", name, m.Unix(), 0, 0, "100644", len(body))
		buf.Write(body)
		if len(body)%2 == 1 {
			buf.WriteByte('\n')
		}
	}
	return buf.Bytes()
}

func TestDeb(t *testing.T) {
	check(t, tmpFile(t, "a.deb", makeDeb(want.Add(-time.Hour), want, want.Add(-time.Minute))), want)
}

func makeISO(vdType byte, mod, create string, tz int8) []byte {
	b := make([]byte, 17*isoSectorSize)
	pvd := b[16*isoSectorSize:]
	pvd[0] = vdType
	copy(pvd[1:], "CD001\x01")
	put := func(off int, s string) {
		copy(pvd[off:], s)
		pvd[off+16] = byte(tz)
	}
	put(813, create)
	put(830, mod)
	return b
}

func TestISO(t *testing.T) {
	// Modification date preferred; zone +02:00 (8 quarter-hours).
	w := time.Date(2025, 9, 29, 13, 10, 16, 0, time.FixedZone("", 2*3600))
	check(t, tmpFile(t, "a.iso", makeISO(1, "2025092913101663", "2020010100000000", 8)), w)
	// Unset modification date falls back to creation.
	w = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	check(t, tmpFile(t, "b.iso", makeISO(1, "0000000000000000", "2020010100000000", 0)), w)
}

func TestISONoDate(t *testing.T) {
	p := tmpFile(t, "c.iso", makeISO(1, "0000000000000000", "0000000000000000", 0))
	f, _ := os.Open(p)
	defer f.Close()
	st, _ := f.Stat()
	if _, _, err := isoDate(f, st.Size()); err != errNoDate {
		t.Errorf("got %v, want errNoDate", err)
	}
}
