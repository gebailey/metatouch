package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func init() { naiveLoc = time.UTC }

func tmpFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func check(t *testing.T, path string, want time.Time) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	head := make([]byte, 1024)
	n, _ := f.Read(head)
	f.Seek(0, 0)
	kind := detectFile(f, head[:n])
	if kind == "" {
		t.Fatal("type not detected")
	}
	got, _, err := handlers[kind](f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func buildTIFF(dto string) []byte {
	le := binary.LittleEndian
	b := []byte("II")
	b = le.AppendUint16(b, 42)
	b = le.AppendUint32(b, 8)
	// IFD0: one entry, pointer to Exif IFD at 26
	b = le.AppendUint16(b, 1)
	b = le.AppendUint16(b, 0x8769)
	b = le.AppendUint16(b, 4)
	b = le.AppendUint32(b, 1)
	b = le.AppendUint32(b, 26)
	b = le.AppendUint32(b, 0)
	// Exif IFD: DateTimeOriginal, data at 44
	b = le.AppendUint16(b, 1)
	b = le.AppendUint16(b, 0x9003)
	b = le.AppendUint16(b, 2)
	b = le.AppendUint32(b, 20)
	b = le.AppendUint32(b, 44)
	b = le.AppendUint32(b, 0)
	return append(b, append([]byte(dto), 0)...)
}

var want = time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)

func TestJPEG(t *testing.T) {
	seg := append([]byte("Exif\x00\x00"), buildTIFF("2020:05:06 07:08:09")...)
	d := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 4, 'x', 'x', 0xFF, 0xE1}
	d = binary.BigEndian.AppendUint16(d, uint16(len(seg)+2))
	d = append(d, seg...)
	d = append(d, 0xFF, 0xD9)
	check(t, tmpFile(t, "a.jpg", d), want)
}

func TestJPEGZeroDate(t *testing.T) {
	seg := append([]byte("Exif\x00\x00"), buildTIFF("0000:00:00 00:00:00")...)
	d := []byte{0xFF, 0xD8, 0xFF, 0xE1}
	d = binary.BigEndian.AppendUint16(d, uint16(len(seg)+2))
	d = append(append(d, seg...), 0xFF, 0xD9)
	p := tmpFile(t, "a.jpg", d)
	if _, _, err := process(p, &options{dryRun: true}); err == nil {
		t.Fatal("expected errNoDate")
	}
}

func chunk(typ string, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	b = append(b, typ...)
	b = append(b, data...)
	return append(b, 0, 0, 0, 0) // CRC not checked
}

func TestPNG(t *testing.T) {
	d := []byte("\x89PNG\r\n\x1a\n")
	d = append(d, chunk("IHDR", make([]byte, 13))...)
	d = append(d, chunk("tIME", []byte{0x07, 0xE4, 5, 6, 7, 8, 9})...)
	d = append(d, chunk("IEND", nil)...)
	check(t, tmpFile(t, "a.png", d), want)
}

func TestPNGExif(t *testing.T) {
	d := []byte("\x89PNG\r\n\x1a\n")
	d = append(d, chunk("IHDR", make([]byte, 13))...)
	d = append(d, chunk("IDAT", []byte{1, 2, 3})...)
	d = append(d, chunk("eXIf", buildTIFF("2020:05:06 07:08:09"))...)
	d = append(d, chunk("IEND", nil)...)
	check(t, tmpFile(t, "a.png", d), want)
}

func TestPDF(t *testing.T) {
	d := []byte("%PDF-1.4\n1 0 obj<</CreationDate (D:20100101000000Z)/ModDate (D:20200506090809+02'00')>>endobj\n%%EOF\n")
	check(t, tmpFile(t, "a.pdf", d), want)
}

func TestPDFPartialDate(t *testing.T) {
	d := []byte("%PDF-1.4\n<</ModDate(D:2020)>>")
	check(t, tmpFile(t, "a.pdf", d), time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
}

func box(typ string, payload []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(payload)))
	return append(append(b, typ...), payload...)
}

func TestMP4(t *testing.T) {
	secs := uint32(want.Sub(time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)) / time.Second)
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[4:], 1) // creation, should be ignored
	binary.BigEndian.PutUint32(mvhd[8:], secs)
	d := append(box("ftyp", []byte("isom\x00\x00\x00\x00")), box("mdat", make([]byte, 50))...)
	d = append(d, box("moov", box("mvhd", mvhd))...)
	check(t, tmpFile(t, "a.mp4", d), want)
}

func TestZipNewestEntry(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i, ts := range []time.Time{want.Add(-time.Hour), want, want.Add(-time.Hour * 48)} {
		w, _ := zw.CreateHeader(&zip.FileHeader{Name: string(rune('a'+i)) + ".txt", Modified: ts})
		w.Write([]byte("x"))
	}
	zw.Close()
	check(t, tmpFile(t, "a.zip", buf.Bytes()), want)
}

func TestOOXML(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.CreateHeader(&zip.FileHeader{Name: "docProps/core.xml", Modified: want.Add(time.Hour * 100)})
	w.Write([]byte(`<cp:coreProperties><dcterms:modified xsi:type="dcterms:W3CDTF">2020-05-06T07:08:09Z</dcterms:modified></cp:coreProperties>`))
	zw.Close()
	check(t, tmpFile(t, "a.docx", buf.Bytes()), want)
}

