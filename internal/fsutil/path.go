package fsutil

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// Canonical returns p with every link resolved and, on Windows, with the
// long, on-disk spelling of every component. The path must exist. It is
// filepath.EvalSymlinks on unix; on Windows it asks the file system through an
// open handle (canon_windows.go) because EvalSymlinks does not resolve
// junctions since Go 1.23.
func Canonical(p string) (string, error) { return canonical(p) }

// EqualPath reports whether two paths are spelled the same: exactly on unix,
// ignoring case on Windows, where the file system does.
func EqualPath(a, b string) bool { return equalPath(runtime.GOOS, a, b) }

func equalPath(goos, a, b string) bool {
	if goos == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// SamePath reports whether a and b lead to the same place. Both are resolved
// with Canonical; when either cannot be resolved the answer is true only if
// the cleaned paths are spelled the same, so an unprovable claim is false.
func SamePath(a, b string) bool {
	ra, err1 := Canonical(a)
	rb, err2 := Canonical(b)
	if err1 != nil || err2 != nil {
		return EqualPath(filepath.Clean(a), filepath.Clean(b))
	}
	return EqualPath(ra, rb)
}

// Within reports whether p is root or lies below it, comparing like EqualPath.
// Both must be clean.
func Within(p, root string) bool {
	if EqualPath(p, root) {
		return true
	}
	prefix := root + string(filepath.Separator)
	return len(p) >= len(prefix) && EqualPath(p[:len(prefix)], prefix)
}

// trimExtendedPrefix turns the \\?\ forms that GetFinalPathNameByHandle
// returns into the ordinary spelling: \\?\C:\x becomes C:\x and
// \\?\UNC\server\share becomes \\server\share.
func trimExtendedPrefix(s string) string {
	switch {
	case strings.HasPrefix(s, `\\?\UNC\`):
		return `\\` + s[len(`\\?\UNC\`):]
	case strings.HasPrefix(s, `\\?\`):
		return s[len(`\\?\`):]
	}
	return s
}

// LinkedRootError is the refusal for a profile root that is itself a link
// (kind is what LinkKind reported): sync accepts only real directories. sync's
// preflight and the commands that add profiles share this wording.
func LinkedRootError(root, kind string) error {
	return fmt.Errorf("profile root %s is a %s; configure the real directory", root, kind)
}
