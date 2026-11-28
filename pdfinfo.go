package main

// Structured lookup of the PDF Info dictionary: follows startxref through
// classic xref tables and xref streams, and reads the Info object from either
// the file body or a compressed object stream. Encrypted files are supported
// when the user password is empty (see pdfcrypt.go); filters other than
// FlateDecode are not supported (callers fall back to a raw scan).

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"errors"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var errPDF = errors.New("pdf: unsupported or malformed structure")

const pdfMaxStream = 64 << 20

type (
	pdfRef  struct{ num, gen int }
	pdfName string
	pdfStr  []byte
	pdfDict map[string]any
)

type pdfParser struct {
	b []byte
	p int
}

func isWS(c byte) bool    { return c == 0 || c == '\t' || c == '\n' || c == '\f' || c == '\r' || c == ' ' }
func isDelim(c byte) bool { return strings.IndexByte("()<>[]{}/%", c) >= 0 }

func (q *pdfParser) skip() {
	for q.p < len(q.b) {
		c := q.b[q.p]
		switch {
		case isWS(c):
			q.p++
		case c == '%':
			for q.p < len(q.b) && q.b[q.p] != '\n' && q.b[q.p] != '\r' {
				q.p++
			}
		default:
			return
		}
	}
}

// token reads a run of regular characters.
func (q *pdfParser) token() string {
	s := q.p
	for q.p < len(q.b) && !isWS(q.b[q.p]) && !isDelim(q.b[q.p]) {
		q.p++
	}
	return string(q.b[s:q.p])
}

func (q *pdfParser) name() string {
	t := q.token()
	if !strings.Contains(t, "#") {
		return t
	}
	var out []byte
	for i := 0; i < len(t); i++ {
		if t[i] == '#' && i+2 < len(t) {
			if v, err := strconv.ParseUint(t[i+1:i+3], 16, 8); err == nil {
				out = append(out, byte(v))
				i += 2
				continue
			}
		}
		out = append(out, t[i])
	}
	return string(out)
}

func (q *pdfParser) tryRef(n int) (pdfRef, bool) {
	save := q.p
	q.skip()
	if g, err := strconv.Atoi(q.token()); err == nil && g >= 0 {
		q.skip()
		if q.p < len(q.b) && q.b[q.p] == 'R' && (q.p+1 == len(q.b) || isWS(q.b[q.p+1]) || isDelim(q.b[q.p+1])) {
			q.p++
			return pdfRef{n, g}, true
		}
	}
	q.p = save
	return pdfRef{}, false
}

