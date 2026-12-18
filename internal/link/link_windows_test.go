//go:build windows

package link

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/fsutil"
)

func mkdir(t *testing.T, p string) string {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// A junction needs no administrator rights, so it is not a symbolic link.
func TestDirCreatesAJunctionNotASymlink(t *testing.T) {
	d := t.TempDir()
	target := mkdir(t, filepath.Join(d, "target"))
	l := filepath.Join(d, "l")
	if err := Dir(target, l); err != nil {
		t.Fatal(err)
	}
	st, err := os.Lstat(l)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode()&os.ModeSymlink != 0 {
		t.Error("expected a directory junction, got a symbolic link")
	}
	if !fsutil.IsReparsePoint(st) {
		t.Error("a junction is a reparse point")
	}
	got, err := fsutil.Canonical(l)
	want, _ := fsutil.Canonical(target)
	if err != nil || got != want {
		t.Errorf("junction resolves to %q (%v), want %q", got, err, want)
	}
}

// The old implementation ran `cmd /c mklink /J`: & started a command, %VAR%
// was expanded and ^ was eaten. Hostile characters are plain characters now.
func TestDirTreatsShellCharactersAsPlainCharacters(t *testing.T) {
	d := t.TempDir()
	// A shell would run `mkdir PWNEDMARK` in the working directory.
	marker := "PWNEDMARK"
	t.Cleanup(func() { os.Remove(marker) })
	for _, name := range []string{
		"a&mkdir PWNEDMARK&b",
		"100%PATH%done",
		"caret^name",
		"two  spaces",
		"nonascii-\u00e1\u00e9\u00ed\u00f3\u00fa-\u65e5\u672c",
		"quote'single",
	} {
		t.Run(name, func(t *testing.T) {
			target := mkdir(t, filepath.Join(d, name+"-target"))
			if err := os.WriteFile(filepath.Join(target, "f"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			l := filepath.Join(d, name+"-link")
			if err := Dir(target, l); err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(filepath.Join(l, "f")); err != nil || string(b) != "x" {
				t.Fatalf("read through the junction: %q %v", b, err)
			}
			got, err := fsutil.Canonical(l)
			want, _ := fsutil.Canonical(target)
			if err != nil || got != want {
				t.Fatalf("junction resolves to %q (%v), want %q", got, err, want)
			}
		})
	}
	if _, err := os.Lstat(marker); err == nil {
		t.Fatal("a shell command ran: the junction was created through a shell")
	}
}

func TestDirRefusesBadArguments(t *testing.T) {
	d := t.TempDir()
	target := mkdir(t, filepath.Join(d, "target"))
	file := filepath.Join(d, "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	existing := mkdir(t, filepath.Join(d, "existing"))
	for _, tt := range []struct {
		name         string
		target, link string
	}{
		{"missing target", filepath.Join(d, "nope"), filepath.Join(d, "l1")},
		{"file target", file, filepath.Join(d, "l2")},
		{"relative target", "target", filepath.Join(d, "l3")},
		{"relative link", target, "l4"},
		{"existing link path", target, existing},
		{"link below a missing parent", target, filepath.Join(d, "no", "l5")},
		{"NUL in the target", target + "\x00x", filepath.Join(d, "l6")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := Dir(tt.target, tt.link); err == nil {
				t.Fatal("expected an error")
			}
			if filepath.IsAbs(tt.link) && !strings.Contains(tt.name, "existing") {
				if _, err := os.Lstat(tt.link); err == nil {
					t.Error("a failed Dir left something behind")
				}
			}
		})
	}
}

// Unclean paths are cleaned before use.
func TestDirCleansPaths(t *testing.T) {
	d := t.TempDir()
	target := mkdir(t, filepath.Join(d, "target"))
	l := filepath.Join(d, "x", "..", "l")
	if err := Dir(filepath.Join(d, "target", ".", "..", "target"), l); err != nil {
		t.Fatal(err)
	}
	got, _ := fsutil.Canonical(filepath.Join(d, "l"))
	want, _ := fsutil.Canonical(target)
	if got != want {
		t.Errorf("resolves to %q, want %q", got, want)
	}
}

// Removing the junction removes the link and never the target's content.
func TestRemovingAJunctionKeepsTheTarget(t *testing.T) {
	d := t.TempDir()
	target := mkdir(t, filepath.Join(d, "target"))
	if err := os.WriteFile(filepath.Join(target, "keep"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	l := filepath.Join(d, "l")
	if err := Dir(target, l); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(l); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "keep")); err != nil {
		t.Errorf("the target lost its content: %v", err)
	}
}

func TestDirFailsAndLeavesNothingWhenTheLinkCannotBeCreated(t *testing.T) {
	d := t.TempDir()
	target := mkdir(t, filepath.Join(d, "t"))
	existing := mkdir(t, filepath.Join(d, "existing"))
	if err := Dir(target, existing); err == nil {
		t.Error("an existing path cannot become a junction")
	}
	if _, err := os.Stat(existing); err != nil {
		t.Errorf("the existing directory must be left alone: %v", err)
	}
	if err := Dir(target, filepath.Join(d, "no-parent", "j")); err == nil {
		t.Error("a link below a missing directory")
	}
	if err := Dir(`C:\`+strings.Repeat("a", 9000), filepath.Join(d, "j")); err == nil {
		t.Error("an over-long target")
	}
	if _, err := os.Lstat(filepath.Join(d, "j")); err == nil {
		t.Error("nothing may be left behind")
	}
}

func TestDirRefusesATargetTooLongForAJunctionThatExists(t *testing.T) {
	d := t.TempDir()
	// Nested directories reach past 8000 characters only through the \\?\ prefix.
	deep := `\\?\` + d
	for len(deep) < 8300 {
		deep += `\` + strings.Repeat("d", 200)
	}
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Skipf("cannot create a path this long here: %v", err)
	}
	j := filepath.Join(d, "j")
	err := Dir(deep, j)
	if err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("err=%v", err)
	}
	if _, err := os.Lstat(j); err == nil {
		t.Error("nothing may be left behind")
	}
}

func TestDirRemovesTheJunctionWhenItCannotBeVerified(t *testing.T) {
	d := t.TempDir()
	target := mkdir(t, filepath.Join(d, "t"))
	other := mkdir(t, filepath.Join(d, "other"))
	orig := canonicalPath
	defer func() { canonicalPath = orig }()
	for name, fake := range map[string]func(string) (string, error){
		"cannot resolve": func(string) (string, error) { return "", os.ErrPermission },
		"resolves elsewhere": func(p string) (string, error) {
			if p == target {
				return orig(target)
			}
			return orig(other)
		},
	} {
		t.Run(name, func(t *testing.T) {
			canonicalPath = fake
			j := filepath.Join(d, strings.ReplaceAll(name, " ", "-"))
			if err := Dir(target, j); err == nil {
				t.Fatal("an unverified junction must be an error")
			}
			if _, err := os.Lstat(j); err == nil {
				t.Error("the junction must be removed again")
			}
			if _, err := os.Stat(target); err != nil {
				t.Errorf("the target must survive: %v", err)
			}
		})
	}
}
