package main

import (
	"debug/pe"
	"encoding/binary"
	"os"
	"time"
)

const (
	peDirSecurity = 4 // IMAGE_DIRECTORY_ENTRY_SECURITY; its "RVA" is a file offset
	peDirDebug    = 6 // IMAGE_DIRECTORY_ENTRY_DEBUG

	peDebugTypeRepro = 16 // IMAGE_DEBUG_TYPE_REPRO: TimeDateStamp is a hash, not a time
	peMaxCertTable   = 16 << 20
	peMinTime        = 1992 // PE/COFF images predate nothing earlier
)

// peDate returns the Authenticode countersignature (timestamp) time of a
// signed PE image, else the COFF link time. The signature time is set by a
// third-party timestamp authority and is unaffected by reproducible-build
// zeroing, so it is preferred. The link time is ignored when it is zero,
// in the future, or flagged as a reproducible-build hash.
func peDate(f *os.File, size int64) (time.Time, string, error) {
	pf, err := pe.NewFile(f)
	if err != nil {
		return time.Time{}, "", errUnsupported // DOS/NE/LE executable, not PE
	}
	var dirs []pe.DataDirectory
	switch oh := pf.OptionalHeader.(type) {
	case *pe.OptionalHeader32:
		dirs = oh.DataDirectory[:]
	case *pe.OptionalHeader64:
		dirs = oh.DataDirectory[:]
	}

	if len(dirs) > peDirSecurity {
		d := dirs[peDirSecurity]
		off, n := int64(d.VirtualAddress), int64(d.Size)
		if n >= 8 && n <= peMaxCertTable && off > 0 && off+n <= size {
			buf := make([]byte, n)
			if _, err := f.ReadAt(buf, off); err == nil {
				if t, ok := authenticodeTime(buf); ok {
					return t, "Authenticode timestamp", nil
				}
			}
		}
	}

	ts := int64(pf.FileHeader.TimeDateStamp)
	if ts == 0 || peIsRepro(f, pf, dirs) {
		return time.Time{}, "", errNoDate
	}
	t := time.Unix(ts, 0).UTC()
	if t.Year() < peMinTime || t.After(time.Now()) {
		return time.Time{}, "", errNoDate
	}
	return t, "PE link time", nil
}

// peIsRepro reports whether the debug directory carries a REPRO entry,
// meaning the linker replaced the COFF timestamp with a content hash.
func peIsRepro(f *os.File, pf *pe.File, dirs []pe.DataDirectory) bool {
	if len(dirs) <= peDirDebug {
		return false
	}
	d := dirs[peDirDebug]
	if d.Size == 0 || d.Size > 1<<16 {
		return false
	}
	var off int64 = -1
	for _, s := range pf.Sections {
		if d.VirtualAddress >= s.VirtualAddress && d.VirtualAddress-s.VirtualAddress < s.Size {
			off = int64(s.Offset) + int64(d.VirtualAddress-s.VirtualAddress)
			break
		}
	}
	if off < 0 {
		return false
	}
	buf := make([]byte, d.Size)
	n, _ := f.ReadAt(buf, off)
	for i := 0; i+28 <= n; i += 28 {
		if binary.LittleEndian.Uint32(buf[i+12:]) == peDebugTypeRepro {
			return true
		}
	}
	return false
}

// authenticodeTime walks the WIN_CERTIFICATE entries of a certificate table
// and returns the first countersignature time found.
func authenticodeTime(tbl []byte) (time.Time, bool) {
	for len(tbl) >= 8 {
		n := int(binary.LittleEndian.Uint32(tbl))
		typ := binary.LittleEndian.Uint16(tbl[6:])
		if n < 8 || n > len(tbl) {
			break
		}
		if typ == 2 { // WIN_CERT_TYPE_PKCS_SIGNED_DATA
			if ts := pkcs7Times(tbl[8:n], 0); len(ts) > 0 {
				return ts[0], true
			}
		}
		n = (n + 7) &^ 7
		if n >= len(tbl) {
			break
		}
		tbl = tbl[n:]
	}
	return time.Time{}, false
}

// Content bytes of the DER-encoded OIDs involved.
var (
	oidSignedData  = []byte{0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x07, 0x02}
	oidSigningTime = []byte{0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x09, 0x05}
	oidCounterSig  = []byte{0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x09, 0x06}
	oidMSRFC3161   = []byte{0x2b, 0x06, 0x01, 0x04, 0x01, 0x82, 0x37, 0x03, 0x03, 0x01}
	oidMSNestedSig = []byte{0x2b, 0x06, 0x01, 0x04, 0x01, 0x82, 0x37, 0x02, 0x04, 0x01}
)

const (
	derSeq    = 0x30
	derSet    = 0x31
	derOctet  = 0x04
	derOID    = 0x06
	derUTC    = 0x17
	derGenT   = 0x18
	derCtx0   = 0xa0
	derCtx1   = 0xa1
	maxNested = 4
)

type tlv struct {
	tag byte
	val []byte
}

// derChildren splits b into consecutive TLVs. Only single-byte tags and
// definite lengths are supported; anything else yields nil.
func derChildren(b []byte) []tlv {
	var out []tlv
	for len(b) > 0 {
		if len(b) < 2 || b[0]&0x1f == 0x1f {
			return nil
		}
		tag, l := b[0], int(b[1])
		b = b[2:]
		if l&0x80 != 0 {
			k := l & 0x7f
			if k == 0 || k > 4 || k > len(b) {
				return nil
			}
			l = 0
			for _, c := range b[:k] {
				l = l<<8 | int(c)
			}
			b = b[k:]
		}
		if l < 0 || l > len(b) {
			return nil
		}
		out = append(out, tlv{tag, b[:l]})
		b = b[l:]
	}
	return out
}

