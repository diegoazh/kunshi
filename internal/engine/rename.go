package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/fsutil"
)

// Renaming a profile carries the history that the state directory keeps under
// its name. A record of the rename is written before the first change and
// removed last. The order is: record, folders, manifests, config, record
// removal. Writing the config is the point of no return: a rename that fails
// before it is undone at once by renaming the history back, and one that was
// killed is undone by the next run that changes something (RecoverRename).
// Every step looks at the disk to see whether it is already done, which makes
// it safe to repeat.

// The kinds of history, each a folder of the state directory with one entry
// per profile.
const (
	pieceBackups  = "backups"
	pieceLastSync = "last-sync"
	pieceHome     = "gentle-ai-home"
	pieceUpstream = "upstream"
	// pieceRemembered holds the new top-level entries that are backed up.
	pieceRemembered = "remembered"
)

var renamePieces = []string{pieceBackups, pieceLastSync, pieceHome, pieceUpstream, pieceRemembered}

const pendingRenameFile = "pending-rename.json"

// RenameResult is what RenameProfile moved.
type RenameResult struct {
	Backups []string // backups that are now the new name's
	// Unreadable are the folders among the backups whose manifest is corrupt or
	// names something else: they moved along and were not altered.
	Unreadable                                   []string
	LastSync, GentleAIHome, Upstream, Remembered bool
}

// pendingRename is the record of an unfinished rename. It is data on disk, so
// readPendingRename checks all of it before any use.
type pendingRename struct {
	Version int      `json:"version"`
	Old     string   `json:"old"`
	New     string   `json:"new"`
	Config  string   `json:"config"`
	Pieces  []string `json:"pieces"`  // the history that existed under Old
	Backups []string `json:"backups"` // the backups whose manifest changes
}

// RenameHook runs before each step of a rename or of its recovery; a variable
// so tests, here and in the command line, can fail or interrupt one.
var RenameHook = func(string) error { return nil }

func pendingRenamePath(env Env) string { return filepath.Join(env.StateDir, pendingRenameFile) }

// RecoverRename deals with a rename that was interrupted: it is undone, or,
// when the config already has the new name, completed. Every
// command that changes something calls it under the run lock, before its own
// work. The line says what was done; it is empty when nothing was pending.
// cfgPath is the config named on the command line, which must be the one the
// rename was started with. The config is never written here.
func RecoverRename(env Env, cfgPath string) (string, error) {
	rec, err := readPendingRename(env)
	if err != nil || rec == nil {
		return "", err
	}
	outcome := "undone"
	fail := func(err error) (string, error) {
		return "", fmt.Errorf("a rename of %s to %s was interrupted and could not be %s: %w; its record %s was kept and nothing was overwritten", rec.Old, rec.New, outcome, err, pendingRenamePath(env))
	}
	if cfgPath, err = filepath.Abs(cfgPath); err != nil {
		return fail(err)
	}
	if !fsutil.SamePath(rec.Config, cfgPath) {
		return fail(fmt.Errorf("it was started with --config %s; run a command with that config, or, if that config is gone for good, check which name the state uses and remove %s", rec.Config, pendingRenamePath(env)))
	}
	cfg, err := config.Load(cfgPath, env.Home)
	if err != nil {
		return fail(err)
	}
	has := func(name string) bool {
		return slices.ContainsFunc(cfg.Profiles, func(p config.Profile) bool { return p.Name == name })
	}
	line := "was interrupted; it was undone"
	switch oldIn, newIn := has(rec.Old), has(rec.New); {
	case oldIn && newIn:
		return fail(fmt.Errorf("both %s and %s are configured in %s", rec.Old, rec.New, cfgPath))
	case !oldIn && !newIn:
		return fail(fmt.Errorf("neither %s nor %s is configured in %s", rec.Old, rec.New, cfgPath))
	case newIn:
		line, outcome = "was interrupted after it took effect; its record was removed", "completed"
		// Nothing is left to do after a normal commit; a name edited by hand
		// after a kill leaves history behind.
		if err := carryHistory(env, rec, rec.Old, rec.New); err != nil {
			return fail(err)
		}
	default:
		if err := carryHistory(env, rec, rec.New, rec.Old); err != nil {
			return fail(err)
		}
	}
	if err := removePendingRename(env); err != nil {
		return fail(err)
	}
	return fmt.Sprintf("a rename of %s to %s %s", rec.Old, rec.New, line), nil
}

