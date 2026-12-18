//go:build windows

package link

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"

	"github.com/diegoazh/kunshi/internal/fsutil"
)

// Dir makes link a directory junction to target. Junctions need no
// administrator rights, unlike symbolic links. Both paths must be absolute,
// target must be an existing directory and link must not exist; its parent
// must. The junction is created natively (FSCTL_SET_REPARSE_POINT), without a
// shell, so no character in either path is special. If anything fails after
// the directory was created, it is removed again.
// canonicalPath is a variable so tests can make the final verification fail.
var canonicalPath = fsutil.Canonical

func Dir(target, link string) (err error) {
	target, link = filepath.Clean(target), filepath.Clean(link)
	if !filepath.IsAbs(target) || !filepath.IsAbs(link) {
		return fmt.Errorf("junction %s -> %s: both paths must be absolute", link, target)
	}
	if st, err := os.Stat(target); err != nil || !st.IsDir() {
		return fmt.Errorf("junction target %s must be an existing directory", target)
	}
	buf, err := mountPointBuffer(target)
	if err != nil {
		return fmt.Errorf("junction %s -> %s: %w", link, target, err)
	}
	if err := os.Mkdir(link, 0o700); err != nil {
		return fmt.Errorf("junction %s: %w", link, err)
	}
	defer func() {
		if err != nil {
			_ = os.Remove(link) // an empty directory or a junction: never the target's content
		}
	}()
	if err := setReparsePoint(link, buf); err != nil {
		return fmt.Errorf("junction %s -> %s: %w", link, target, err)
	}
	want, err1 := canonicalPath(target)
	got, err2 := canonicalPath(link)
	if err := errors.Join(err1, err2); err != nil {
		return fmt.Errorf("junction %s -> %s: cannot verify it: %w", link, target, err)
	}
	if !fsutil.EqualPath(got, want) {
		return fmt.Errorf("junction %s resolves to %s, not to %s", link, got, want)
	}
	return nil
}

func setReparsePoint(dir string, data []byte) error {
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var ret uint32
	return windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &data[0], uint32(len(data)), nil, 0, &ret, nil)
}

// mountPointBuffer builds the REPARSE_DATA_BUFFER of a junction to target:
// the tag, the lengths and the substitute (\??\C:\x) and print (C:\x) names.
func mountPointBuffer(target string) ([]byte, error) {
	if strings.ContainsRune(target, 0) {
		return nil, errors.New("path contains a NUL character")
	}
	nt := `\??\` + strings.TrimPrefix(target, `\\?\`)
	if strings.HasPrefix(target, `\\`) && !strings.HasPrefix(target, `\\?\`) {
		nt = `\??\UNC\` + target[2:]
	}
	sub, print := utf16.Encode([]rune(nt)), utf16.Encode([]rune(strings.TrimPrefix(target, `\\?\`)))
	subBytes, printBytes := len(sub)*2, len(print)*2
	// Four uint16 offsets/lengths, then both names, each followed by a NUL.
	pathBuf := subBytes + 2 + printBytes + 2
	if pathBuf+8 > 16*1024-8 {
		return nil, errors.New("path is too long for a junction")
	}
	b := make([]byte, 8+8+pathBuf)
	binary.LittleEndian.PutUint32(b[0:], windows.IO_REPARSE_TAG_MOUNT_POINT)
	binary.LittleEndian.PutUint16(b[4:], uint16(8+pathBuf)) // ReparseDataLength
	binary.LittleEndian.PutUint16(b[8:], 0)                 // SubstituteNameOffset
	binary.LittleEndian.PutUint16(b[10:], uint16(subBytes))
	binary.LittleEndian.PutUint16(b[12:], uint16(subBytes+2)) // PrintNameOffset
	binary.LittleEndian.PutUint16(b[14:], uint16(printBytes))
	putUTF16(b[16:], sub)
	putUTF16(b[16+subBytes+2:], print)
	return b, nil
}

func putUTF16(dst []byte, s []uint16) {
	for i, c := range s {
		binary.LittleEndian.PutUint16(dst[2*i:], c)
	}
}
