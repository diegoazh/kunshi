package engine

import (
	"path/filepath"
	"regexp"
	"strings"
)

// changedHeader starts gentle-ai's list of the files a sync changed, one
// "  - <absolute path>" line each. Output in any other shape lists nothing.
var changedHeader = regexp.MustCompile(`^Sync actions executed: \d+ files? changed$`)

// listedPaths returns the files gentle-ai's output says it changed.
func listedPaths(output string) []string {
	var out []string
	listing := false
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		if changedHeader.MatchString(line) {
			listing = true
			continue
		}
		p, item := strings.CutPrefix(line, "  - ")
		if listing = listing && item && filepath.IsAbs(p); listing {
			out = append(out, p)
		}
	}
	return out
}

// attributed names the top-level entries of the profile root below which
// gentle-ai listed a file. roots are the spellings of the root it may use.
func attributed(output string, roots []string) map[string]bool {
	names := map[string]bool{}
	for _, p := range listedPaths(output) {
		for _, root := range roots {
			rel, err := filepath.Rel(root, p)
			if err != nil || rel == "." || !filepath.IsLocal(rel) {
				continue
			}
			name, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
			names[name] = true
		}
	}
	return names
}