func removePendingRename(env Env) error {
	if err := RenameHook("record"); err != nil {
		return err
	}
	return os.Remove(pendingRenamePath(env))
}

// recordable reports whether the record can hold path and give it back: JSON
// replaces bytes that are not UTF-8, and a control character would garble the
// messages that name it.
func recordable(path string) bool {
	return utf8.ValidString(path) && strings.IndexFunc(path, unicode.IsControl) < 0
}

// readPendingRename returns nil when no rename is unfinished.
func readPendingRename(env Env) (*pendingRename, error) {
	path := pendingRenamePath(env)
	invalid := func(why string) (*pendingRename, error) {
		return nil, fmt.Errorf("%s is not a valid pending rename record (%s); nothing was changed. If no rename is unfinished, remove that file", path, why)
	}
	st, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	case !st.Mode().IsRegular():
		return invalid("not a regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r pendingRename
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return invalid("not readable")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return invalid("data after the record")
	}
	switch {
	case r.Version != 1:
		return invalid("unknown version")
	case !config.ValidName(r.Old) || !config.ValidName(r.New) || r.Old == r.New:
		return invalid("bad profile names")
	case !filepath.IsAbs(r.Config) || filepath.Clean(r.Config) != r.Config || !recordable(r.Config):
		return invalid("bad config path")
	case slices.ContainsFunc(r.Pieces, func(p string) bool { return !slices.Contains(renamePieces, p) }):
		return invalid("unknown kind of history")
	case slices.ContainsFunc(r.Backups, func(id string) bool { return !config.ValidName(id) }):
		return invalid("bad backup id")
	}
	return &r, nil
}

// RenameProfile renames a profile in the config at cfgPath together with its
// history. The caller holds the run lock and has called RecoverRename.
func RenameProfile(env Env, cfgPath, from, to string) (RenameResult, error) {
	var res RenameResult
	cfgPath, err := filepath.Abs(cfgPath)
	if err != nil {
		return res, err
	}
	rec, err := planRename(env, cfgPath, from, to)
	if err != nil {
		return res, err
	}
	if err := writePendingRename(env, rec); err != nil {
		return res, fmt.Errorf("nothing was changed: %w", err)
	}
	if err := applyRename(env, rec); err != nil {
		return res, err
	}
	res.Backups = rec.Backups
	res.LastSync = slices.Contains(rec.Pieces, pieceLastSync)
	res.GentleAIHome = slices.Contains(rec.Pieces, pieceHome)
	res.Upstream = slices.Contains(rec.Pieces, pieceUpstream)
	res.Remembered = slices.Contains(rec.Pieces, pieceRemembered)
	// Only for the report: the rename is complete.
	ents, _ := os.ReadDir(piecePath(env, pieceBackups, rec.New))
	for _, e := range ents {
		if !e.IsDir() || slices.Contains(rec.Backups, e.Name()) {
			continue
		}
		// In a rename of case only, a manifest may already spell the new name.
		if _, err := backup.Load(env.StateDir, rec.New, e.Name()); err != nil || !strings.EqualFold(rec.Old, rec.New) {
			res.Unreadable = append(res.Unreadable, e.Name())
		}
	}
	return res, nil
}

