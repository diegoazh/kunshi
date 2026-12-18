// Package leak detects temporary-HOME paths that ended up inside profile files.
package leak

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strings"
)

// Scan returns the files among paths whose content contains any needle, in any
// of the spellings a file format gives a path (see forms). Missing files are
// skipped; contents are never returned.
func Scan(paths, needles []string) ([]string, error) { return scan(paths, needles, runtime.GOOS) }

// forms lists the spellings of a path to look for: as given; with each
// backslash doubled (JSON and TOML basic strings), doubled again (JSON inside a
// JSON string) and turned into a forward slash. With fold, all are lower-cased
// (Windows paths ignore case) and the data must be lower-cased too.
func forms(needle string, fold bool) []string {
	if fold {
		needle = strings.ToLower(needle)
	}
	out := []string{needle}
	if strings.Contains(needle, `\`) {
		out = append(out,
			strings.ReplaceAll(needle, `\`, `\\`),
			strings.ReplaceAll(needle, `\`, `\\\\`),
			strings.ReplaceAll(needle, `\`, `/`))
	}
	return out
}

// ScanReadable is Scan for content that is not part of the managed set (linked
// content, new entries): a file that cannot be read does not stop the scan, it
// is returned in unreadable so the report can say what was not checked.
func ScanReadable(paths, needles []string) (leaks, unreadable []string) {
	leaks, _ = scanWith(paths, needles, runtime.GOOS, func(p string, _ error) error {
		unreadable = append(unreadable, p)
		return nil
	})
	return leaks, unreadable
}

func scan(paths, needles []string, goos string) ([]string, error) {
	return scanWith(paths, needles, goos, func(_ string, err error) error { return err })
}

// scanWith scans paths; onErr decides what an unreadable file means: a non-nil
// result stops the scan with that error, nil skips the file.
func scanWith(paths, needles []string, goos string, onErr func(string, error) error) ([]string, error) {
	fold := goos == "windows"
	var all []string
	for _, n := range needles {
		if n != "" {
			all = append(all, forms(n, fold)...)
		}
	}
	var out []string
	for _, p := range paths {
		// A link to a directory and special files (FIFO, socket) among the
		// changed paths are skipped: reading them would fail or block. A plain
		// directory is still an error (it never belongs in the list).
		if skipUnreadable(p) {
			continue
		}
		data, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			if err := onErr(p, err); err != nil {
				return nil, err
			}
			continue
		}
		if fold {
			data = bytes.ToLower(data)
		}
		for _, n := range all {
			if bytes.Contains(data, []byte(n)) {
				out = append(out, p)
				break
			}
		}
	}
	return out, nil
}

// Error builds the failure for a non-empty Scan result.
func Error(files []string, tempHome string) error {
	if len(files) == 0 {
		return nil
	}
	return fmt.Errorf("temporary HOME path %s leaked into profile files: %s", tempHome, strings.Join(files, ", "))
}

func skipUnreadable(p string) bool {
	lst, err := os.Lstat(p)
	if err != nil {
		return false
	}
	if lst.Mode()&os.ModeSymlink != 0 {
		st, err := os.Stat(p)
		return err == nil && !st.Mode().IsRegular()
	}
	return !lst.Mode().IsRegular() && !lst.IsDir()
}
