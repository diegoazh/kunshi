//go:build windows

package fsutil

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Variables so tests can make each step fail.
var (
	absPath   = filepath.Abs
	finalPath = windows.GetFinalPathNameByHandle
)

// canonical opens p (following every link, junctions included) and asks the
// file system for its final path. That resolves junctions and 8.3 short names
// and returns the on-disk case, none of which filepath.EvalSymlinks does.
func canonical(p string) (string, error) {
	abs, err := absPath(p)
	if err != nil {
		return "", err
	}
	name, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(name, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 512)
	for {
		n, err := finalPath(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if int(n) <= len(buf) {
			return filepath.Clean(trimExtendedPrefix(windows.UTF16ToString(buf[:n]))), nil
		}
		buf = make([]uint16, n)
	}
}
