//go:build !windows

package fsutil

import "path/filepath"

func canonical(p string) (string, error) { return filepath.EvalSymlinks(p) }