func TestODF(t *testing.T) {
	for name, meta := range map[string]string{
		"zoned":    `<dc:date>2020-05-06T07:08:09Z</dc:date>`,
		"naive":    `<dc:date>2020-05-06T07:08:09</dc:date>`, // naiveLoc is UTC in tests
		"creation": `<meta:creation-date>2020-05-06T07:08:09Z</meta:creation-date>`,
		"both":     `<meta:creation-date>2019-01-01T00:00:00Z</meta:creation-date><dc:date>2020-05-06T07:08:09Z</dc:date>`,
	} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			zw := zip.NewWriter(&buf)
			// Entry times are 1980, as written by some exporters.
			for _, n := range []string{"mimetype", "content.xml"} {
				w, _ := zw.CreateHeader(&zip.FileHeader{Name: n, Modified: time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)})
				w.Write([]byte("x"))
			}
			w, _ := zw.CreateHeader(&zip.FileHeader{Name: "meta.xml", Modified: time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)})
			w.Write([]byte(`<office:document-meta><office:meta>` + meta + `</office:meta></office:document-meta>`))
			zw.Close()
			check(t, tmpFile(t, "a.ods", buf.Bytes()), want)
		})
	}
}

// dosOnlyZip builds a zip whose entries carry only a DOS time (no extended
// timestamp field), with wall-clock fields taken from ts.
func dosOnlyZip(ts time.Time, members map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range members {
		w, _ := zw.CreateHeader(&zip.FileHeader{
			Name:         name,
			ModifiedDate: uint16((ts.Year()-1980)<<9 | int(ts.Month())<<5 | ts.Day()),
			ModifiedTime: uint16(ts.Hour()<<11 | ts.Minute()<<5 | ts.Second()/2),
		})
		w.Write([]byte(body))
	}
	zw.Close()
	return buf.Bytes()
}

// LibreOffice writes DOS entry times in UTC. They matter when meta.xml is
// unreadable, as in password-protected ODF files.
func TestODFEncryptedEntryTimesUTC(t *testing.T) {
	defer func(l *time.Location) { naiveLoc = l }(naiveLoc)
	naiveLoc = time.FixedZone("MST", -7*3600)
	want := want.Truncate(2 * time.Second) // DOS time resolution

	odf := dosOnlyZip(want, map[string]string{
		"mimetype":              "application/vnd.oasis.opendocument.text",
		"encrypted-package":     "x",
		"META-INF/manifest.xml": "<manifest:manifest/>",
	})
	check(t, tmpFile(t, "a.odt", odf), want)

	// A plain zip keeps the local-time interpretation.
	plain := dosOnlyZip(want, map[string]string{"a.txt": "x"})
	check(t, tmpFile(t, "a.zip", plain), want.Add(7*time.Hour))
}

func TestProcessSetsMtime(t *testing.T) {
	p := tmpFile(t, "a.pdf", []byte("%PDF-1.4\n<</ModDate(D:20200506070809Z)>>"))
	if _, changed, err := process(p, &options{dryRun: true}); err != nil || !changed {
		t.Fatalf("dry run: changed=%v err=%v", changed, err)
	}
	if st, _ := os.Stat(p); st.ModTime().Equal(want) {
		t.Fatal("dry run modified file")
	}
	if _, _, err := process(p, &options{}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(p); !st.ModTime().Equal(want) {
		t.Fatalf("mtime = %v", st.ModTime())
	}
	if _, changed, _ := process(p, &options{}); changed {
		t.Fatal("second run should be a no-op")
	}
}

func TestUnsupported(t *testing.T) {
	p := tmpFile(t, "a.txt", []byte("hello"))
	if _, _, err := process(p, &options{}); err != errUnsupported {
		t.Fatalf("err = %v", err)
	}
}

func rpmHdr(index [][4]uint32, store []byte) []byte {
	b := append([]byte{0x8e, 0xad, 0xe8, 0x01, 0, 0, 0, 0}, 0, 0, 0, 0, 0, 0, 0, 0)
	binary.BigEndian.PutUint32(b[8:], uint32(len(index)))
	binary.BigEndian.PutUint32(b[12:], uint32(len(store)))
	for _, e := range index {
		for _, v := range e {
			b = binary.BigEndian.AppendUint32(b, v)
		}
	}
	return append(b, store...)
}

func TestRPM(t *testing.T) {
	d := append([]byte{0xed, 0xab, 0xee, 0xdb}, make([]byte, 92)...)
	// signature header with 3 bytes of store, forcing 5 bytes of padding
	d = append(d, rpmHdr([][4]uint32{{1000, 6, 0, 1}}, []byte{1, 2, 3})...)
	for len(d)%8 != 0 {
		d = append(d, 0)
	}
	store := []byte{9, 9, 9, 9, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(store[4:], uint32(want.Unix()))
	d = append(d, rpmHdr([][4]uint32{{1000, 6, 0, 1}, {rpmTagBuildTime, rpmTypeInt32, 4, 1}}, store)...)
	d = append(d, "payload"...)
	check(t, tmpFile(t, "a.rpm", d), want)
}
