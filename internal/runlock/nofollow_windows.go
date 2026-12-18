//go:build windows

package runlock

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// linkKind names what the lock file must not be, for the error message.
const linkKind = "symlink or junction"

// openLockFile opens (creating it) the lock file. Windows has no O_NOFOLLOW,
// so the file is opened with FILE_FLAG_OPEN_REPARSE_POINT, which opens a link
// itself instead of what it leads to, and a reparse point is refused before
// anything is written. That closes the gap between the early check and the open.
func openLockFile(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		windows.CloseHandle(h)
		return nil, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if info.FileAttributes&(syscall.FILE_ATTRIBUTE_REPARSE_POINT|syscall.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		windows.CloseHandle(h)
		if info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return nil, errLink
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EISDIR}
	}
	return os.NewFile(uintptr(h), path), nil
}
