//go:build windows

package fsutil

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestKindOfTagCountsOnlyTheTwoLinkTags(t *testing.T) {
	for tag, want := range map[uint32]string{
		windows.IO_REPARSE_TAG_SYMLINK:     KindSymlink,
		windows.IO_REPARSE_TAG_MOUNT_POINT: KindJunction,
		0x9000001A:                         "", // cloud files (OneDrive and the like)
		0x80000017:                         "", // WOF / deduplication class
		0xA000001D:                         "", // a WSL symlink tag
		0:                                  "",
	} {
		if got := kindOfTag(tag); got != want {
			t.Errorf("tag %#x: %q, want %q", tag, got, want)
		}
	}
}

func TestLinkKindTellsJunctionsFromDirectoriesFilesAndMissingPaths(t *testing.T) {
	d := t.TempDir()
	target := filepath.Join(d, "t")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(d, "f")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	j := filepath.Join(d, "j")
	mkJunction(t, target, j)
	for p, want := range map[string]string{j: KindJunction, target: "", file: "", filepath.Join(d, "missing"): ""} {
		if got := LinkKind(p); got != want {
			t.Errorf("%s: %q, want %q", filepath.Base(p), got, want)
		}
	}
	if _, err := reparseTag(file); err == nil {
		t.Error("a plain file has no reparse tag")
	}
	if _, err := reparseTag("a\x00b"); err == nil {
		t.Error("a NUL in the path")
	}
}

// A reparse point whose tag belongs to some other feature (a cloud-storage
// provider, for example) is not a link. A real placeholder needs the provider,
// so this plants an empty file with the tag of the WSL FIFO file type, a
// Microsoft tag that is not a name surrogate: the file system accepts it and
// every check must say "not a link". Two real tags are not testable here:
// cloud-storage placeholders (no provider) and deduplication (a server feature).
func TestAForeignReparsePointIsNotALink(t *testing.T) {
	const foreign = 0x80000024 // IO_REPARSE_TAG_LX_FIFO
	file := filepath.Join(t.TempDir(), "foreign")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := openForReparse(file)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	buf := make([]byte, 8) // REPARSE_DATA_BUFFER header, no data
	binary.LittleEndian.PutUint32(buf[0:], foreign)
	var ret uint32
	if err := windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &buf[0], uint32(len(buf)), nil, 0, &ret, nil); err != nil {
		t.Skipf("this file system does not accept that reparse tag: %v", err)
	}
	defer func() {
		_ = windows.DeviceIoControl(h, windows.FSCTL_DELETE_REPARSE_POINT, &buf[0], uint32(len(buf)), nil, 0, &ret, nil)
	}()
	if got := LinkKind(file); got != "" {
		t.Errorf("a foreign reparse point counts as a %q", got)
	}
	if tag, err := reparseTag(file); err != nil || tag != foreign {
		t.Errorf("tag=%#x err=%v", tag, err)
	}
	if got := kindOfTag(foreign); got != "" {
		t.Errorf("kindOfTag=%q", got)
	}
}

func openForReparse(p string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

func TestLinkKindIsEmptyWhenTheReparseTagCannotBeRead(t *testing.T) {
	d := t.TempDir()
	target, j := filepath.Join(d, "t"), filepath.Join(d, "j")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	mkJunction(t, target, j)
	orig := tagOf
	t.Cleanup(func() { tagOf = orig })
	tagOf = func(string) (uint32, error) { return 0, windows.ERROR_ACCESS_DENIED }
	if got := LinkKind(j); got != "" {
		t.Errorf("an unreadable tag must not make a link: %q", got)
	}
}

func TestReparseTagOfAMissingPathIsAnError(t *testing.T) {
	if _, err := reparseTag(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("a missing path has no tag")
	}
}

type plainInfo struct{ os.FileInfo }

func (plainInfo) Sys() any { return nil }

type modeInfo struct {
	os.FileInfo
	mode os.FileMode
}

func (m modeInfo) Mode() os.FileMode { return m.mode }

func TestIsReparsePointWithoutWindowsAttributesIsOnlyTrueForASymlinkMode(t *testing.T) {
	d := t.TempDir()
	st, err := os.Lstat(d)
	if err != nil {
		t.Fatal(err)
	}
	if IsReparsePoint(plainInfo{st}) {
		t.Error("no attribute data and no symlink mode: not a reparse point")
	}
	if IsReparsePoint(st) {
		t.Error("an ordinary directory is not a reparse point")
	}
	// A symlink cannot be created by this account, but the decision for its
	// mode can still be checked on a file info that reports it.
	if !IsReparsePoint(modeInfo{st, os.ModeSymlink}) {
		t.Error("a symlink mode is a reparse point")
	}
}
