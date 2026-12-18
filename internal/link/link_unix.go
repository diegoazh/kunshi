//go:build !windows

package link

import "os"

// Dir makes link point to the directory target.
func Dir(target, link string) error { return os.Symlink(target, link) }
