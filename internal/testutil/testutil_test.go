package testutil

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAbsSlashAndYAML(t *testing.T) {
	if runtime.GOOS == "windows" {
		if Abs("/a/b") != `C:\a\b` || Slash("/a/b") != "C:/a/b" {
			t.Errorf("%q %q", Abs("/a/b"), Slash("/a/b"))
		}
		in := "gentle_ai: /x\nprofiles:\n  - {name: a, root: /r, agent: b}\nplain: a/b ~/c\n"
		want := "gentle_ai: C:/x\nprofiles:\n  - {name: a, root: C:/r, agent: b}\nplain: a/b ~/c\n"
		if got := YAML(in); got != want {
			t.Errorf("got %q", got)
		}
		if got := YAML(want); got != want {
			t.Errorf("already absolute paths must stay as they are, got %q", got)
		}
		return
	}
	if Abs("/a/b") != "/a/b" || Slash("/a") != "/a" || YAML("root: /r") != "root: /r" {
		t.Error("unix paths stay as they are")
	}
	if Abs("rel") != "rel" {
		t.Error("relative paths are never rewritten")
	}
}

func TestPerm(t *testing.T) {
	if runtime.GOOS == "windows" {
		if Perm(0o600) != 0o666 || Perm(0o400) != 0o444 {
			t.Error("windows permission bits")
		}
		return
	}
	if Perm(0o640) != 0o640 {
		t.Error("unix keeps the bits")
	}
}

func TestDirLinkLeadsToTheTarget(t *testing.T) {
	d := t.TempDir()
	target := filepath.Join(d, "t")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	l := filepath.Join(d, "l")
	DirLink(t, target, l)
	if b, err := os.ReadFile(filepath.Join(l, "f")); err != nil || string(b) != "x" {
		t.Errorf("%q %v", b, err)
	}
}

func TestNeedSymlinksSkipsOrPasses(t *testing.T) {
	NeedSymlinks(t)
	if _, err := os.Lstat(t.TempDir()); err != nil {
		t.Fatal(err)
	}
}