// applyRename carries the history over, writes the config and removes the
// record. When it fails before the config changed, undoing it is renaming the
// history back.
func applyRename(env Env, rec *pendingRename) error {
	err := carryHistory(env, rec, rec.Old, rec.New)
	if err == nil {
		if err = RenameHook("config"); err == nil {
			err = config.RenameProfile(rec.Config, env.Home, rec.Old, rec.New)
		}
	}
	if err != nil {
		uerr := carryHistory(env, rec, rec.New, rec.Old)
		if uerr == nil {
			uerr = os.Remove(pendingRenamePath(env))
		}
		if uerr != nil {
			return fmt.Errorf("the rename failed: %w; undoing it failed too: %w; the record %s was kept, and the next command that changes something tries again", err, uerr, pendingRenamePath(env))
		}
		return fmt.Errorf("the rename failed: %w; everything is back under %s", err, rec.Old)
	}
	if err := removePendingRename(env); err != nil {
		return fmt.Errorf("profile %s is now %s, but the record of the rename could not be removed: %w; the next command that changes something removes it", rec.Old, rec.New, err)
	}
	return nil
}

// carryHistory moves the history of a rename from one of its names to the
// other: first the folders and files, then the manifests that name from. What
// is already under to is left as it is, so it can be run again at any point.
func carryHistory(env Env, rec *pendingRename, from, to string) error {
	for _, piece := range rec.Pieces {
		there, _, err := locatePiece(env, piece, from, to)
		if err != nil {
			return err
		}
		if !there {
			continue
		}
		if err := RenameHook("move " + piece); err != nil {
			return err
		}
		// Looked at again right before: a rename replaces a file.
		if _, taken, err := locatePiece(env, piece, from, to); err != nil {
			return err
		} else if taken {
			return existsError(env, piece, to)
		}
		if err := fsutil.Rename(piecePath(env, piece, from), piecePath(env, piece, to)); err != nil {
			return err
		}
	}
	// Only the manifests listed before the first change: any other one is
	// corrupt or was already naming something else, and stays untouched.
	for _, id := range rec.Backups {
		if err := RenameHook("manifest " + id); err != nil {
			return err
		}
		// A backup deleted by hand since the record was written is nothing to do.
		if err := backup.RenameManifest(env.StateDir, to, id, from, to); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// planRename makes every check of a new rename and returns its record.
// Nothing is written.
func planRename(env Env, cfgPath, from, to string) (*pendingRename, error) {
	if !recordable(cfgPath) {
		return nil, fmt.Errorf("the config path %q holds a control character or is not valid UTF-8, so a rename cannot record it; nothing was changed", cfgPath)
	}
	if err := config.CheckRename(cfgPath, env.Home, from, to); err != nil {
		return nil, err
	}
	rec := &pendingRename{Version: 1, Old: from, New: to, Config: cfgPath}
	for _, piece := range renamePieces {
		oldThere, newThere, err := locatePiece(env, piece, from, to)
		if err != nil {
			return nil, err
		}
		// An entry that both spellings lead to is the old name's own history,
		// even when it is already spelled like the new one.
		aliased := strings.EqualFold(from, to) && sameEntry(piecePath(env, piece, from), piecePath(env, piece, to))
		if newThere && !aliased {
			return nil, existsError(env, piece, to)
		}
		if oldThere || newThere {
			rec.Pieces = append(rec.Pieces, piece)
		}
	}
	if err := checkShared(env, cfgPath, from); err != nil {
		return nil, err
	}
	if slices.Contains(rec.Pieces, pieceBackups) {
		ents, err := os.ReadDir(piecePath(env, pieceBackups, from))
		if err != nil {
			return nil, err
		}
		for _, e := range ents {
			if !e.IsDir() {
				continue
			}
			// A manifest that is there but cannot be read may well be healthy:
			// moved as it is, it would no longer restore.
			var pe *fs.PathError
			switch _, err := backup.Load(env.StateDir, from, e.Name()); {
			case err == nil:
				rec.Backups = append(rec.Backups, e.Name())
			case errors.As(err, &pe) && !errors.Is(err, fs.ErrNotExist):
				return nil, fmt.Errorf("nothing was changed: %w", err)
			}
		}
	}
	return rec, nil
}

// checkShared refuses a profile whose history is also another's: two names
// that differ only in case on a file system that ignores it.
func checkShared(env Env, cfgPath, name string) error {
	cfg, err := config.Load(cfgPath, env.Home)
	if err != nil {
		return err
	}
	for _, p := range cfg.Profiles {
		if p.Name == name || !strings.EqualFold(p.Name, name) {
			continue
		}
		for _, piece := range renamePieces {
			if sameEntry(piecePath(env, piece, name), piecePath(env, piece, p.Name)) {
				return fmt.Errorf("profiles %s and %s share %s on this file system; it cannot be renamed for one of them", name, p.Name, piecePath(env, piece, name))
			}
		}
	}
	return nil
}

// sameEntry reports whether two paths that exist are one entry.
func sameEntry(a, b string) bool {
	sa, errA := os.Lstat(a)
	sb, errB := os.Lstat(b)
	return errA == nil && errB == nil && os.SameFile(sa, sb)
}

func existsError(env Env, piece, name string) error {
	return fmt.Errorf("state already exists under %s: %s (it is never merged or overwritten; move or delete it first)", name, piecePath(env, piece, name))
}

func writePendingRename(env Env, rec *pendingRename) error {
	if err := RenameHook("start"); err != nil {
		return err
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if err := fsutil.MkdirAllPrivate(env.StateDir); err != nil {
		return err
	}
	return fsutil.WriteFileExclusive(pendingRenamePath(env), data, 0o600)
}

func piecePath(env Env, piece, name string) string {
	if piece == pieceLastSync {
		return lastSyncPath(env, name)
	}
	return filepath.Join(env.StateDir, piece, name)
}

// locatePiece reports under which of the two names one kind of history is.
// It refuses links and anything of an unexpected type, so nothing is moved or
// read through one. When the names differ only in case and the file system
// takes both spellings for one entry, the spelling on disk decides.
func locatePiece(env Env, piece, from, to string) (oldThere, newThere bool, err error) {
	parent := filepath.Join(env.StateDir, piece)
	if st, err := lstatIfThere(parent); err != nil || st == nil {
		return false, false, err
	} else if !st.IsDir() || fsutil.IsReparsePoint(st) {
		return false, false, fmt.Errorf("%s is a link or not a directory; nothing is moved through it", parent)
	}
	var found [2]os.FileInfo
	for i, name := range []string{from, to} {
		p := piecePath(env, piece, name)
		st, err := lstatIfThere(p)
		if err != nil {
			return false, false, err
		}
		if st == nil {
			continue
		}
		switch {
		case fsutil.IsReparsePoint(st):
			return false, false, fmt.Errorf("%s is a link; it is not followed or moved", p)
		case piece == pieceLastSync && !st.Mode().IsRegular():
			return false, false, fmt.Errorf("%s is not a regular file", p)
		case piece != pieceLastSync && !st.IsDir():
			return false, false, fmt.Errorf("%s is not a directory", p)
		}
		if piece == pieceBackups {
			if err := checkBackupLinks(p); err != nil {
				return false, false, err
			}
		}
		found[i] = st
	}
	oldThere, newThere = found[0] != nil, found[1] != nil
	if oldThere && newThere && strings.EqualFold(from, to) && os.SameFile(found[0], found[1]) {
		ents, err := os.ReadDir(parent)
		if err != nil {
			return false, false, err
		}
		spelled := func(name string) bool {
			base := filepath.Base(piecePath(env, piece, name))
			return slices.ContainsFunc(ents, func(e fs.DirEntry) bool { return e.Name() == base })
		}
		switch {
		case !spelled(to):
			newThere = false
		case !spelled(from):
			oldThere = false
		}
	}
	return oldThere, newThere, nil
}

// lstatIfThere is os.Lstat where a missing path is not an error.
func lstatIfThere(p string) (os.FileInfo, error) {
	st, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return st, err
}

// checkBackupLinks refuses a link where a profile's backups are read: a
// backup folder or its manifest.
func checkBackupLinks(dir string) error {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range ents {
		p := filepath.Join(dir, e.Name())
		for _, q := range []string{p, filepath.Join(p, "manifest.json")} {
			st, err := os.Lstat(q)
			if err == nil && fsutil.IsReparsePoint(st) {
				return fmt.Errorf("%s is a link; it is not followed or moved", q)
			}
			if !e.IsDir() {
				break
			}
		}
	}
	return nil
}
