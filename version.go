package main

import "runtime/debug"

// version can be set at build time:
//
//	go build -ldflags "-X main.version=$(git describe --tags --dirty)" .
var version = ""

// versionString reports the program version. Precedence: the -ldflags value,
// then the module version embedded by `go install ...@vX.Y.Z`, then the VCS
// revision embedded by `go build` in a git checkout, else "dev".
func versionString() string {
	if version != "" {
		return version
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	if v := bi.Main.Version; v != "" && v != "(devel)" {
		return v
	}
	var rev, dirty string
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "-dirty"
			}
		}
	}
	if rev != "" {
		if len(rev) > 12 {
			rev = rev[:12]
		}
		return "dev-" + rev + dirty
	}
	return "dev"
}
