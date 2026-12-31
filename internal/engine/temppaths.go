package engine

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/leak"
)

// fixTempPaths replaces the temporary HOME of an extra profile with the real
// paths in every file the run changed or created: the managed files and the new
// top-level entries of the root. Files are replaced atomically and no link is
// written through. A file that cannot be fixed is a notice; a file that cannot
// be written is an error.
func (s *syncer) fixTempPaths(m *backup.Manifest, pa paths, ex *extraHome, newTop []string) (lines []string, notices []agents.Notice, err error) {
	note := func(subject, format string, a ...any) {
		notices = append(notices, agents.Notice{Kind: agents.NoticeTempPath, Subject: subject, Text: fmt.Sprintf(format, a...)})
	}
	temps := []string{ex.home}
	if ex.rawHome != ex.home {
		temps = append(temps, ex.rawHome)
	}
	// The agent's config folder under the temporary HOME stands for the profile
	// root, whether it is a link there or an environment variable points past it.
	// Both real paths are written into files, so they are cleaned: a root spelled
	// with "/" on Windows would otherwise leave mixed separators.
	links := []leak.Link{{Rel: pa.p.Driver.ConfigRootRel(), To: filepath.Clean(pa.root)}}
	home := filepath.Clean(s.env.Home)
	files, err := backup.Changed(m)
	if err != nil {
		return nil, nil, err
	}
	for _, name := range newTop {
		found, incomplete := backup.ScanFiles(filepath.Join(pa.root, name))
		files = append(files, found...)
		if incomplete != "" {
			note(name, "new top-level entry %s was not checked completely for temporary paths: %s", name, incomplete)
		}
	}
	slices.Sort(files)
	files = slices.Compact(files)
	fixed := 0
	leftAlone := map[string]bool{}
	for _, p := range files {
		st, err := os.Lstat(p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			note(p, "%s could not be checked for temporary paths: %s", p, failureReason(err))
			continue
		case fsutil.IsReparsePoint(st):
			if target, err := os.Readlink(p); err == nil && slices.ContainsFunc(temps, func(t string) bool { return strings.Contains(target, t) }) {
				note(p, "%s is a link into the temporary HOME, which no longer exists after the run; links are not changed", p)
			}
			continue
		case !st.Mode().IsRegular():
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			note(p, "%s could not be read, so it was not checked for temporary paths: %s", p, failureReason(err))
			continue
		}
		out, changed := leak.Rewrite(data, temps, links, home)
		if !changed {
			continue
		}
		if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
			leftAlone[p] = true
			note(p, "%s names the temporary HOME %s but is not text, so it is not rewritten", p, ex.home)
			continue
		}
		if l := m.LinkOnTheWay(p); l != "" {
			leftAlone[p] = true
			note(p, "%s names the temporary HOME %s and is reached through %s, which became a link; nothing is written through it", p, ex.home, l)
			continue
		}
		if err := fsutil.WriteFileAtomic(p, out, st.Mode().Perm()); err != nil {
			return lines, notices, fmt.Errorf("replace the temporary HOME path in %s: %w", p, err)
		}
		fixed++
	}
	if fixed > 0 {
		lines = append(lines, fmt.Sprintf("temporary paths: replaced in %d file(s)", fixed))
	}
	// What still names the temporary HOME is something this tool does not write.
	left, unreadable := leak.ScanReadable(files, temps)
	for _, p := range left {
		if leftAlone[p] {
			continue
		}
		note(p, "%s still names the temporary HOME %s", p, ex.home)
	}
	lines = append(lines, fmt.Sprintf("leak scan: %d changed file(s) checked", len(files)-len(unreadable)))
	for _, set := range m.LinkedScanSets(s.env.StateDir) {
		leaks, unreadable := leak.ScanReadable(set.Files, temps)
		incomplete := set.Note
		if len(unreadable) > 0 {
			incomplete = strings.TrimPrefix(incomplete+fmt.Sprintf("; %d file(s) could not be read", len(unreadable)), "; ")
		}
		line := fmt.Sprintf("leak scan: linked content of %s: %d file(s) scanned", set.Path, len(set.Files))
		if incomplete != "" {
			line += "; INCOMPLETE: " + incomplete
			note(set.Path, "linked content of %s was not checked completely for temporary paths: %s", set.Path, incomplete)
		}
		lines = append(lines, line)
		if len(leaks) == 0 {
			continue
		}
		copied := "no copy of it was made"
		if set.Copy != "" {
			copied = "the copy from before the run is in " + set.Copy
		}
		note(strings.Join(leaks, ", "), "linked content of %s (-> %s) names the temporary HOME %s in %s; this tool never writes through a link, and %s: fix it by hand", set.Path, set.Target, ex.home, strings.Join(leaks, ", "), copied)
	}
	return lines, notices, nil
}
