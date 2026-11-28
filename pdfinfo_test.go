package main

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"testing"
)

func deflate(b []byte) []byte {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	zw.Write(b)
	zw.Close()
	return buf.Bytes()
}

// The Info dict lives in a compressed object stream and the xref is a
// PNG-predicted xref stream (with no /Index), as written by cairo/Firefox. A decoy date sits in
// plain text to prove the structured lookup is the one being used.
func TestPDFXrefStreamObjStm(t *testing.T) {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	off := map[int]int{}

	off[3] = b.Len()
	b.WriteString("3 0 obj\n<</ModDate(D:19990101000000Z)>>\nendobj\n")

	content := "<</CreationDate(D:20200506070809Z)>>"
	hdr := "5 0 "
	os1 := deflate([]byte(hdr + content))
	off[1] = b.Len()
	fmt.Fprintf(&b, "1 0 obj\n<</Type/ObjStm/N 1/First %d/Filter/FlateDecode/Length %d>>\nstream\n", len(hdr), len(os1))
	b.Write(os1)
	b.WriteString("\nendstream\nendobj\n")

	off[2] = b.Len()
	rows := [][]byte{}
	row := func(typ byte, a uint32, c uint16) []byte {
		return []byte{typ, byte(a >> 24), byte(a >> 16), byte(a >> 8), byte(a), byte(c >> 8), byte(c)}
	}
	rows = append(rows, row(0, 0, 65535), row(1, uint32(off[1]), 0), row(1, uint32(off[2]), 0), row(1, uint32(off[3]), 0), row(0, 0, 0), row(2, 1, 0))
	var pred []byte
	prev := make([]byte, 7)
	for _, r := range rows {
		pred = append(pred, 2) // Up
		for i := range r {
			pred = append(pred, r[i]-prev[i])
		}
		prev = r
	}
	xs := deflate(pred)
	fmt.Fprintf(&b, "2 0 obj\n<</Type/XRef/Size 6/W[1 4 2]/Info 5 0 R/Root 3 0 R/Filter/FlateDecode/DecodeParms<</Predictor 12/Columns 7>>/Length %d>>\nstream\n", len(xs))
	b.Write(xs)
	fmt.Fprintf(&b, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", off[2])

	check(t, tmpFile(t, "a.pdf", b.Bytes()), want)
}

// Info must be found via the trailer, not by taking the last date in the file.
func TestPDFClassicXrefInfoPointer(t *testing.T) {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	o1 := b.Len()
	b.WriteString("1 0 obj\n<</ModDate(D:20200506070809Z)>>\nendobj\n")
	o2 := b.Len()
	b.WriteString("2 0 obj\n<</ModDate(D:19990101000000Z)>>\nendobj\n")
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 3\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \n", o1, o2)
	fmt.Fprintf(&b, "trailer\n<</Size 3/Info 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", x)
	check(t, tmpFile(t, "a.pdf", b.Bytes()), want)
}

// A broken xref falls back to the raw text scan.
func TestPDFBadXrefFallsBack(t *testing.T) {
	d := []byte("%PDF-1.4\n<</ModDate(D:20200506070809Z)>>\nstartxref\n99999\n%%EOF\n")
	check(t, tmpFile(t, "a.pdf", d), want)
}
