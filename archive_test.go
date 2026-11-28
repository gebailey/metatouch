package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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
