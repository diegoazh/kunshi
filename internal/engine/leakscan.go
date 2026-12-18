package engine

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/leak"
)

// scanLines is the report line for one tree the leak scan read. A note means
// the scan did not cover everything and says so.
func scanLines(what string, files []string, note string) string {
	line := fmt.Sprintf("leak scan: %s: %d file(s) scanned", what, len(files))
	if note != "" {
		line += "; INCOMPLETE: " + note
	}
	return line
}

// scanBeyondManaged is the leak scan for what the backup's managed paths do
// not reach: content a link leads to that the run changed, and new top-level
// entries of the profile root. Both are read without following any link and
// within the limits of the linked-content copy; nothing is written. A limit or
// an unreadable file is reported, never silently skipped.
func (s *syncer) scanBeyondManaged(m *backup.Manifest, pa paths, topBefore map[string]bool, needles []string, home string) (lines []string, failures []string) {
	check := func(what string, files []string, note string) (leaks []string) {
		leaks, unreadable := leak.ScanReadable(files, needles)
		if len(unreadable) > 0 {
			if note != "" {
				note += "; "
			}
			note += fmt.Sprintf("%d file(s) could not be read", len(unreadable))
		}
		lines = append(lines, scanLines(what, files, note))
		return leaks
	}
	for _, set := range m.LinkedScanSets(s.env.StateDir) {
		leaks := check("linked content of "+set.Path, set.Files, set.Note)
		if len(leaks) == 0 {
			continue
		}
		copied := "no copy of it was made"
		if set.Copy != "" {
			copied = "the copy from before the run is in " + set.Copy
		}
		failures = append(failures, fmt.Sprintf("temporary HOME path %s leaked into linked content of %s (-> %s): %s; linked content is not rolled back (this tool never writes through a link) and %s: fix or restore it by hand", home, set.Path, set.Target, strings.Join(leaks, ", "), copied))
	}
	var fresh []string
	for _, name := range newTopLevel(topBefore, listTop(pa.root), pa) {
		files, note := backup.ScanFiles(filepath.Join(pa.root, name))
		fresh = append(fresh, check("new top-level entry "+name, files, note)...)
	}
	if len(fresh) > 0 {
		failures = append(failures, fmt.Sprintf("temporary HOME path %s leaked into new top-level entries of the profile root, which are not part of the backup and so are not rolled back: %s", home, strings.Join(fresh, ", ")))
	}
	return lines, failures
}
