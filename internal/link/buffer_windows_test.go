//go:build windows

package link

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMountPointBufferLayout(t *testing.T) {
	b, err := mountPointBuffer(`C:\a\b`)
	if err != nil {
		t.Fatal(err)
	}
	sub := `\??\C:\a\b`
	if got := uint16(b[10]) | uint16(b[11])<<8; int(got) != 2*len(sub) {
		t.Errorf("substitute name length %d", got)
	}
	if _, err := mountPointBuffer("C:\\a\x00b"); err == nil {
		t.Error("NUL must be refused")
	}
}

func TestMountPointBufferHandlesUNCAndRefusesATooLongTarget(t *testing.T) {
	b, err := mountPointBuffer(`\\server\share\dir`)
	if err != nil {
		t.Fatal(err)
	}
	sub := `\??\UNC\server\share\dir`
	if got := uint16(b[10]) | uint16(b[11])<<8; int(got) != 2*len(sub) {
		t.Errorf("UNC substitute name length %d, want %d", got, 2*len(sub))
	}
	if _, err := mountPointBuffer(`C:\` + strings.Repeat("a", 9000)); err == nil {
		t.Error("a target that does not fit the reparse buffer must be refused")
	}
}

func TestSetReparsePointReportsItsFailures(t *testing.T) {
	d := t.TempDir()
	buf, _ := mountPointBuffer(d)
	if err := setReparsePoint("a\x00b", buf); err == nil {
		t.Error("NUL in the path")
	}
	if err := setReparsePoint(filepath.Join(d, "missing"), buf); err == nil {
		t.Error("a directory that does not exist")
	}
	full := filepath.Join(d, "full")
	if err := os.MkdirAll(filepath.Join(full, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := setReparsePoint(full, buf); err == nil {
		t.Error("only an empty directory can become a junction")
	}
}
