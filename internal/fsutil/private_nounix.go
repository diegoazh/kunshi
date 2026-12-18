//go:build !unix && !windows

package fsutil

// ReadableByOthers is not implemented on this platform: it reports nothing.
func ReadableByOthers(string) string { return "" }
