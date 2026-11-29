package main

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
)

// formatInfo describes a supported file type for --formats.
// kind must match a key in handlers (enforced by TestFormatsMatchHandlers).
type formatInfo struct {
	kind, name, date string
}

var formats = []formatInfo{
	{"jpeg", "JPEG", "EXIF DateTimeOriginal/Digitized/DateTime"},
	{"png", "PNG", "tIME chunk, else eXIf chunk"},
	{"pdf", "PDF", "Info /ModDate, else /CreationDate"},
	{"zip", "ZIP, OOXML, ODF, jar, apk", "newest entry; OOXML dcterms:modified; ODF dc:date"},
	{"rpm", "RPM", "build time (header BUILDTIME)"},
	{"deb", "DEB", "build time (ar member mtime)"},
	{"iso", "ISO 9660", "volume modification date, else creation date"},
	{"mp4", "MP4 / MOV", "mvhd modification/creation time"},
	{"gzip", "gzip, tar.gz", "header MTIME, else newest tar entry"},
	{"bzip2", "tar.bz2", "newest tar entry"},
	{"ole", "DOC, XLS, PPT (OLE2)", "SummaryInformation last saved, else created"},
	{"pe", "EXE, DLL (PE)", "Authenticode countersignature time, else COFF link time"},
	{"tar", "tar", "newest entry"},
}

// printFormats lists the supported formats sorted by name, ignoring case.
func printFormats(w io.Writer) {
	sorted := append([]formatInfo(nil), formats...)
	sort.Slice(sorted, func(i, j int) bool {
		return strings.ToLower(sorted[i].name) < strings.ToLower(sorted[j].name)
	})
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "FORMAT\tDATE USED")
	for _, f := range sorted {
		fmt.Fprintf(tw, "%s\t%s\n", f.name, f.date)
	}
	tw.Flush()
}
