package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"fmt"
	"os"
	"testing"
	"time"
)

func hexs(b []byte) string { return fmt.Sprintf("<%X>", b) }

// encPDF builds a classic-xref PDF whose Info /ModDate string is encrypted
// with the empty user password. kind is "rc4" (V2/R3, 128-bit) or "aes256"
// (V5/R6). A corrupt /U simulates a file that needs a real password.
func encPDF(kind string, corruptU bool) []byte {
	const date = "D:20210304050607Z"
	id := []byte("0123456789abcdef")
	var encDict string
	var enc []byte
	switch kind {
	case "rc4":
		o := bytes.Repeat([]byte{0x5a}, 32)
		pv := -4
		c := &pdfCrypt{str: methodRC4, stream: methodRC4}
		// Key per Algorithm 2 (R3, 128-bit).
		k := pdfMD5(pdfPad, o, []byte{0xfc, 0xff, 0xff, 0xff}, id)
		for i := 0; i < 50; i++ {
			k = pdfMD5(k[:16])
		}
		c.key = k[:16]
		// U per Algorithm 5.
		x := pdfRC4(c.key, pdfMD5(pdfPad, id))
		for i := 1; i < 20; i++ {
			kk := make([]byte, 16)
			for j := range kk {
				kk[j] = c.key[j] ^ byte(i)
			}
			x = pdfRC4(kk, x)
		}
		u := append(x, make([]byte, 16)...)
		if corruptU {
			u[0] ^= 1
		}
		enc = c.decrypt([]byte(date), 4, 0, true) // RC4 is symmetric
		encDict = fmt.Sprintf("<</Filter/Standard/V 2/R 3/Length 128/P %d/O %s/U %s>>", pv, hexs(o), hexs(u))
	case "aes256":
		fileKey := bytes.Repeat([]byte{0x11}, 32)
		vsalt, ksalt := []byte("vsalt123"), []byte("ksalt456")
		u := append(append(pdfHash2B(vsalt), vsalt...), ksalt...)
		if corruptU {
			u[0] ^= 1
		}
		ue := make([]byte, 32)
		blk, _ := aes.NewCipher(pdfHash2B(ksalt))
		cipher.NewCBCEncrypter(blk, make([]byte, 16)).CryptBlocks(ue, fileKey)
		// AES-CBC string: IV + PKCS#7-padded ciphertext.
		pad := 16 - len(date)%16
		pt := append([]byte(date), bytes.Repeat([]byte{byte(pad)}, pad)...)
		iv := bytes.Repeat([]byte{0x22}, 16)
		ct := make([]byte, len(pt))
		sb, _ := aes.NewCipher(fileKey)
		cipher.NewCBCEncrypter(sb, iv).CryptBlocks(ct, pt)
		enc = append(iv, ct...)
		encDict = fmt.Sprintf("<</Filter/Standard/V 5/R 6/Length 256/P -4/O %s/U %s/UE %s/CF<</StdCF<</CFM/AESV3/AuthEvent/DocOpen/Length 32>>>>/StmF/StdCF/StrF/StdCF>>",
			hexs(make([]byte, 48)), hexs(u), hexs(ue))
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	o1 := b.Len()
	fmt.Fprintf(&b, "4 0 obj\n<</ModDate%s>>\nendobj\n", hexs(enc))
	o2 := b.Len()
	fmt.Fprintf(&b, "5 0 obj\n%s\nendobj\n", encDict)
	x := b.Len()
	b.WriteString("xref\n0 1\n0000000000 65535 f \n4 2\n")
	fmt.Fprintf(&b, "%010d 00000 n \n%010d 00000 n \n", o1, o2)
	fmt.Fprintf(&b, "trailer\n<</Size 6/Info 4 0 R/Encrypt 5 0 R/ID[%s%s]>>\nstartxref\n%d\n%%%%EOF\n", hexs(id), hexs(id), x)
	return b.Bytes()
}

func TestPDFEncryptedEmptyPassword(t *testing.T) {
	want := time.Date(2021, 3, 4, 5, 6, 7, 0, time.UTC)
	for _, kind := range []string{"rc4", "aes256"} {
		t.Run(kind, func(t *testing.T) {
			check(t, tmpFile(t, "e.pdf", encPDF(kind, false)), want)
		})
	}
}

// A file that needs a real password must not yield a garbage date.
func TestPDFEncryptedNeedsPassword(t *testing.T) {
	for _, kind := range []string{"rc4", "aes256"} {
		t.Run(kind, func(t *testing.T) {
			data := encPDF(kind, true)
			f, err := os.Open(tmpFile(t, "e.pdf", data))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if _, err := pdfInfoDict(f, int64(len(data))); err == nil {
				t.Fatal("expected error for password-protected file")
			}
		})
	}
}
