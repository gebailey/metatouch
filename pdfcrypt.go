package main

// Decryption for PDFs protected with the Standard security handler and an
// empty user password (the usual "owner restrictions only" case). Supports
// RC4 (V1/V2/V4), AES-128 (AESV2) and AES-256 (AESV3, R5 and R6). Files that
// need a real password fail the key check and are reported as unsupported.

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rc4"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"hash"
)

var pdfPad = []byte{
	0x28, 0xBF, 0x4E, 0x5E, 0x4E, 0x75, 0x8A, 0x41, 0x64, 0x00, 0x4E, 0x56, 0xFF, 0xFA, 0x01, 0x08,
	0x2E, 0x2E, 0x00, 0xB6, 0xD0, 0x68, 0x3E, 0x80, 0x2F, 0x0C, 0xA9, 0xFE, 0x64, 0x53, 0x69, 0x7A,
}

type pdfMethod int

const (
	methodNone pdfMethod = iota
	methodRC4
	methodAES
)

type pdfCrypt struct {
	key         []byte
	v5          bool
	str, stream pdfMethod
}

func pdfMD5(parts ...[]byte) []byte {
	h := md5.New()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

func pdfRC4(key, data []byte) []byte {
	c, err := rc4.NewCipher(key)
	if err != nil {
		return nil
	}
	out := make([]byte, len(data))
	c.XORKeyStream(out, data)
	return out
}

func pdfCryptMethod(enc pdfDict, which string) pdfMethod {
	name, _ := enc[which].(pdfName)
	if name == "" || name == "Identity" {
		return methodNone
	}
	cf, _ := enc["CF"].(pdfDict)
	f, _ := cf[string(name)].(pdfDict)
	switch m, _ := f["CFM"].(pdfName); m {
	case "V2":
		return methodRC4
	case "AESV2", "AESV3":
		return methodAES
	}
	return methodNone
}

// newPdfCrypt derives the file key from the empty user password and checks it
// against /U. id is the first element of the trailer /ID array.
func newPdfCrypt(enc pdfDict, id []byte) (*pdfCrypt, error) {
	if f, _ := enc["Filter"].(pdfName); f != "Standard" {
		return nil, errPDF
	}
	v, _ := enc["V"].(int)
	r, _ := enc["R"].(int)
	o, _ := enc["O"].(pdfStr)
	u, _ := enc["U"].(pdfStr)
	pv, _ := enc["P"].(int)
	c := &pdfCrypt{}
	switch v {
	case 1, 2:
		c.str, c.stream = methodRC4, methodRC4
	case 4, 5:
		c.str, c.stream = pdfCryptMethod(enc, "StrF"), pdfCryptMethod(enc, "StmF")
	default:
		return nil, errPDF
	}

	if r >= 5 {
		ue, _ := enc["UE"].(pdfStr)
		if v != 5 || len(u) < 48 || len(ue) < 32 {
			return nil, errPDF
		}
		var hash func(salt []byte) []byte
		if r == 5 {
			hash = func(salt []byte) []byte { s := sha256.Sum256(salt); return s[:] }
		} else {
			hash = pdfHash2B
		}
		if !bytes.Equal(hash(u[32:40]), u[:32]) {
			return nil, errPDF
		}
		blk, err := aes.NewCipher(hash(u[40:48]))
		if err != nil {
			return nil, errPDF
		}
		c.key = make([]byte, 32)
		cipher.NewCBCDecrypter(blk, make([]byte, 16)).CryptBlocks(c.key, ue[:32])
		c.v5 = true
		return c, nil
	}

	if r < 2 || r > 4 || len(o) < 32 || len(u) < 16 {
		return nil, errPDF
	}
	n := 5
	if r >= 3 {
		bits, ok := enc["Length"].(int)
		if !ok {
			bits = 40
		}
		if v == 4 {
			bits = 128
		}
		n = bits / 8
		if n < 5 || n > 16 {
			return nil, errPDF
		}
	}
	var p [4]byte
	binary.LittleEndian.PutUint32(p[:], uint32(int64(pv)))
	parts := [][]byte{pdfPad, o[:32], p[:], id}
	if em, ok := enc["EncryptMetadata"].(bool); r >= 4 && ok && !em {
		parts = append(parts, []byte{0xff, 0xff, 0xff, 0xff})
	}
	k := pdfMD5(parts...)
	if r >= 3 {
		for i := 0; i < 50; i++ {
			k = pdfMD5(k[:n])
		}
	}
	c.key = k[:n]

	// Verify against /U so a password-protected file is not "decrypted" to junk.
	if r == 2 {
		if !bytes.Equal(pdfRC4(c.key, pdfPad), u[:32]) {
			return nil, errPDF
		}
		return c, nil
	}
	x := pdfRC4(c.key, pdfMD5(pdfPad, id))
	for i := 1; i < 20; i++ {
		kk := make([]byte, len(c.key))
		for j := range kk {
			kk[j] = c.key[j] ^ byte(i)
		}
		x = pdfRC4(kk, x)
	}
	if !bytes.Equal(x, u[:16]) {
		return nil, errPDF
	}
	return c, nil
}

// pdfHash2B is ISO 32000-2 Algorithm 2.B (the R6 hash) with an empty password
// and no user data.
func pdfHash2B(salt []byte) []byte {
	s := sha256.Sum256(salt)
	k := s[:]
	var e []byte
	for i := 0; i < 64 || int(e[len(e)-1]) > i-32; i++ {
		k1 := bytes.Repeat(k, 64)
		blk, _ := aes.NewCipher(k[:16])
		e = make([]byte, len(k1))
		cipher.NewCBCEncrypter(blk, k[16:32]).CryptBlocks(e, k1)
		sum := 0
		for _, b := range e[:16] {
			sum += int(b)
		}
		var h hash.Hash
		switch sum % 3 {
		case 0:
			h = sha256.New()
		case 1:
			h = sha512.New384()
		default:
			h = sha512.New()
		}
		h.Write(e)
		k = h.Sum(nil)
	}
	return k[:32]
}

// decrypt decrypts a string (str=true) or stream belonging to object num/gen.
func (c *pdfCrypt) decrypt(data []byte, num, gen int, str bool) []byte {
	m := c.stream
	if str {
		m = c.str
	}
	if m == methodNone {
		return data
	}
	key := c.key
	if !c.v5 {
		ext := []byte{byte(num), byte(num >> 8), byte(num >> 16), byte(gen), byte(gen >> 8)}
		if m == methodAES {
			ext = append(ext, "sAlT"...)
		}
		key = pdfMD5(key, ext)
		if n := len(c.key) + 5; n < 16 {
			key = key[:n]
		}
	}
	if m == methodRC4 {
		return pdfRC4(key, data)
	}
	if len(data) < 32 || len(data)%16 != 0 {
		return nil
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil
	}
	out := make([]byte, len(data)-16)
	cipher.NewCBCDecrypter(blk, data[:16]).CryptBlocks(out, data[16:])
	if pad := int(out[len(out)-1]); pad >= 1 && pad <= 16 {
		out = out[:len(out)-pad]
	}
	return out
}
