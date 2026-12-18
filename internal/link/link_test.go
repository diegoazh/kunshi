package link

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDirLinksToTargetDirectory(t *testing.T) {
	d := t.TempDir()
	target := filepath.Join(d, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	l := filepath.Join(d, "l")
	if err := Dir(target, l); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(l, "f"))
	if err != nil || string(b) != "x" {
		t.Fatalf("read through link: %q %v", b, err)
	}
	if err := Dir(target, l); err == nil {
		t.Error("linking over an existing path must fail")
	}
}
