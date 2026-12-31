package backup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func renameFixture(t *testing.T) (state, id, path string) {
	t.Helper()
	state = t.TempDir()
	f := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := Create(state, "work", time.Unix(0, 0), []Target{{Path: f}}, "v")
	if err != nil {
		t.Fatal(err)
	}
	return state, m.ID, filepath.Join(state, "backups", "work", m.ID, "manifest.json")
}

func readText(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRenameManifestChangesOnlyTheProfile(t *testing.T) {
	state, id, path := renameFixture(t)
	before := readText(t, path)
	want := strings.Replace(before, `"profile": "work"`, `"profile": "job"`, 1)
	for range 2 { // the second call finds it done
		if err := RenameManifest(state, "work", id, "work", "job"); err != nil {
			t.Fatal(err)
		}
		if got := readText(t, path); got != want {
			t.Fatalf("got:\n%s\nwant:\n%s", got, want)
		}
	}
	if err := RenameManifest(state, "work", id, "job", "work"); err != nil || readText(t, path) != before {
		t.Errorf("back: err=%v\n%s", err, readText(t, path))
	}
}

func TestRenameManifestKeepsUnknownKeysAndNestedProfileKeys(t *testing.T) {
	state, id, path := renameFixture(t)
	text := `{"extra":{"profile":"work"},"profile" :  "work","id":"` + id + `"}`
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RenameManifest(state, "work", id, "work", "job"); err != nil {
		t.Fatal(err)
	}
	if got, want := readText(t, path), strings.Replace(text, `:  "work"`, `:  "job"`, 1); got != want {
		t.Errorf("got %s want %s", got, want)
	}
}

func TestRenameManifestRefusals(t *testing.T) {
	for name, text := range map[string]string{
		"not json":         "{",
		"not an object":    "[]",
		"another profile":  `{"profile":"else"}`,
		"no profile":       `{}`,
		"profile not text": `{"profile":3}`,
		"truncated value":  `{"profile":`,
	} {
		state, id, path := renameFixture(t)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := RenameManifest(state, "work", id, "work", "job"); err == nil {
			t.Errorf("%s: no error", name)
		}
		if readText(t, path) != text {
			t.Errorf("%s: altered", name)
		}
	}
	state, id, path := renameFixture(t)
	for _, bad := range [][2]string{{"..", id}, {"work", ".."}} {
		if err := RenameManifest(state, bad[0], bad[1], "work", "job"); err == nil {
			t.Errorf("%v: no error", bad)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := RenameManifest(state, "work", id, "work", "job"); err == nil {
		t.Error("missing manifest: no error")
	}
}

func TestRenameManifestNeverFollowsALink(t *testing.T) {
	state, id, path := renameFixture(t)
	outside := filepath.Join(t.TempDir(), "m.json")
	text := readText(t, path)
	if err := os.WriteFile(outside, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Skip(err)
	}
	if err := RenameManifest(state, "work", id, "work", "job"); err == nil {
		t.Error("linked manifest: no error")
	}
	// A linked backup directory.
	real := filepath.Join(state, "backups", "work", id)
	if err := os.Rename(real, real+"x"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), real); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(outside), "manifest.json"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RenameManifest(state, "work", id, "work", "job"); err == nil {
		t.Error("linked directory: no error")
	}
	if readText(t, outside) != text || readText(t, filepath.Join(filepath.Dir(outside), "manifest.json")) != text {
		t.Error("a file outside was altered")
	}
}

// A manifest that cannot be read is not a corrupt one.
func TestRenameManifestReportsAReadError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a file that cannot be read")
	}
	state, id, path := renameFixture(t)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	if err := RenameManifest(state, "work", id, "work", "job"); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("err=%v", err)
	}
}