func (q *pdfParser) value(depth int) (any, error) {
	if depth > 32 {
		return nil, errPDF
	}
	q.skip()
	if q.p >= len(q.b) {
		return nil, errPDF
	}
	switch c := q.b[q.p]; {
	case c == '/':
		q.p++
		return pdfName(q.name()), nil
	case c == '<' && q.p+1 < len(q.b) && q.b[q.p+1] == '<':
		q.p += 2
		d := pdfDict{}
		for {
			q.skip()
			if q.p+1 < len(q.b) && q.b[q.p] == '>' && q.b[q.p+1] == '>' {
				q.p += 2
				return d, nil
			}
			if q.p >= len(q.b) || q.b[q.p] != '/' {
				return nil, errPDF
			}
			q.p++
			k := q.name()
			v, err := q.value(depth + 1)
			if err != nil {
				return nil, err
			}
			d[k] = v
		}
	case c == '<':
		q.p++
		var hex []byte
		for ; q.p < len(q.b) && q.b[q.p] != '>'; q.p++ {
			if !isWS(q.b[q.p]) {
				hex = append(hex, q.b[q.p])
			}
		}
		if q.p >= len(q.b) {
			return nil, errPDF
		}
		q.p++
		if len(hex)%2 == 1 {
			hex = append(hex, '0')
		}
		out := make([]byte, len(hex)/2)
		for i := range out {
			v, err := strconv.ParseUint(string(hex[2*i:2*i+2]), 16, 8)
			if err != nil {
				return nil, errPDF
			}
			out[i] = byte(v)
		}
		return pdfStr(out), nil
	case c == '(':
		q.p++
		var out []byte
		for nest := 1; ; q.p++ {
			if q.p >= len(q.b) {
				return nil, errPDF
			}
			c := q.b[q.p]
			switch {
			case c == '(':
				nest++
				out = append(out, c)
			case c == ')':
				if nest--; nest == 0 {
					q.p++
					return pdfStr(out), nil
				}
				out = append(out, c)
			case c == '\\' && q.p+1 < len(q.b):
				q.p++
				e := q.b[q.p]
				switch {
				case e == 'n':
					out = append(out, '\n')
				case e == 'r':
					out = append(out, '\r')
				case e == 't':
					out = append(out, '\t')
				case e == 'b':
					out = append(out, '\b')
				case e == 'f':
					out = append(out, '\f')
				case e >= '0' && e <= '7':
					v := int(e - '0')
					for i := 0; i < 2 && q.p+1 < len(q.b) && q.b[q.p+1] >= '0' && q.b[q.p+1] <= '7'; i++ {
						q.p++
						v = v*8 + int(q.b[q.p]-'0')
					}
					out = append(out, byte(v))
				case e == '\r':
					if q.p+1 < len(q.b) && q.b[q.p+1] == '\n' {
						q.p++
					}
				case e == '\n':
				default:
					out = append(out, e)
				}
			default:
				out = append(out, c)
			}
		}
	case c == '[':
		q.p++
		var a []any
		for {
			q.skip()
			if q.p >= len(q.b) {
				return nil, errPDF
			}
			if q.b[q.p] == ']' {
				q.p++
				return a, nil
			}
			v, err := q.value(depth + 1)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
	case isDelim(c):
		return nil, errPDF
	}
	tok := q.token()
	if tok == "" {
		return nil, errPDF
	}
	n, err := strconv.Atoi(tok)
	if err != nil {
		if fl, err := strconv.ParseFloat(tok, 64); err == nil && tok[0] != 'i' && tok[0] != 'I' && tok[0] != 'n' && tok[0] != 'N' {
			return fl, nil
		}
		return tok, nil // keyword
	}
	if n >= 0 {
		if r, ok := q.tryRef(n); ok {
			return r, nil
		}
	}
	return n, nil
}

func pdfReadAt(f *os.File, off, n int64) []byte {
	if off < 0 || n <= 0 {
		return nil
	}
	b := make([]byte, n)
	m, _ := f.ReadAt(b, off)
	return b[:m]
}

// pdfObjAt parses the indirect object at off, returning its number, its
// dictionary and (if it has one) the raw stream data.
func pdfObjAt(f *os.File, off int64) (int, int, pdfDict, []byte, error) {
	chunk := pdfReadAt(f, off, 1<<16)
	q := &pdfParser{b: chunk}
	q.skip()
	num, err := strconv.Atoi(q.token())
	if err != nil {
		return 0, 0, nil, nil, errPDF
	}
	q.skip()
	gen, err := strconv.Atoi(q.token())
	if err != nil {
		return 0, 0, nil, nil, errPDF
	}
	q.skip()
	if q.token() != "obj" {
		return 0, 0, nil, nil, errPDF
	}
	v, err := q.value(0)
	d, ok := v.(pdfDict)
	if err != nil || !ok {
		return 0, 0, nil, nil, errPDF
	}
	q.skip()
	if !bytes.HasPrefix(chunk[q.p:], []byte("stream")) {
		return num, gen, d, nil, nil
	}
	q.p += 6
	if bytes.HasPrefix(chunk[q.p:], []byte("\r\n")) {
		q.p += 2
	} else if q.p < len(chunk) && (chunk[q.p] == '\n' || chunk[q.p] == '\r') {
		q.p++
	}
	start := off + int64(q.p)
	if l, ok := d["Length"].(int); ok && l >= 0 && l <= pdfMaxStream {
		data := pdfReadAt(f, start, int64(l))
		if len(data) != l {
			return 0, 0, nil, nil, errPDF
		}
		return num, gen, d, data, nil
	}
	// Indirect or bogus /Length: look for the terminator instead.
	buf := pdfReadAt(f, start, 8<<20)
	i := bytes.Index(buf, []byte("endstream"))
	if i < 0 {
		return 0, 0, nil, nil, errPDF
	}
	return num, gen, d, bytes.TrimRight(buf[:i], "\r\n"), nil
}

func pdfInts(v any) []int {
	a, _ := v.([]any)
	out := make([]int, 0, len(a))
	for _, e := range a {
		n, ok := e.(int)
		if !ok {
			return nil
		}
		out = append(out, n)
	}
	return out
}

// pdfDecode undoes FlateDecode (and PNG predictors) on a stream.
func pdfDecode(d pdfDict, data []byte) ([]byte, error) {
	filter, parms := d["Filter"], d["DecodeParms"]
	if a, ok := filter.([]any); ok {
		if len(a) > 1 {
			return nil, errPDF
		}
		filter = nil
		if len(a) == 1 {
			filter = a[0]
		}
		if pa, ok := parms.([]any); ok {
			parms = nil
			if len(pa) == 1 {
				parms = pa[0]
			}
		}
	}
	if filter == nil {
		return data, nil
	}
	if n, _ := filter.(pdfName); n != "FlateDecode" && n != "Fl" {
		return nil, errPDF
	}
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	out, err := io.ReadAll(io.LimitReader(zr, pdfMaxStream))
	if err != nil && len(out) == 0 {
		return nil, err
	}
	pd, _ := parms.(pdfDict)
	pred, _ := pd["Predictor"].(int)
	if pred <= 1 {
		return out, nil
	}
	if pred < 10 {
		return nil, errPDF
	}
	geti := func(k string, def int) int {
		if v, ok := pd[k].(int); ok && v > 0 {
			return v
		}
		return def
	}
	colors, bpc, cols := geti("Colors", 1), geti("BitsPerComponent", 8), geti("Columns", 1)
	bpp := max(1, colors*bpc/8)
	rl := (colors*bpc*cols + 7) / 8
	var res []byte
	prev := make([]byte, rl)
	for i := 0; i+1+rl <= len(out); i += 1 + rl {
		ft, row := out[i], append([]byte(nil), out[i+1:i+1+rl]...)
		for j := range row {
			var a, b, c byte
			if j >= bpp {
				a, c = row[j-bpp], prev[j-bpp]
			}
			b = prev[j]
			switch ft {
			case 0:
			case 1:
				row[j] += a
			case 2:
				row[j] += b
			case 3:
				row[j] += byte((int(a) + int(b)) / 2)
			case 4:
				p := int(a) + int(b) - int(c)
				pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
				switch {
				case pa <= pb && pa <= pc:
					row[j] += a
				case pb <= pc:
					row[j] += b
				default:
					row[j] += c
				}
			default:
				return nil, errPDF
			}
		}
		res = append(res, row...)
		prev = row
	}
	return res, nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

type pdfXEnt struct {
	typ  int // 0 free, 1 at offset a, 2 in object stream a at index b
	a, b int64
}

type pdfSect struct {
	trailer pdfDict
	ent     pdfXEnt
	found   bool
}

// pdfSection parses one xref section (table or stream) at off. If want >= 0
// the entry for that object number is returned when present.
func pdfSection(f *os.File, size, off int64, want int) (pdfSect, error) {
	var s pdfSect
	head := pdfReadAt(f, off, 32)
	hq := &pdfParser{b: head}
	hq.skip()
	if bytes.HasPrefix(head[hq.p:], []byte("xref")) {
		br := bufio.NewReaderSize(io.NewSectionReader(f, off, size-off), 1<<16)
		tok := func() (string, error) {
			var sb []byte
			for {
				c, err := br.ReadByte()
				if err != nil {
					if len(sb) > 0 {
						return string(sb), nil
					}
					return "", err
				}
				if isWS(c) {
					if len(sb) > 0 {
						return string(sb), nil
					}
					continue
				}
				sb = append(sb, c)
			}
		}
		if t, err := tok(); err != nil || t != "xref" {
			return s, errPDF
		}
		for {
			t, err := tok()
			if err != nil {
				return s, errPDF
			}
			if t == "trailer" {
				break
			}
			first, err1 := strconv.Atoi(t)
			ct, err2 := tok()
			count, err3 := strconv.Atoi(ct)
			if err1 != nil || err2 != nil || err3 != nil || count < 0 {
				return s, errPDF
			}
			for i := 0; i < count; i++ {
				o, e1 := tok()
				_, e2 := tok()
				k, e3 := tok()
				if e1 != nil || e2 != nil || e3 != nil {
					return s, errPDF
				}
				if want >= 0 && first+i == want && !s.found {
					n, err := strconv.ParseInt(o, 10, 64)
					if err != nil {
						return s, errPDF
					}
					s.found = true
					if k == "n" {
						s.ent = pdfXEnt{typ: 1, a: n}
					}
				}
			}
		}
		rest, _ := io.ReadAll(io.LimitReader(br, 1<<16))
		v, err := (&pdfParser{b: rest}).value(0)
		d, ok := v.(pdfDict)
		if err != nil || !ok {
			return s, errPDF
		}
		s.trailer = d
		return s, nil
	}

	_, _, d, raw, err := pdfObjAt(f, off)
	if err != nil {
		return s, err
	}
	if t, _ := d["Type"].(pdfName); t != "XRef" {
		return s, errPDF
	}
	s.trailer = d
	if want < 0 {
		return s, nil
	}
	data, err := pdfDecode(d, raw)
	if err != nil {
		return s, err
	}
	w := pdfInts(d["W"])
	if len(w) != 3 || w[0] < 0 || w[1] < 0 || w[2] < 0 {
		return s, errPDF
	}
	idx := pdfInts(d["Index"])
	if len(idx) == 0 {
		sz, _ := d["Size"].(int)
		idx = []int{0, sz}
	}
	rl := w[0] + w[1] + w[2]
	if rl == 0 {
		return s, errPDF
	}
	field := func(b []byte) int64 {
		var v int64
		for _, c := range b {
			v = v<<8 | int64(c)
		}
		return v
	}
	pos := 0
	for i := 0; i+1 < len(idx); i += 2 {
		for n := idx[i]; n < idx[i]+idx[i+1]; n++ {
			if pos+rl > len(data) {
				return s, nil
			}
			if n == want {
				row := data[pos : pos+rl]
				typ := int64(1)
				if w[0] > 0 {
					typ = field(row[:w[0]])
				}
				s.found = true
				s.ent = pdfXEnt{typ: int(typ), a: field(row[w[0] : w[0]+w[1]]), b: field(row[w[0]+w[1]:])}
				if typ > 2 {
					s.ent.typ = 0
				}
				return s, nil
			}
			pos += rl
		}
	}
	return s, nil
}

// pdfWalk follows the xref chain from start, newest section first. It returns
// the first /Info reference seen and, if want >= 0, the newest entry for it.
func pdfWalk(f *os.File, size, start int64, want int) (info *pdfRef, enc pdfDict, ent pdfXEnt, found bool, err error) {
	queue := []int64{start}
	seen := map[int64]bool{}
	for len(queue) > 0 && len(seen) < 1000 {
		off := queue[0]
		queue = queue[1:]
		if seen[off] || off < 0 || off >= size {
			continue
		}
		seen[off] = true
		s, e := pdfSection(f, size, off, want)
		if e != nil {
			if found {
				break
			}
			return nil, nil, ent, false, e
		}
		if !found && s.found {
			ent, found = s.ent, true
		}
		if info == nil {
			if r, ok := s.trailer["Info"].(pdfRef); ok {
				info = &r
			}
		}
		if enc == nil && s.trailer["Encrypt"] != nil {
			enc = s.trailer
		}
		if (want < 0 && info != nil) || (want >= 0 && found) {
			break
		}
		if x, ok := s.trailer["XRefStm"].(int); ok {
			queue = append(queue, int64(x))
		}
		if p, ok := s.trailer["Prev"].(int); ok {
			queue = append(queue, int64(p))
		}
	}
	return info, enc, ent, found, nil
}

// pdfCryptFor builds the decryptor from the trailer's /Encrypt (inline or
// indirect) and /ID.
func pdfCryptFor(f *os.File, size, start int64, tr pdfDict) (*pdfCrypt, error) {
	var id []byte
	if a, _ := tr["ID"].([]any); len(a) > 0 {
		s, _ := a[0].(pdfStr)
		id = s
	}
	switch e := tr["Encrypt"].(type) {
	case pdfDict:
		return newPdfCrypt(e, id)
	case pdfRef:
		_, _, ent, found, err := pdfWalk(f, size, start, e.num)
		if err != nil || !found || ent.typ != 1 {
			return nil, errPDF
		}
		num, _, d, _, err := pdfObjAt(f, ent.a)
		if err != nil || num != e.num {
			return nil, errPDF
		}
		return newPdfCrypt(d, id)
	}
	return nil, errPDF
}

func pdfInfoDict(f *os.File, size int64) (pdfDict, error) {
	n := min(size, 2048)
	tail := pdfReadAt(f, size-n, n)
	i := bytes.LastIndex(tail, []byte("startxref"))
	if i < 0 {
		return nil, errPDF
	}
	q := &pdfParser{b: tail[i+len("startxref"):]}
	q.skip()
	start, err := strconv.ParseInt(q.token(), 10, 64)
	if err != nil {
		return nil, errPDF
	}
	info, enc, _, _, err := pdfWalk(f, size, start, -1)
	if err != nil || info == nil {
		return nil, errPDF
	}
	_, _, ent, found, err := pdfWalk(f, size, start, info.num)
	if err != nil || !found {
		return nil, errPDF
	}
	var cr *pdfCrypt
	if enc != nil {
		if cr, err = pdfCryptFor(f, size, start, enc); err != nil {
			return nil, err
		}
	}
	switch ent.typ {
	case 1:
		num, gen, d, _, err := pdfObjAt(f, ent.a)
		if err != nil || num != info.num {
			return nil, errPDF
		}
		if cr != nil {
			// Strings in a directly stored object are encrypted individually.
			for k, v := range d {
				if s, ok := v.(pdfStr); ok {
					if d[k] = pdfStr(cr.decrypt(s, num, gen, true)); d[k] == nil {
						delete(d, k)
					}
				}
			}
		}
		return d, nil
	case 2:
		_, _, sent, sfound, err := pdfWalk(f, size, start, int(ent.a))
		if err != nil || !sfound || sent.typ != 1 {
			return nil, errPDF
		}
		snum, sgen, sd, raw, err := pdfObjAt(f, sent.a)
		if err != nil || snum != int(ent.a) {
			return nil, errPDF
		}
		if cr != nil {
			// The object stream is encrypted as a whole; strings inside are not.
			if raw = cr.decrypt(raw, snum, sgen, false); raw == nil {
				return nil, errPDF
			}
		}
		data, err := pdfDecode(sd, raw)
		if err != nil {
			return nil, err
		}
		cnt, _ := sd["N"].(int)
		first, _ := sd["First"].(int)
		if first < 0 || first > len(data) {
			return nil, errPDF
		}
		hq := &pdfParser{b: data[:first]}
		for i := 0; i < cnt; i++ {
			hq.skip()
			on, e1 := strconv.Atoi(hq.token())
			hq.skip()
			oo, e2 := strconv.Atoi(hq.token())
			if e1 != nil || e2 != nil {
				return nil, errPDF
			}
			if on != info.num {
				continue
			}
			if oo < 0 || first+oo > len(data) {
				return nil, errPDF
			}
			v, err := (&pdfParser{b: data, p: first + oo}).value(0)
			d, ok := v.(pdfDict)
			if err != nil || !ok {
				return nil, errPDF
			}
			return d, nil
		}
	}
	return nil, errPDF
}

var pdfStrDateRe = regexp.MustCompile(`^\s*(?:D:)?(\d{4,14})(Z|[+-]\d\d(?:'?\d\d'?)?)?`)

// pdfInfoDate returns /ModDate, else /CreationDate, from the Info dictionary
// reached via the xref chain.
func pdfInfoDate(f *os.File, size int64) (time.Time, string, bool) {
	d, err := pdfInfoDict(f, size)
	if err != nil {
		return time.Time{}, "", false
	}
	for _, key := range []string{"ModDate", "CreationDate"} {
		s, ok := d[key].(pdfStr)
		if !ok {
			continue
		}
		if len(s) >= 2 && s[0] == 0xFE && s[1] == 0xFF { // UTF-16BE
			var r []byte
			for i := 3; i < len(s); i += 2 {
				r = append(r, s[i])
			}
			s = r
		}
		if m := pdfStrDateRe.FindSubmatch(s); m != nil {
			if t, ok := parsePDFDate(string(m[1]), string(m[2])); ok {
				return t, "PDF /" + key, true
			}
		}
	}
	return time.Time{}, "", false
}
