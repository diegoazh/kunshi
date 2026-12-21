package backup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/diegoazh/kunshi/internal/fsutil"
)

// unfinishedName is the marker a sync writes inside its backup while it runs.
// It cannot collide with what a backup holds (manifest.json, files/, linked/).
// A backup with the marker is a complete, valid backup: Load, Verify and
// Restore ignore the marker. It only means that the sync that took the backup
// did not reach its end, so the profile may be half-written and this backup is
// the only copy of it as it was before that run.
const unfinishedName = "unfinished"

const unfinishedText = "the sync that took this backup did not finish\n"

// MarkUnfinished writes the marker into an existing backup. It refuses a
// backup that is not a real directory directly under the profile's folder.
func MarkUnfinished(state, profile, id string) error {
	parent, _, err := plainBackupDir(state, profile, id)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(parent, id, unfinishedName), []byte(unfinishedText), 0o600)
}

// ClearUnfinished removes the marker. A backup or a marker that is not there is
// not an error.
func ClearUnfinished(state, profile, id string) error {
	parent, _, err := plainBackupDir(state, profile, id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	err = os.Remove(filepath.Join(parent, id, unfinishedName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// IsUnfinished reports whether the backup carries the marker: a regular file,
// not a link or a directory. Anything that cannot be read counts as not marked.
func IsUnfinished(state, profile, id string) bool {
	parent, _, err := plainBackupDir(state, profile, id)
	if err != nil {
		return false
	}
	st, err := os.Lstat(filepath.Join(parent, id, unfinishedName))
	return err == nil && st.Mode().IsRegular()
}
