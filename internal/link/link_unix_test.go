//go:build !windows

package link

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDirCreatesASymlinkToTheTarget(t *testing.T) {
	d := t.TempDir()
	target := filepath.Join(d, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	l := filepath.Join(d, "l")
	if err := Dir(target, l); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(l); err != nil || got != target {
		t.Errorf("readlink=%q %v", got, err)
	}
}
