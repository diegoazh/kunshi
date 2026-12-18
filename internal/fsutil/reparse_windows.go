//go:build windows

package fsutil

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// IsReparsePoint reports whether st describes a reparse point: a symlink, a
// junction or another kind (cloud placeholders, for example). Go 1.23 and
// later show a junction as an irregular file, not as a symlink, so callers
// that must never enter a link ask this instead. It is deliberately broad: it
// is for refusing, not for resolving.
func IsReparsePoint(st os.FileInfo) bool {
	if st.Mode()&os.ModeSymlink != 0 {
		return true
	}
	a, ok := st.Sys().(*syscall.Win32FileAttributeData)
	return ok && a.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// tagOf reads a reparse tag; a variable so a test can make it fail.
var tagOf = reparseTag

// Kinds of directory or file links LinkKind reports.
const (
	KindSymlink  = "symlink"
	KindJunction = "junction"
)

// LinkKind reports what path itself is: "symlink", "junction" or "" when it is
// not a link (or cannot be examined). A reparse point that is not a name
// surrogate link (a cloud-storage placeholder, deduplication, WSL and so on) is
// not a link: it is told apart by its reparse tag, not by the attribute.
func LinkKind(path string) string {
	st, err := os.Lstat(path)
	if err != nil {
		return ""
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return KindSymlink
	}
	if st.Mode()&os.ModeIrregular == 0 {
		return ""
	}
	tag, err := tagOf(path)
	if err != nil {
		return ""
	}
	return kindOfTag(tag)
}

// kindOfTag maps a reparse tag to a link kind; only the two link tags count.
func kindOfTag(tag uint32) string {
	switch tag {
	case windows.IO_REPARSE_TAG_SYMLINK:
		return KindSymlink
	case windows.IO_REPARSE_TAG_MOUNT_POINT:
		return KindJunction
	}
	return ""
}

// reparseTag returns the reparse tag of path (without following it).
func reparseTag(path string) (uint32, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var d syscall.Win32finddata
	h, err := syscall.FindFirstFile(name, &d)
	if err != nil {
		return 0, err
	}
	_ = syscall.FindClose(h)
	if d.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		return 0, errors.New("not a reparse point")
	}
	return d.Reserved0, nil
}
