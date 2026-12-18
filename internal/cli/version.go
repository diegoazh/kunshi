package cli

import (
	"regexp"
	"runtime/debug"
	"strings"
)

// Version is set by release builds: -ldflags "-X github.com/diegoazh/kunshi/internal/cli.Version=1.2.3".
// When empty, the version comes from the build information.
var Version string

// readBuildInfo is a variable so tests can supply build information.
var readBuildInfo = debug.ReadBuildInfo

// pseudoVersion matches the three pseudo-version forms Go stamps on a build
// from an untagged commit (see "go help modules"), with optional build metadata:
//
//	vX.0.0-yyyymmddhhmmss-abcdef123456
//	vX.Y.Z-pre.0.yyyymmddhhmmss-abcdef123456
//	vX.Y.(Z+1)-0.yyyymmddhhmmss-abcdef123456
var pseudoVersion = regexp.MustCompile(`^v\d+\.(?:0\.0-|\d+\.\d+-(?:[^+]*\.)?0\.)\d{14}-[0-9a-f]{12}(?:\+[0-9A-Za-z.-]+)?$`)

// versionString answers with override when set, else with the module version
// of a tagged install (go install ...@vX.Y.Z), else with "devel" and the short
// commit, plus "-dirty" for a build from a modified tree.
func versionString(override string, read func() (*debug.BuildInfo, bool)) string {
	if override != "" {
		return override
	}
	bi, ok := read()
	if !ok {
		return "devel"
	}
	if v := bi.Main.Version; v != "" && v != "(devel)" && !strings.Contains(v, "+dirty") && !pseudoVersion.MatchString(v) {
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
	if rev == "" {
		return "devel"
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	return "devel (" + rev + dirty + ")"
}
