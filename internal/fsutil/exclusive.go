package fsutil

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// exclusiveFile is the part of *os.File that WriteFileExclusive uses; tests
// replace it to make a step fail.
type exclusiveFile interface {
	Write([]byte) (int, error)
	Sync() error
	Close() error
	Name() string
}

// fileOps are the system calls behind WriteFileExclusive.
type fileOps struct {
	createTemp func(dir, pattern string) (exclusiveFile, error)
	link       func(oldname, newname string) error
	createExcl func(path string, perm os.FileMode) (exclusiveFile, error)
}

func defaultOps() fileOps {
	return fileOps{
		createTemp: func(dir, pattern string) (exclusiveFile, error) { return os.CreateTemp(dir, pattern) },
		link:       os.Link,
		createExcl: func(path string, perm os.FileMode) (exclusiveFile, error) {
			return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		},
	}
}

// WriteFileExclusive creates path with data and perm, and never replaces
// anything: if something is already there, even a broken link, the error
// satisfies errors.Is(err, fs.ErrExist) and the existing entry is untouched.
//
// The data is written to a temp file in the same directory and synced, then
// hard-linked to path, an operation that fails if path exists. A crash leaves
// either no file at path or the complete one, never a partial file. On a file
// system without hard links the file is instead created in place with
// O_EXCL: it still never overwrites, and a failed write removes what it made,
// but a crash in the middle can leave a partial file. The temp file is always
// removed.
func WriteFileExclusive(path string, data []byte, perm os.FileMode) error {
	return writeExclusive(path, data, perm, defaultOps())
}

func writeExclusive(path string, data []byte, perm os.FileMode, ops fileOps) error {
	tmp, err := ops.createTemp(filepath.Dir(path), ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := fillFile(tmp, data, perm); err != nil {
		return err
	}
	err = ops.link(tmp.Name(), path)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	// No hard links here (or not on this file system): create in place.
	f, ferr := ops.createExcl(path, perm)
	if ferr != nil {
		return ferr
	}
	if err := fillFile(f, data, perm); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

// fillFile writes data to f, applies perm, syncs and closes it. The file is
// closed on every path.
func fillFile(f exclusiveFile, data []byte, perm os.FileMode) error {
	_, werr := f.Write(data)
	var cherr error
	if c, ok := f.(interface{ Chmod(os.FileMode) error }); ok {
		cherr = c.Chmod(perm)
	}
	serr := f.Sync()
	return errors.Join(werr, cherr, serr, f.Close())
}
