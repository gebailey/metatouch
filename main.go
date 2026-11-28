// metatouch sets file modification times from dates stored inside the files.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// naiveLoc is used for timestamps that carry no timezone information
// (EXIF without OffsetTime, ZIP/DOS times, PDF dates without an offset).
var naiveLoc = time.Local

var (
	errNoDate      = errors.New("no usable date in metadata")
	errUnsupported = errors.New("unsupported file type")
)

type options struct {
	dryRun, verbose, recurse bool
}

// handler extracts a date from a file positioned at offset 0.
// It returns the time and a short description of where it came from.
type handler func(f *os.File, size int64) (time.Time, string, error)

var handlers = map[string]handler{
	"jpeg":  jpegDate,
	"png":   pngDate,
	"pdf":   pdfDate,
	"zip":   zipDate,
	"rpm":   rpmDate,
	"mp4":   mp4Date,
	"gzip":  gzipDate,
	"bzip2": bzip2Date,
	"tar":   tarDate,
}

// detect identifies the file type from its first bytes.
func detect(head []byte) string {
	has := func(off int, s string) bool {
		return len(head) >= off+len(s) && string(head[off:off+len(s)]) == s
	}
	switch {
	case has(0, "\xff\xd8\xff"):
		return "jpeg"
	case has(0, "\x89PNG\r\n\x1a\n"):
		return "png"
	case has(0, "\xed\xab\xee\xdb"):
		return "rpm"
	case has(0, "PK\x03\x04"), has(0, "PK\x05\x06"):
		return "zip"
	case has(0, "\x1f\x8b"):
		return "gzip"
	case has(0, "BZh") && len(head) > 3 && head[3] >= '1' && head[3] <= '9' && has(4, "1AY&SY"):
		return "bzip2"
	case has(257, "ustar"):
		return "tar"
	case has(4, "ftyp"), has(4, "moov"), has(4, "mdat"), has(4, "wide"), has(4, "free"), has(4, "skip"):
		return "mp4"
	}
	// PDF spec allows the header anywhere in the first 1024 bytes.
	for i := 0; i+5 <= len(head); i++ {
		if has(i, "%PDF-") {
			return "pdf"
		}
	}
	return ""
}

// process updates one file. changed reports whether the mtime differs from
// (or, in dry-run mode, would differ from) the metadata date.
func process(path string, o *options) (msg string, changed bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", false, err
	}
	if !st.Mode().IsRegular() {
		return "", false, errUnsupported
	}
	head := make([]byte, 1024)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", false, err
	}
	kind := detect(head[:n])
	if kind == "" {
		return "", false, errUnsupported
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", false, err
	}
	t, src, err := handlers[kind](f, st.Size())
	if err != nil {
		return "", false, fmt.Errorf("%s: %w", kind, err)
	}
	desc := fmt.Sprintf("%s  [%s: %s]", t.Format("2006-01-02 15:04:05 -0700"), kind, src)
	if t.Truncate(time.Second).Equal(st.ModTime().Truncate(time.Second)) {
		return "unchanged " + desc, false, nil
	}
	if o.dryRun {
		return "would set " + desc, true, nil
	}
	// A zero atime leaves the access time untouched.
	if err := os.Chtimes(path, time.Time{}, t); err != nil {
		return "", false, err
	}
	return "set " + desc, true, nil
}

func main() {
	var o options
	var utc bool
	flag.BoolVar(&o.dryRun, "n", false, "dry run: show what would change, modify nothing")
	flag.BoolVar(&o.verbose, "v", false, "also report unchanged and skipped files")
	flag.BoolVar(&o.recurse, "r", false, "recurse into directories")
	flag.BoolVar(&utc, "utc", false, "treat timestamps without timezone info as UTC instead of local time")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: metatouch [-n] [-v] [-r] [-utc] file|dir ...\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	if utc {
		naiveLoc = time.UTC
	}

	failed := false
	handle := func(p string) {
		msg, changed, err := process(p, &o)
		switch {
		case errors.Is(err, errUnsupported), errors.Is(err, errNoDate):
			if o.verbose {
				fmt.Printf("%s: skipped: %v\n", p, err)
			}
		case err != nil:
			fmt.Fprintf(os.Stderr, "%s: %v\n", p, err)
			failed = true
		case changed || o.verbose:
			fmt.Printf("%s: %s\n", p, msg)
		}
	}

	for _, arg := range flag.Args() {
		st, err := os.Stat(arg)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			failed = true
			continue
		}
		if !st.IsDir() {
			handle(arg)
			continue
		}
		if !o.recurse {
			fmt.Fprintf(os.Stderr, "%s: is a directory (use -r)\n", arg)
			failed = true
			continue
		}
		filepath.WalkDir(arg, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				failed = true
				return nil
			}
			if d.Type().IsRegular() {
				handle(p)
			}
			return nil
		})
	}
	if failed {
		os.Exit(1)
	}
}
