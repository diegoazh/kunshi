//go:build !windows

package fsutil

import "os"

// MkdirPrivate creates one directory that only the current user can use (0700).
// It fails if the path exists.
func MkdirPrivate(path string) error { return os.Mkdir(path, 0o700) }

// MkdirAllPrivate creates path and any missing parents, each private to the
// current user (0700). Directories that exist are left as they are.
func MkdirAllPrivate(path string) error { return os.MkdirAll(path, 0o700) }
