package fsutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMkdirPrivateAndMkdirAllPrivate(t *testing.T) {
	d := filepath.Join(t.TempDir(), "a", "b")
	if err := MkdirAllPrivate(d); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAllPrivate(d); err != nil {
		t.Fatalf("an existing directory is fine: %v", err)
	}
	if err := MkdirPrivate(d); !os.IsExist(err) {
		t.Errorf("MkdirPrivate on an existing path: %v", err)
	}
	f := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAllPrivate(filepath.Join(f, "x")); err == nil {
		t.Error("a file in the way must be an error")
	}
	if err := MkdirAllPrivate(f); err == nil {
		t.Error("a file at the path must be an error")
	}
}

func TestMkdirTempPrivateCreatesDistinctDirectoriesAndFailsInAMissingParent(t *testing.T) {
	parent := t.TempDir()
	a, err1 := MkdirTempPrivate(parent, "gp-")
	b, err2 := MkdirTempPrivate(parent, "gp-")
	if err1 != nil || err2 != nil || a == b || !strings.HasPrefix(filepath.Base(a), "gp-") {
		t.Fatalf("%q %q %v %v", a, b, err1, err2)
	}
	if _, err := MkdirTempPrivate(filepath.Join(parent, "missing"), "gp-"); err == nil {
		t.Error("a missing parent must be an error")
	}
}
