// Package fsutil holds small filesystem helpers.
package fsutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrSymlink is returned by WriteFileAtomic when the path is a symlink. An
// atomic write renames over the path and would replace the link with a
// regular file; this tool never does that.
var ErrSymlink = errors.New("path is a symlink")

// LinkTarget reports whether path is a link and, if so, its target text. A
// link is a symlink or, on Windows, a junction.
func LinkTarget(path string) (string, bool) {
	st, err := os.Lstat(path)
	if err != nil || !IsReparsePoint(st) {
		return "", false
	}
	t, err := os.Readlink(path)
	return t, err == nil
}

// WriteFileAtomic writes data to path through a temp file in the same
// directory and a rename. An existing file keeps its mode; a new one gets perm.
// A path that is a symlink is refused with ErrSymlink: callers decide whether
// to skip it (post-rules) or to use WriteFileKeepLink (the user's own config).
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	if BeforeWrite != nil {
		BeforeWrite(path)
	}
	if _, ok := LinkTarget(path); ok {
		return fmt.Errorf("%s: %w", path, ErrSymlink)
	}
	if st, err := os.Stat(path); err == nil {
		perm = st.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	_, werr := tmp.Write(data)
	cherr := tmp.Chmod(perm)
	if err := errors.Join(werr, cherr, tmp.Close()); err != nil {
		return err
	}
	return Rename(tmp.Name(), path)
}

// BeforeWrite, when a test sets it, runs before every atomic write, so a run
// can be cut short at each one.
var BeforeWrite func(path string)

// WriteFileKeepLink is WriteFileAtomic for a file the user asked to edit: if
// path is a symlink the real file it leads to is updated and the link stays.
// A broken link is an error.
func WriteFileKeepLink(path string, data []byte, perm os.FileMode) error {
	if _, ok := LinkTarget(path); ok {
		real, err := Canonical(path)
		if err != nil {
			return fmt.Errorf("%s is a broken symlink: %w", path, err)
		}
		path = real
	}
	return WriteFileAtomic(path, data, perm)
}
