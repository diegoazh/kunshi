package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/diegoazh/kunshi/internal/fsutil"
)

// Temporary HOMEs of extra profiles hold a copy of the profile's state file
// (.claude.json, with tokens). After a kill -9 or a power cut the directory is
// left behind, so each one is marked with the state directory that owns it and
// the next locked run removes them.
const (
	tempPrefix  = "kunshi-"
	ownerMarker = ".kunshi-owner"
	// dryRunTag marks the temporary HOME of a --dry-run, which holds no lock
	// and may be live while another sync sweeps; those are only swept once
	// they are older than dryRunGrace.
	dryRunTag   = "dry-run"
	dryRunGrace = time.Hour
)

var (
	// rmTree removes a directory tree; a variable so tests can fail it. It
	// never follows links: the temporary HOME holds a link to the profile root.
	rmTree = os.RemoveAll
	// rmEntry removes one entry of an opened directory, relative to its handle
	// and without following links; a variable so tests can fail it.
	rmEntry = func(r *os.Root, name string) error { return r.RemoveAll(name) }
	// ownedByCurrentUser is set per OS (sweep_unix.go, sweep_windows.go). It
	// answers false when the owner cannot be determined.
	ownedByCurrentUser = ownerIsCurrentUser
	// removeRetries are the pauses between attempts to remove a tree that is
	// busy. Only Windows has any: a file or directory that something still has
	// open (or as its working directory) cannot be deleted there. Observed on
	// Windows 11 (arm64) with gentle-ai 5.3.0, now and then: the removal failed
	// with "being used by another process" on the emptied HOME directory and a
	// manual delete a few seconds later worked. The holder was not identified
	// (inferred: a process of the gentle-ai run that outlives it briefly, or a
	// scanner), so the schedule covers about six seconds.
	removeRetries = defaultRemoveRetries()
	pause         = time.Sleep
)

func defaultRemoveRetries() []time.Duration {
	if runtime.GOOS != "windows" {
		return nil
	}
	return []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond,
		time.Second, time.Second, time.Second, time.Second, time.Second}
}

// errRefused marks a directory that is not removed because it is not a plain
// directory (a link, a reparse point or a file). It is not retried.
var errRefused = errors.New("refusing")

// removeTree removes the temporary HOME dir, retrying a bounded number of times
// (about 6.5 s in all, Windows only) before giving up with the last error.
// Nothing in removeTreeOnce enters a link, so a retry cannot reach the profile
// root either.
func removeTree(dir string) error {
	err := removeTreeOnce(dir)
	for _, d := range removeRetries {
		if err == nil || errors.Is(err, errRefused) {
			return err // done, or a refusal that waiting cannot change
		}
		pause(d)
		err = removeTreeOnce(dir)
	}
	return err
}

// removeTreeOnce removes dir in an order that keeps a failed removal
// recoverable, and without ever acting on anything but dir's own contents.
//
// The owner marker is what lets the next locked sync claim a leftover, and a
// plain RemoveAll may delete it before it fails on a busy child (observed on
// Windows), which orphaned a directory holding a copy of agent state. So every
// entry except the marker goes first, and only when all of that worked the
// marker and the directory itself.
//
// Nothing here walks by path. dir must be a real directory (not a link or a
// reparse point, so removing "through" dir cannot reach a target) and is opened
// once as an os.Root; os.SameFile confirms the handle is the directory that was
// inspected, which closes the gap between the inspection and the open. Each
// entry is then removed through that handle (Root.RemoveAll), which works
// relative to open directory descriptors, never follows a link and keeps going
// to the other entries after an error. A directory swapped for a link while the
// removal runs is unlinked or skipped, never entered. The handle is closed
// before dir is removed because Windows cannot remove an open directory; the
// last RemoveAll then holds only the marker, and unlinks dir if it was swapped
// for a link in the meantime.
func removeTreeOnce(dir string) error {
	st, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() || fsutil.IsReparsePoint(st) {
		return fmt.Errorf("%w to remove %s: it is a link or not a directory", errRefused, dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	first := removeEntries(root, st)
	_ = root.Close()
	if first != nil {
		return first // the marker stays, so a later sweep still owns the directory
	}
	return rmTree(dir) // only the marker is left
}

// removeEntries removes everything in root but the owner marker, returning the
// first error. inspected is what Lstat said about the directory.
func removeEntries(root *os.Root, inspected os.FileInfo) error {
	if opened, err := root.Stat("."); err != nil || !os.SameFile(inspected, opened) {
		return errors.New("the directory changed while it was being opened; nothing was removed")
	}
	ents, first := fs.ReadDir(root.FS(), ".")
	for _, e := range ents {
		if e.Name() == ownerMarker {
			continue
		}
		if err := rmEntry(root, e.Name()); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// writeOwnerMarkerFn is a variable so a test can look at the directory at the
// moment the marker is written.
var writeOwnerMarkerFn = writeOwnerMarker

// writeOwnerMarker records the state directory that owns work.
func writeOwnerMarker(work, state string, dry bool) error {
	text := state + "\n"
	if dry {
		text += dryRunTag + "\n"
	}
	return os.WriteFile(filepath.Join(work, ownerMarker), []byte(text), 0o600)
}

// sweepTemp removes the leftover temporary HOMEs under parent that this state
// directory owns. Only real directories (never links) named with our prefix,
// directly under parent, owned by the current user and carrying a marker (a
// regular file, not a link) that names exactly this state directory qualify.
// RemoveAll unlinks links instead of following them, so the profile root a
// leftover links to is never entered. Failures are returned as warnings.
func sweepTemp(parent, state string) (removed int, warns []string) {
	ents, err := os.ReadDir(parent)
	if err != nil {
		return 0, nil
	}
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), tempPrefix) {
			continue
		}
		dir := filepath.Join(parent, e.Name())
		st, err := os.Lstat(dir)
		if err != nil || !st.IsDir() || fsutil.IsReparsePoint(st) || !ownedByCurrentUser(dir, st) {
			continue
		}
		mp := filepath.Join(dir, ownerMarker)
		ms, err := os.Lstat(mp)
		if err != nil || !ms.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(mp)
		if err != nil {
			continue
		}
		lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
		if lines[0] != state {
			continue
		}
		if len(lines) > 1 && lines[1] == dryRunTag && time.Since(ms.ModTime()) < dryRunGrace {
			continue
		}
		if err := removeTree(dir); err != nil {
			warns = append(warns, fmt.Sprintf("warning: could not remove the leftover temporary HOME %s: %v (it may hold a copy of agent state; delete it by hand)", dir, err))
			continue
		}
		removed++
	}
	return removed, warns
}
