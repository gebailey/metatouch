package main

import (
	"encoding/binary"
	"os"
	"testing"
	"time"
)

func der(tag byte, parts ...[]byte) []byte {
	var body []byte
	for _, p := range parts {
		body = append(body, p...)
	}
	return derWrap(tlv{tag, body})
}

func derOIDOf(o []byte) []byte { return der(derOID, o) }

// attr builds an Attribute { oid, SET { v } }.
func attr(oid []byte, v []byte) []byte { return der(derSeq, derOIDOf(oid), der(derSet, v)) }

// signerInfo wraps unauthenticated attributes in a minimal SignerInfo.
func signerInfo(unauth ...[]byte) []byte {
	return der(derSeq, der(0x02, []byte{1}), der(derSeq), der(derSeq), der(derSeq), der(derOctet),
		der(derCtx1, unauth...))
}

func signedData(content []byte, signers ...[]byte) []byte {
	sd := der(derSeq, der(0x02, []byte{1}), der(derSet), content, der(derSet, signers...))
	return der(derSeq, derOIDOf(oidSignedData), der(derCtx0, sd))
}

func counterSig(utc string) []byte {
	signing := attr(oidSigningTime, der(derUTC, []byte(utc)))
	return attr(oidCounterSig, der(derSeq, der(0x02, []byte{1}), der(derCtx0, signing)))
}

func rfc3161(gen string) []byte {
	tst := der(derSeq, der(0x02, []byte{1}), derOIDOf([]byte{0x2a, 3}), der(derSeq), der(0x02, []byte{9}),
		der(derGenT, []byte(gen)))
	enc := der(derSeq, derOIDOf([]byte{0x2a, 4}), der(derCtx0, der(derOctet, tst)))
	return attr(oidMSRFC3161, signedData(enc, signerInfo()))
}

// makePE builds a minimal PE32 image. A non-nil cert is appended as a
// WIN_CERTIFICATE table; repro adds a debug directory with a REPRO entry.
func makePE(ts uint32, repro bool, cert []byte) []byte {
	b := make([]byte, 0x400)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 0x40)
	copy(b[0x40:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(b[0x44:], 0x14c) // machine
	nsec := uint16(0)
	if repro {
		nsec = 1
	}
	binary.LittleEndian.PutUint16(b[0x46:], nsec)
	binary.LittleEndian.PutUint32(b[0x48:], ts)
	binary.LittleEndian.PutUint16(b[0x54:], 224) // SizeOfOptionalHeader
	opt := b[0x58:]
	binary.LittleEndian.PutUint16(opt, 0x10b)
	binary.LittleEndian.PutUint32(opt[92:], 16)
	if repro {
		binary.LittleEndian.PutUint32(opt[96+6*8:], 0x1000)
		binary.LittleEndian.PutUint32(opt[96+6*8+4:], 28)
		sec := b[0x138:]
		copy(sec, ".rdata")
		binary.LittleEndian.PutUint32(sec[8:], 0x200)   // VirtualSize
		binary.LittleEndian.PutUint32(sec[12:], 0x1000) // VirtualAddress
		binary.LittleEndian.PutUint32(sec[16:], 0x200)  // SizeOfRawData
		binary.LittleEndian.PutUint32(sec[20:], 0x200)  // PointerToRawData
		binary.LittleEndian.PutUint32(b[0x200+12:], peDebugTypeRepro)
	}
	if cert != nil {
		n := 8 + len(cert)
		tbl := make([]byte, (n+7)&^7)
		binary.LittleEndian.PutUint32(tbl, uint32(n))
		binary.LittleEndian.PutUint16(tbl[4:], 0x200)
		binary.LittleEndian.PutUint16(tbl[6:], 2)
		copy(tbl[8:], cert)
		binary.LittleEndian.PutUint32(opt[96+4*8:], uint32(len(b)))
		binary.LittleEndian.PutUint32(opt[96+4*8+4:], uint32(len(tbl)))
		b = append(b, tbl...)
	}
	return b
}

func TestPELinkTime(t *testing.T) {
	check(t, tmpFile(t, "a.exe", makePE(uint32(want.Unix()), false, nil)), want)
}

func TestPEBadLinkTime(t *testing.T) {
	for name, ts := range map[string]uint32{"zero": 0, "future": uint32(time.Now().Add(48 * time.Hour).Unix()), "ancient": 1000} {
		p := tmpFile(t, name+".exe", makePE(ts, false, nil))
		if _, _, err := peFile(p); err != errNoDate {
			t.Errorf("%s: err = %v, want errNoDate", name, err)
		}
	}
}

func TestPEReproIgnored(t *testing.T) {
	p := tmpFile(t, "r.exe", makePE(uint32(want.Unix()), true, nil))
	if _, _, err := peFile(p); err != errNoDate {
		t.Errorf("err = %v, want errNoDate", err)
	}
}

func TestPECounterSignature(t *testing.T) {
	cert := signedData(der(derSeq), signerInfo(counterSig("250929131016Z")))
	check(t, tmpFile(t, "s.exe", makePE(1000000000, false, cert)), time.Date(2025, 9, 29, 13, 10, 16, 0, time.UTC))
}

func TestPERFC3161(t *testing.T) {
	cert := signedData(der(derSeq), signerInfo(rfc3161("20250929131016.123Z")))
	check(t, tmpFile(t, "s.exe", makePE(1000000000, false, cert)), time.Date(2025, 9, 29, 13, 10, 16, 0, time.UTC))
}

func TestPENestedSignature(t *testing.T) {
	nested := signedData(der(derSeq), signerInfo(rfc3161("20250929131016Z")))
	cert := signedData(der(derSeq), signerInfo(attr(oidMSNestedSig, nested)))
	check(t, tmpFile(t, "s.exe", makePE(1000000000, false, cert)), time.Date(2025, 9, 29, 13, 10, 16, 0, time.UTC))
}

func TestPEUntimestampedSignatureFallsBack(t *testing.T) {
	cert := signedData(der(derSeq), signerInfo())
	check(t, tmpFile(t, "s.exe", makePE(uint32(want.Unix()), false, cert)), want)
}

func TestPEGarbageSignatureFallsBack(t *testing.T) {
	check(t, tmpFile(t, "g.exe", makePE(uint32(want.Unix()), false, []byte{0x30, 0x82, 0xff, 0xff, 1, 2})), want)
}

func TestMZNotPE(t *testing.T) {
	d := make([]byte, 128)
	copy(d, "MZ")
	p := tmpFile(t, "dos.exe", d)
	if _, _, err := peFile(p); err != errUnsupported {
		t.Errorf("err = %v, want errUnsupported", err)
	}
}

func peFile(p string) (time.Time, string, error) {
	f, err := os.Open(p)
	if err != nil {
		return time.Time{}, "", err
	}
	defer f.Close()
	st, _ := f.Stat()
	return peDate(f, st.Size())
}
