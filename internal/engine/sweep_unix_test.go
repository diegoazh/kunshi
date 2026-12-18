//go:build !windows

package engine

import (
	"os"
	"testing"
)

type noSys struct{ os.FileInfo }

func (noSys) Sys() any { return nil }

func TestOwnerIsCurrentUserOnUnix(t *testing.T) {
	d := t.TempDir()
	st, err := os.Lstat(d)
	if err != nil {
		t.Fatal(err)
	}
	if !ownerIsCurrentUser(d, st) {
		t.Error("a directory this user created is theirs")
	}
	old := currentUID
	currentUID = func() int { return os.Getuid() + 1 }
	t.Cleanup(func() { currentUID = old })
	if ownerIsCurrentUser(d, st) {
		t.Error("a directory owned by another uid is not ours")
	}
	currentUID = old
	if ownerIsCurrentUser(d, noSys{st}) {
		t.Error("when the owner cannot be read the answer is no")
	}
}
