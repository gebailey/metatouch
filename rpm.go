package main

import (
	"encoding/binary"
	"os"
	"time"
)

const (
	rpmTagBuildTime = 1006
	rpmTypeInt32    = 4
	rpmMaxIndex     = 1 << 16
	rpmMaxStore     = 1 << 28
)

var rpmHeaderMagic = []byte{0x8e, 0xad, 0xe8, 0x01}

// rpmHeader reads the header structure at pos and returns the offset of its
// data store and the store size, plus the index entries.
func rpmHeader(f *os.File, size, pos int64) (index []byte, storeStart int64, storeLen uint32, err error) {
	var intro [16]byte
	if n, _ := f.ReadAt(intro[:], pos); n < 16 || string(intro[:4]) != string(rpmHeaderMagic) {
		return nil, 0, 0, errNoDate
	}
	nindex := binary.BigEndian.Uint32(intro[8:])
	storeLen = binary.BigEndian.Uint32(intro[12:])
	if nindex > rpmMaxIndex || storeLen > rpmMaxStore {
		return nil, 0, 0, errNoDate
	}
	storeStart = pos + 16 + int64(nindex)*16
	if storeStart+int64(storeLen) > size {
		return nil, 0, 0, errNoDate
	}
	index = make([]byte, int(nindex)*16)
	if n, _ := f.ReadAt(index, pos+16); n < len(index) {
		return nil, 0, 0, errNoDate
	}
	return index, storeStart, storeLen, nil
}

// rpmDate returns the package BUILDTIME from the main header, as
// `rpm -qp --qf '%{BUILDTIME}'` does, without verifying digests or signatures.
func rpmDate(f *os.File, size int64) (time.Time, string, error) {
	// 96-byte lead, then the signature header padded to an 8-byte boundary,
	// then the main header.
	pos := int64(96)
	_, store, slen, err := rpmHeader(f, size, pos)
	if err != nil {
		return time.Time{}, "", err
	}
	pos = (store + int64(slen) + 7) &^ 7

	index, store, slen, err := rpmHeader(f, size, pos)
	if err != nil {
		return time.Time{}, "", err
	}
	for i := 0; i+16 <= len(index); i += 16 {
		e := index[i : i+16]
		if binary.BigEndian.Uint32(e) != rpmTagBuildTime || binary.BigEndian.Uint32(e[4:]) != rpmTypeInt32 {
			continue
		}
		off := binary.BigEndian.Uint32(e[8:])
		if uint64(off)+4 > uint64(slen) {
			break
		}
		var b [4]byte
		if n, _ := f.ReadAt(b[:], store+int64(off)); n < 4 {
			break
		}
		v := binary.BigEndian.Uint32(b[:])
		if v == 0 {
			break
		}
		return time.Unix(int64(v), 0), "RPM BUILDTIME", nil
	}
	return time.Time{}, "", errNoDate
}