// derFirst parses the first TLV of b, ignoring trailing bytes (padding).
func derFirst(b []byte) (tlv, bool) {
	if len(b) < 2 || b[0]&0x1f == 0x1f {
		return tlv{}, false
	}
	hdr, l := 2, int(b[1])
	if l&0x80 != 0 {
		k := l & 0x7f
		if k == 0 || k > 4 || k+2 > len(b) {
			return tlv{}, false
		}
		l = 0
		for _, c := range b[2 : 2+k] {
			l = l<<8 | int(c)
		}
		hdr = 2 + k
	}
	if l < 0 || hdr+l > len(b) {
		return tlv{}, false
	}
	return tlv{b[0], b[hdr : hdr+l]}, true
}

// pkcs7Times returns the countersignature times in a PKCS#7 ContentInfo:
// those of the signers directly (legacy counterSignature and RFC 3161
// timestamps) followed by those of nested signatures (dual-signed files).
func pkcs7Times(ci []byte, depth int) []time.Time {
	top, ok := derFirst(ci)
	if !ok || top.tag != derSeq {
		return nil
	}
	c := derChildren(top.val)
	if len(c) < 2 || c[0].tag != derOID || string(c[0].val) != string(oidSignedData) || c[1].tag != derCtx0 {
		return nil
	}
	sd, ok := derFirst(c[1].val)
	if !ok || sd.tag != derSeq {
		return nil
	}
	parts := derChildren(sd.val)
	if len(parts) == 0 || parts[len(parts)-1].tag != derSet {
		return nil
	}
	var times, nested []time.Time
	for _, si := range derChildren(parts[len(parts)-1].val) {
		f := derChildren(si.val)
		if si.tag != derSeq || len(f) == 0 || f[len(f)-1].tag != derCtx1 {
			continue
		}
		for _, attr := range derChildren(f[len(f)-1].val) {
			a := derChildren(attr.val)
			if len(a) != 2 || a[0].tag != derOID || a[1].tag != derSet {
				continue
			}
			for _, v := range derChildren(a[1].val) {
				switch string(a[0].val) {
				case string(oidCounterSig):
					if t, ok := counterSigTime(v); ok {
						times = append(times, t)
					}
				case string(oidMSRFC3161):
					if t, ok := tstInfoTime(v); ok {
						times = append(times, t)
					}
				case string(oidMSNestedSig):
					if depth < maxNested {
						// v is a ContentInfo; re-wrap it with its header.
						nested = append(nested, pkcs7Times(derWrap(v), depth+1)...)
					}
				}
			}
		}
	}
	return append(times, nested...)
}

// derWrap re-encodes a TLV (definite length) so derFirst can parse it again.
func derWrap(v tlv) []byte {
	n := len(v.val)
	var hdr []byte
	switch {
	case n < 0x80:
		hdr = []byte{v.tag, byte(n)}
	case n < 0x100:
		hdr = []byte{v.tag, 0x81, byte(n)}
	case n < 0x10000:
		hdr = []byte{v.tag, 0x82, byte(n >> 8), byte(n)}
	default:
		hdr = []byte{v.tag, 0x84, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
	}
	return append(hdr, v.val...)
}

// counterSigTime reads signingTime from the authenticated attributes of a
// counterSignature SignerInfo.
func counterSigTime(si tlv) (time.Time, bool) {
	if si.tag != derSeq {
		return time.Time{}, false
	}
	for _, f := range derChildren(si.val) {
		if f.tag != derCtx0 {
			continue
		}
		for _, attr := range derChildren(f.val) {
			a := derChildren(attr.val)
			if len(a) != 2 || a[0].tag != derOID || string(a[0].val) != string(oidSigningTime) || a[1].tag != derSet {
				continue
			}
			if v := derChildren(a[1].val); len(v) == 1 {
				return derTime(v[0])
			}
		}
	}
	return time.Time{}, false
}

// tstInfoTime reads genTime from the TSTInfo inside an RFC 3161 timestamp
// token (a SignedData ContentInfo).
func tstInfoTime(ci tlv) (time.Time, bool) {
	c := derChildren(ci.val)
	if len(c) < 2 || c[1].tag != derCtx0 {
		return time.Time{}, false
	}
	sd, ok := derFirst(c[1].val)
	if !ok {
		return time.Time{}, false
	}
	parts := derChildren(sd.val)
	if len(parts) < 3 || parts[2].tag != derSeq { // encapContentInfo
		return time.Time{}, false
	}
	enc := derChildren(parts[2].val)
	if len(enc) < 2 || enc[1].tag != derCtx0 {
		return time.Time{}, false
	}
	oct, ok := derFirst(enc[1].val)
	if !ok || oct.tag != derOctet {
		return time.Time{}, false
	}
	tst, ok := derFirst(oct.val)
	if !ok || tst.tag != derSeq {
		return time.Time{}, false
	}
	// version, policy, messageImprint, serialNumber, genTime
	if f := derChildren(tst.val); len(f) >= 5 {
		return derTime(f[4])
	}
	return time.Time{}, false
}

// derTime parses a UTCTime or GeneralizedTime.
func derTime(v tlv) (time.Time, bool) {
	s := string(v.val)
	for i := range s { // drop fractional seconds
		if s[i] == '.' {
			j := i + 1
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			s = s[:i] + s[j:]
			break
		}
	}
	var layouts []string
	switch v.tag {
	case derUTC:
		layouts = []string{"060102150405Z", "0601021504Z"}
	case derGenT:
		layouts = []string{"20060102150405Z", "200601021504Z"}
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}
