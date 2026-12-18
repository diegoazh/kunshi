// Package testutil holds helpers for tests that must pass on every OS: paths
// written the Unix way in fixtures, permission bits that Windows does not
// have, and links (a junction stands in for a directory symlink on Windows,
// where creating a symlink needs a privilege most accounts lack).
package testutil

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"

	"github.com/diegoazh/kunshi/internal/link"
)

// Abs turns a Unix-style absolute test path into the native absolute form:
// "/x/y" stays as it is on Unix and becomes C:\x\y on Windows.
func Abs(p string) string {
	if runtime.GOOS == "windows" && len(p) > 0 && p[0] == '/' {
		return `C:` + filepath.FromSlash(p)
	}
	return p
}

var yamlPath = regexp.MustCompile(`(^|[\s,{\[])/([A-Za-z~.])`)

// YAML rewrites every Unix-style absolute path in a block of YAML or plain
// test text ("root: /r") into one that is absolute on Windows ("root: C:/r"),
// and leaves the text alone elsewhere.
func YAML(text string) string {
	if runtime.GOOS != "windows" {
		return text
	}
	return yamlPath.ReplaceAllString(text, `${1}C:/${2}`)
}

// Slash is Abs with forward slashes, the way such a path is written in YAML.
func Slash(p string) string {
	if runtime.GOOS == "windows" && len(p) > 0 && p[0] == '/' {
		return "C:" + p
	}
	return p
}

// Perm is the permission bits a file reports after being given perm: Windows
// has no group or other bits, so a writable file reports 0666 and a read-only
// one 0444.
func Perm(perm os.FileMode) os.FileMode {
	if runtime.GOOS != "windows" {
		return perm
	}
	if perm&0o200 != 0 {
		return 0o666
	}
	return 0o444
}

// DirLink makes link a link to the directory target: a symlink on Unix, a
// junction on Windows. The test is skipped when neither can be created.
func DirLink(t testing.TB, target, linkPath string) {
	t.Helper()
	if err := link.Dir(target, linkPath); err != nil {
		t.Skipf("directory links unavailable: %v", err)
	}
}

// NeedSymlinks skips the test when this process cannot create symbolic links.
// On Windows that needs Developer Mode or the "create symbolic links" right,
// which an ordinary account does not have; there is no workaround for file
// symlinks (junctions are directory-only), so such tests cannot run there.
func NeedSymlinks(t testing.TB) {
	t.Helper()
	d := t.TempDir()
	if err := os.Symlink(filepath.Join(d, "target"), filepath.Join(d, "link")); err != nil {
		t.Skipf("symbolic links unavailable (a system limit, not a test failure): %v", err)
	}
}
