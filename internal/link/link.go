// Package link creates directory links without administrator rights: a
// symbolic link on Unix, a directory junction on Windows. The platform code
// lives in link_unix.go and link_windows.go.
package link
