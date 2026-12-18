//go:build !windows

package fsutil

import "os"

// IsReparsePoint reports whether st describes a link: a symlink on unix.
func IsReparsePoint(st os.FileInfo) bool { return st.Mode()&os.ModeSymlink != 0 }

// Kinds of directory or file links LinkKind reports.
const (
	KindSymlink  = "symlink"
	KindJunction = "junction"
)

// LinkKind reports what path itself is: "symlink", "junction" (Windows only) or
// "" when it is not a link (or cannot be examined).
func LinkKind(path string) string {
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return KindSymlink
	}
	return ""
}
