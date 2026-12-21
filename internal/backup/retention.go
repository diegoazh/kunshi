package backup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"time"

	"github.com/diegoazh/kunshi/internal/fsutil"
)

// This file is the retention of backups: which ones exist, how old and how
// big they are, which ones to keep, and removing one safely. It is not
// prune.go, which is what a restore does to files that did not exist in a backup.

// idFormat is the layout of the time part of a backup ID.
const idFormat = "20060102T150405Z"

// idRe is a backup ID: the UTC creation time, plus "-N" after a collision.
var idRe = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z(-[0-9]+)?$`)

// IsID reports whether name is shaped like a backup ID Create produces.
func IsID(name string) bool { return idRe.MatchString(name) }

// IDTime is the creation time an ID records.
func IDTime(id string) (time.Time, bool) {
	if !IsID(id) {
		return time.Time{}, false
	}
	t, err := time.Parse(idFormat, id[:len(idFormat)])
	return t, err == nil
}

// Listing is what the backups directory of a profile holds.
type Listing struct {
	IDs     []string // real directories with a backup ID, oldest first
	Ignored []string // everything else: never deleted by retention
}

// ListIDs lists the direct children of <state>/backups/<profile>. Only a real
// directory (not a link or a junction) with a backup ID name counts as a
// backup. A missing directory is an empty listing.
func ListIDs(state, profile string) (Listing, error) {
	var l Listing
	if !safeName.MatchString(profile) {
		return l, fmt.Errorf("invalid profile name %q", profile)
	}
	ents, err := readDirOrNone(filepath.Join(state, "backups"), filepath.Join(state, "backups", profile))
	if err != nil {
		return l, err
	}
	for _, e := range ents {
		if e.IsDir() && IsID(e.Name()) && !isLinkEntry(e) {
			l.IDs = append(l.IDs, e.Name())
		} else {
			l.Ignored = append(l.Ignored, e.Name())
		}
	}
	sort.Slice(l.IDs, func(i, j int) bool { return idLess(l.IDs[i], l.IDs[j]) })
	sort.Strings(l.Ignored)
	return l, nil
}

// readDir lists a directory; a variable so tests can make it report "not
// exist" the way Windows does for a path through a file.
var readDir = os.ReadDir

// readDirOrNone lists the last of chain (each one inside the previous), and
// returns no entries when it truly does not exist. Windows reports a path
// that runs through a regular file as "not found", where Unix says "not a
// directory"; so when the listing says not-exist, every folder of the chain
// that is there must be a real directory, or it is an error, never "no
// backups".
func readDirOrNone(chain ...string) ([]fs.DirEntry, error) {
	ents, err := readDir(chain[len(chain)-1])
	if !errors.Is(err, fs.ErrNotExist) {
		return ents, err
	}
	for _, d := range chain {
		st, lerr := os.Lstat(d)
		if errors.Is(lerr, fs.ErrNotExist) {
			return nil, nil
		}
		if lerr != nil {
			return nil, lerr
		}
		if !st.IsDir() || fsutil.IsReparsePoint(st) {
			return nil, fmt.Errorf("%s is a link or not a directory", d)
		}
	}
	return nil, nil
}

// isLinkEntry reports whether a directory entry is a link of any kind.
func isLinkEntry(e fs.DirEntry) bool {
	st, err := e.Info()
	return err != nil || fsutil.IsReparsePoint(st)
}

// ProfilesWithBackups lists the names of the directories directly under
// <state>/backups, sorted. A missing directory is an empty list.
func ProfilesWithBackups(state string) ([]string, error) {
	ents, err := readDirOrNone(filepath.Join(state, "backups"))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range ents {
		if e.IsDir() && !isLinkEntry(e) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// Retention is the outcome of Select.
type Retention struct {
	Kept      []string // oldest first: the newest ones, plus the protected ones
	Drop      []string // oldest first
	Protected []string // kept only because they are protected (older than the newest ones)
}

// Select keeps the newest keep of ids (oldest first, as ListIDs returns them)
// and drops the rest, except the protected IDs, which are always kept.
func Select(ids []string, keep int, protect ...string) Retention {
	var r Retention
	cut := max(len(ids)-keep, 0)
	for i, id := range ids {
		switch {
		case i >= cut:
			r.Kept = append(r.Kept, id)
		case slices.Contains(protect, id):
			r.Kept = append(r.Kept, id)
			r.Protected = append(r.Protected, id)
		default:
			r.Drop = append(r.Drop, id)
		}
	}
	return r
}

// plainBackupDir checks that <state>/backups/<profile>/<id> is reachable
// through real directories only and is one itself, and returns the profile
// directory and what Lstat said about the backup. ErrNotExist means there is
// nothing to do.
func plainBackupDir(state, profile, id string) (parent string, st os.FileInfo, err error) {
	if !safeName.MatchString(profile) || !IsID(id) {
		return "", nil, fmt.Errorf("invalid profile or backup id %q/%q", profile, id)
	}
	parent = filepath.Join(state, "backups", profile)
	for _, d := range []string{filepath.Join(state, "backups"), parent} {
		ds, err := os.Lstat(d)
		if err != nil {
			return "", nil, err
		}
		if !ds.IsDir() || fsutil.IsReparsePoint(ds) {
			return "", nil, fmt.Errorf("%s is a link or not a directory; refusing to touch backups through it", d)
		}
	}
	st, err = os.Lstat(filepath.Join(parent, id))
	if err != nil {
		return "", nil, err
	}
	if !st.IsDir() || fsutil.IsReparsePoint(st) {
		return "", nil, fmt.Errorf("%s is a link or not a directory; refusing to touch it", filepath.Join(parent, id))
	}
	return parent, st, nil
}

// Size is the sum of the sizes of the regular files of a backup. Nothing is
// followed: a link (or a junction) counts for nothing and is not entered.
func Size(state, profile, id string) (int64, error) {
	parent, _, err := plainBackupDir(state, profile, id)
	if err != nil {
		return 0, err
	}
	var total int64
	err = filepath.WalkDir(filepath.Join(parent, id), func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			total += info.Size()
		}
		return nil
	})
	return total, err
}

var (
	// retentionRemove removes one backup, relative to the handle of its
	// profile directory and without following a link; a variable so tests can
	// fail it or swap the tree at that moment.
	retentionRemove = func(r *os.Root, name string) error { return r.RemoveAll(name) }
	// openedBackup stats the backup through the opened handle; a variable so
	// tests can fail it.
	openedBackup = func(r *os.Root, name string) (os.FileInfo, error) { return r.Lstat(name) }
)

// Delete removes one backup. It deletes only a real directory with a backup
// ID name that is a direct child of <state>/backups/<profile>, and nothing
// else. Nothing walks by path: the profile directory is inspected, opened
// once as an os.Root, and the backup is confirmed (os.SameFile) to be the
// directory that was inspected and then removed through that handle, which
// never follows a link. A link swapped in while it runs is unlinked or
// skipped, never entered. A backup that is already gone is not an error.
func Delete(state, profile, id string) error {
	parent, st, err := plainBackupDir(state, profile, id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer root.Close()
	// This check against the Lstat of plainBackupDir also catches a parent
	// directory swapped between that Lstat and os.OpenRoot: the root then
	// resolves a different tree, and what it opens is not the inspected
	// directory. Do not drop it.
	if opened, err := openedBackup(root, id); err != nil || !os.SameFile(st, opened) {
		return fmt.Errorf("backup %s/%s changed while it was being opened; nothing was removed", profile, id)
	}
	return retentionRemove(root, id)
}
