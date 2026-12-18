package backup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/diegoazh/kunshi/internal/fsutil"
)

// pruneRemove removes one entry of an opened directory, relative to its handle
// and without following a link; a variable so tests can fail it or swap the
// tree at that moment.
var pruneRemove = func(r *os.Root, name string) error { return r.Remove(name) }

// pruneFailure is a path that pruning could not remove or walk.
type pruneFailure struct {
	path string
	err  error
}

// pruneResult is what pruneDir did: the new files it removed and what it could
// not do.
type pruneResult struct {
	pruned     int
	notRemoved []pruneFailure // entries that are not directories and that stayed
	notWalked  []pruneFailure // directories whose content was not (fully) listed
}

// pruneDir removes every entry below the managed directory d that is not a
// directory and that keep does not name, and then the directories that are
// empty, keeping d itself. Links are entries like any other: a link is removed
// and never followed, and a directory that is not a plain directory (a link or
// a reparse point, a junction on Windows) is not entered, and neither is a
// directory that blocked names (anywhere below d, or d itself). A missing d is not an
// error. One failure does not stop the rest.
//
// Nothing here walks by path. Each directory is inspected with Lstat, opened
// with os.OpenRoot, confirmed to be the directory that was inspected with
// os.SameFile, and listed and emptied through that handle, the same approach as
// removeTreeOnce in the engine. A directory that is swapped for a link while
// the prune runs is therefore never entered, and an entry is removed from the
// directory that was opened wherever its path now leads: nothing outside d is
// touched. A handle is closed before the directory is removed (Windows cannot
// remove an open directory).
func pruneDir(d string, keep, blocked func(path string) bool) (res pruneResult) {
	if blocked(d) {
		return res
	}
	st, err := os.Lstat(d)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return res
	case err != nil:
		res.notWalked = append(res.notWalked, pruneFailure{d, err})
		return res
	case !st.IsDir() || fsutil.IsReparsePoint(st):
		// A link or a file where the directory was: not entered, judged like a file.
		if keep(d) {
			return res
		}
		parent, err := os.OpenRoot(filepath.Dir(d))
		if err != nil {
			res.notRemoved = append(res.notRemoved, pruneFailure{d, err})
			return res
		}
		defer parent.Close()
		res.removeFile(parent, filepath.Base(d), d)
		return res
	}
	root, err := os.OpenRoot(d)
	if err != nil {
		res.notWalked = append(res.notWalked, pruneFailure{d, err})
		return res
	}
	defer root.Close()
	res.walk(root, st, d, keep, blocked)
	return res
}

var errSwapped = errors.New("the directory changed while it was being opened; it was not entered")

// walk prunes the directory path, opened as dir; inspected is what Lstat said
// about it.
func (res *pruneResult) walk(dir *os.Root, inspected os.FileInfo, path string, keep, blocked func(string) bool) {
	if opened, err := dir.Stat("."); err != nil || !os.SameFile(inspected, opened) {
		res.notWalked = append(res.notWalked, pruneFailure{path, errSwapped})
		return
	}
	ents, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		res.notWalked = append(res.notWalked, pruneFailure{path, err})
	}
	for _, e := range ents {
		p := filepath.Join(path, e.Name())
		st, err := dir.Lstat(e.Name())
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue // gone since it was listed
		case err != nil:
			res.notWalked = append(res.notWalked, pruneFailure{p, err})
		case !st.IsDir() || fsutil.IsReparsePoint(st):
			if !keep(p) {
				res.removeFile(dir, e.Name(), p)
			}
		case blocked(p):
			// A link that became a directory: never entered, nothing in it removed.
		default:
			child, err := dir.OpenRoot(e.Name())
			if err != nil {
				res.notWalked = append(res.notWalked, pruneFailure{p, err})
				continue
			}
			res.walk(child, st, p, keep, blocked)
			_ = child.Close()
			_ = pruneRemove(dir, e.Name()) // only an empty directory goes; the failure of a full one is the filter
		}
	}
}

func (res *pruneResult) removeFile(dir *os.Root, name, path string) {
	if err := pruneRemove(dir, name); err != nil {
		res.notRemoved = append(res.notRemoved, pruneFailure{path, err})
		return
	}
	res.pruned++
}
