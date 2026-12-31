// Package backup snapshots the files a sync may touch into a tool-owned
// directory (0700/0600) with a SHA-256 manifest, and restores them.
//
// Backups of .claude.json hold secrets: contents are stored but never
// returned in errors or reports.
package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/link"
)

const (
	kindFile    = "file"
	kindSymlink = "symlink"
	// kindJunction is a Windows junction among the managed paths. It is handled
	// like a symlink (the link is recorded, the linked content copied for manual
	// recovery) but is put back through internal/link, since creating a symlink
	// needs a privilege there. Manifests written before it existed have none.
	kindJunction = "junction"
	kindAbsent   = "absent"
)

// Target is a path a run may touch. Dir targets are walked recursively.
type Target struct {
	Path string
	Dir  bool
	// Keep marks a directory nothing is ever removed from: a restore only puts
	// back the files the backup holds.
	Keep bool
}

// Entry records one path as it was when the backup was taken.
type Entry struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Mode   uint32 `json:"mode,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Link   string `json:"link,omitempty"`
	Blob   string `json:"blob,omitempty"`
}

// Manifest describes a backup.
type Manifest struct {
	Version         int       `json:"version"`
	ID              string    `json:"id"`
	Profile         string    `json:"profile"`
	Created         time.Time `json:"created"`
	GentleAIVersion string    `json:"gentle_ai_version"`
	Entries         []Entry   `json:"entries"`
	Dirs            []string  `json:"dirs"` // Dir targets, including ones absent at backup time
	// AbsentDirs are the Dir targets that did not exist: when the rollback of a
	// failed run prunes files from one and it ends up empty, it is removed too.
	AbsentDirs []string     `json:"absent_dirs,omitempty"`
	KeepDirs   []string     `json:"keep_dirs,omitempty"` // the Dir targets marked Keep
	Links      []LinkRecord `json:"links,omitempty"`

	state string // the state directory the backup lives in (not stored); its walks of linked content skip it
}

// Seams so tests can make one write or removal fail (on Windows a file held
// open by another process cannot be replaced or removed).
var (
	restoreWrite = fsutil.WriteFileAtomic
	// restoreRemoveDir removes the directory that took a link's place.
	restoreRemoveDir = os.Remove
	// removeCreatedLink takes away a link the restore just created and found to
	// be on the way to an allowed path.
	removeCreatedLink = os.Remove
)

// IncompleteError is the error of a restore that wrote what it could and could
// not finish. The backup itself is never touched. Its text states only what
// failed, in three separate counts: entries that could not be put back, files
// that should not exist and could not be removed (an entry recorded as absent,
// or a new file that pruning could not remove) and directories whose walk for
// new files stopped, where new files may therefore remain.
type IncompleteError struct {
	Backup, Dir string   // backup id and its directory
	Total       int      // entries the restore had to put back (those recorded as absent or special are not among them)
	Reasons     []string // one line per failure: "path: reason"

	NotRestored []string // entries that could not be put back
	NotRemoved  []string // files that should not exist and could not be removed
	NotWalked   []string // directories whose walk for new files stopped
}

func (e *IncompleteError) Error() string {
	var parts []string
	if n := len(e.NotRestored); n > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d entries could not be restored", n, e.Total))
	}
	if n := len(e.NotRemoved); n > 0 {
		parts = append(parts, fmt.Sprintf("%d %s that should not exist could not be removed", n, plural(n, "file", "files")))
	}
	if n := len(e.NotWalked); n > 0 {
		parts = append(parts, fmt.Sprintf("%d %s could not be walked, so new files may remain in %s", n, plural(n, "directory", "directories"), plural(n, "it", "them")))
	}
	return fmt.Sprintf("the restore is incomplete: %s; backup %s is at %s and can be restored again once the cause is gone:\n  %s",
		strings.Join(parts, "; "), e.Backup, e.Dir, strings.Join(e.Reasons, "\n  "))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// RestoreResult counts what Restore did.
type RestoreResult struct {
	Restored, Removed, Pruned, LinksKept int
	Notes                                []string
	// OwnNotes are Notes without the description of every link, for callers
	// that summarize the links themselves.
	OwnNotes []string
}

var (
	safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	// blobName is the only name Create generates for a stored file.
	blobName = regexp.MustCompile(`^[0-9]{4,}$`)
)

func backupDir(state, profile, id string) string {
	return filepath.Join(state, "backups", profile, id)
}

// Create takes a backup of targets and returns its manifest.
func Create(state, profile string, now time.Time, targets []Target, gentleAIVersion string) (*Manifest, error) {
	if !safeName.MatchString(profile) {
		return nil, fmt.Errorf("invalid profile name %q", profile)
	}
	targets = append([]Target(nil), targets...)
	for i := range targets {
		t := &targets[i]
		if !filepath.IsAbs(t.Path) {
			return nil, fmt.Errorf("backup target %q is not absolute", t.Path)
		}
		t.Path = filepath.Clean(t.Path) // restore only accepts clean paths
	}
	parent := filepath.Join(state, "backups", profile)
	if err := fsutil.MkdirAllPrivate(parent); err != nil {
		return nil, err
	}
	base := now.UTC().Format("20060102T150405Z")
	id, dir := base, ""
	for n := 2; ; n++ {
		dir = filepath.Join(parent, id)
		err := fsutil.MkdirPrivate(dir)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
	if err := os.Mkdir(filepath.Join(dir, "files"), 0o700); err != nil {
		return nil, err
	}
	m := &Manifest{Version: 1, ID: id, Profile: profile, Created: now.UTC(), GentleAIVersion: gentleAIVersion, state: state}
	add := func(p string) error {
		e, err := snapshot(p)
		if err != nil {
			return err
		}
		if isLinkKind(e.Kind) {
			m.Links = append(m.Links, backupLink(state, dir, len(m.Links)+1, p, e.Link, linkWord(e.Kind)))
		}
		if e.Kind == kindFile {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			e.Blob = fmt.Sprintf("%04d", len(m.Entries))
			if err := os.WriteFile(filepath.Join(dir, "files", e.Blob), data, 0o600); err != nil {
				return err
			}
		}
		m.Entries = append(m.Entries, e)
		return nil
	}
	for _, t := range targets {
		if !t.Dir {
			if err := add(t.Path); err != nil {
				return nil, err
			}
			continue
		}
		m.Dirs = append(m.Dirs, t.Path)
		if t.Keep {
			m.KeepDirs = append(m.KeepDirs, t.Path)
		}
		if _, err := os.Lstat(t.Path); errors.Is(err, fs.ErrNotExist) {
			m.AbsentDirs = append(m.AbsentDirs, t.Path)
		}
		if err := walkFiles(t.Path, add); err != nil {
			return nil, err
		}
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0o600); err != nil {
		return nil, err
	}
	return m, nil
}

// snapshot describes the current state of p without reading it into the entry.
func snapshot(p string) (Entry, error) {
	e := Entry{Path: p}
	st, err := os.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		e.Kind = kindAbsent
	case err != nil:
		return e, err
	case st.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 && fsutil.LinkKind(p) != "":
		// On Windows a junction is shown as an irregular file; the reparse tag
		// tells it from a cloud placeholder or another reparse point that is not a link.
		e.Kind = kindSymlink
		if fsutil.LinkKind(p) == fsutil.KindJunction {
			e.Kind = kindJunction
		}
		if e.Link, err = os.Readlink(p); err != nil {
			return e, err
		}
	case st.Mode().IsRegular():
		e.Kind, e.Mode = kindFile, uint32(st.Mode().Perm())
		if e.SHA256, err = hashFile(p); err != nil {
			return e, err
		}
	case st.Mode()&(fs.ModeSocket|fs.ModeNamedPipe|fs.ModeDevice|fs.ModeCharDevice|fs.ModeIrregular) != 0:
		// Never opened: reading a FIFO would block.
		e.Kind = kindSpecial
	default:
		return e, fmt.Errorf("%s: unsupported file type %v", p, st.Mode().Type())
	}
	return e, nil
}

func hashFile(p string) (string, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// walkFiles calls fn for every non-directory under root (not following links).
// A missing root is not an error.
func walkFiles(root string, fn func(string) error) error {
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		return fn(p)
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// List returns the backup IDs of a profile in creation order.
func List(state, profile string) ([]string, error) {
	ents, err := os.ReadDir(filepath.Join(state, "backups", profile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range ents {
		if e.IsDir() {
			ids = append(ids, e.Name())
		}
	}
	sort.Slice(ids, func(i, j int) bool { return idLess(ids[i], ids[j]) })
	return ids, nil
}

// idLess orders "T" < "T-2" < "T-10".
func idLess(a, b string) bool {
	ba, na, _ := strings.Cut(a, "-")
	bb, nb, _ := strings.Cut(b, "-")
	if ba != bb {
		return ba < bb
	}
	if len(na) != len(nb) {
		return len(na) < len(nb)
	}
	return na < nb
}

// Load reads and parses a manifest.
func Load(state, profile, id string) (*Manifest, error) {
	if !safeName.MatchString(profile) || !safeName.MatchString(id) {
		return nil, fmt.Errorf("invalid profile or backup id %q/%q", profile, id)
	}
	data, err := os.ReadFile(filepath.Join(backupDir(state, profile, id), "manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("backup %s/%s: %w", profile, id, err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("backup %s/%s: corrupt manifest", profile, id)
	}
	if m.Profile != profile || m.ID != id {
		return nil, fmt.Errorf("backup %s/%s: manifest names %s/%s", profile, id, m.Profile, m.ID)
	}
	if err := m.validate(); err != nil {
		return nil, fmt.Errorf("backup %s/%s: %w", profile, id, err)
	}
	m.state = state
	return &m, nil
}

// validate checks the manifest structure. A manifest is data on disk, not
// something to trust: every name and kind is checked before any use.
func (m *Manifest) validate() error {
	for _, e := range m.Entries {
		name := filepath.Base(e.Path)
		switch e.Kind {
		case kindFile:
			if !blobName.MatchString(e.Blob) {
				return fmt.Errorf("invalid manifest: %s has a bad blob name", name)
			}
		case kindAbsent, kindSymlink, kindJunction, kindSpecial:
			if e.Blob != "" {
				return fmt.Errorf("invalid manifest: %s (%s) must not have a blob", name, e.Kind)
			}
			if isLinkKind(e.Kind) && e.Link == "" {
				return fmt.Errorf("invalid manifest: %s %s has no link target", e.Kind, name)
			}
		default:
			return fmt.Errorf("invalid manifest: %s has unknown kind %q", name, e.Kind)
		}
	}
	return m.validateLinks()
}

// Verify checks every stored blob against the manifest hashes.
func (m *Manifest) Verify(state string) error {
	for _, e := range m.Entries {
		if e.Blob == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(backupDir(state, m.Profile, m.ID), "files", e.Blob))
		if err != nil {
			return fmt.Errorf("backup %s: blob %s unreadable", m.ID, e.Blob)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != e.SHA256 {
			return fmt.Errorf("backup %s: hash mismatch for %s", m.ID, filepath.Base(e.Path))
		}
	}
	return nil
}

// Blob returns the backed-up contents of path. ok is false for paths that
// were absent or are symlinks.
func (m *Manifest) Blob(state, path string) ([]byte, bool, error) {
	for _, e := range m.Entries {
		if e.Path == path && e.Blob != "" {
			data, err := os.ReadFile(filepath.Join(backupDir(state, m.Profile, m.ID), "files", e.Blob))
			return data, err == nil, err
		}
	}
	return nil, false, nil
}

func within(p string, allowed []string) bool {
	for _, a := range allowed {
		if fsutil.Within(p, a) {
			return true
		}
	}
	return false
}

// allowedRoots resolves the allowed paths: each one with its real parent
// directory and, for the profile root alone, the directory it leads to when it
// is itself a link to a directory (a user may keep the root in a dotfiles
// repository). No other allowed path is followed as a link: what lies below a
// link at a top target would be outside the allowed area. It reads the disk as
// it is now, so a later call sees links created in between.
func allowedRoots(root string, others []string) ([]string, error) {
	roots := make([]string, 0, len(others)+2)
	for _, a := range append([]string{root}, others...) {
		c, err := canonical(a)
		if err != nil {
			return nil, fmt.Errorf("allowed path %s: %w", filepath.Base(a), err)
		}
		roots = append(roots, c)
	}
	if r, err := fsutil.Canonical(root); err == nil {
		if fi, err := os.Stat(r); err == nil && fi.IsDir() {
			roots = append(roots, r)
		}
	}
	return roots, nil
}

// walls is what guardPath judges a path against: the allowed roots, resolved
// once before the first write, and the links of the restore: those it created
// (what lies below them is judged by where they lead) and those it did not
// create, whose paths and everything below are not touched at all.
type walls struct {
	root    string
	others  []string
	roots   []string
	created []linkRef
	barred  []linkRef
}

// linkRef is a link entry of the backup: where, and where it leads.
type linkRef struct{ path, target string }

// guardPath is the check made right before a restore touches p. Nothing at or
// below a link that was not created is touched. Otherwise the real parent
// directory of p, resolved now, must be inside the allowed roots. Those are the
// ones resolved once, before the first write: only p is resolved here, so a
// link the restore created itself never widens the allowed area. created is
// there to tell the user why a path behind one was refused.
func (w *walls) guardPath(p string) error {
	p = filepath.Clean(p)
	for _, l := range w.barred {
		if sameOrBelow(p, l.path) {
			if !strictlyBelow(p, l.path) {
				return fmt.Errorf("%s is a link to %s (that target comes from the backup) and it was not created or changed: an allowed path lies below it, so a link there would make restores write wherever it leads. Nothing at or below it was touched. If that target is the expected one, create the link by hand and restore again", filepath.Base(p), l.target)
			}
			return fmt.Errorf("%s lies below %s, a link that was not created (see above); it was not touched", filepath.Base(p), l.path)
		}
	}
	c, err := canonical(p)
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(p), err)
	}
	if within(c, w.roots) {
		return nil
	}
	for _, l := range w.created {
		if p != l.path && fsutil.Within(p, l.path) {
			return fmt.Errorf("%s lies below %s, a link this restore created; it leads to %s, which comes from the backup, and the path was not touched: restore again only if that target is the expected one", filepath.Base(p), l.path, l.target)
		}
	}
	return fmt.Errorf("%s is outside the configured profile paths (checked again right before it was touched, with symlinks resolved); it was not touched", filepath.Base(p))
}

// onTheWay reports whether a link at p is, or once created was, on the way to
// an allowed path: an allowed path lies below p (holdsAllowed, which asks the
// file system when p exists, and judges by spelling when nothing exists yet, so
// that nothing has to be touched to know), or the allowed paths, resolved again
// now, no longer lie inside the roots resolved before the first write. Asked
// before a link is created and asked again right after.
func (w *walls) onTheWay(p string) bool {
	if holdsAllowed(p, append([]string{w.root}, w.others...)) {
		return true
	}
	now, err := allowedRoots(w.root, w.others)
	if err != nil {
		return true
	}
	for _, r := range now {
		if !within(r, w.roots) {
			return true
		}
	}
	return false
}

// sameOrBelow reports whether p is dir or lies below it. The file system
// decides what is the same entry (case, Unicode normalisation and folding
// differ between systems, and a manifest is not trusted to spell a path like
// the disk does): one of p's ancestors, or p, is the entry dir names, when that
// exists. Where nothing exists at dir, the spelling decides, ignoring case on
// every system (where the system is case-sensitive this only refuses more).
func sameOrBelow(p, dir string) bool {
	if under(p, dir) {
		return true
	}
	d, err := os.Lstat(dir)
	if err != nil {
		return false
	}
	for q := p; ; q = filepath.Dir(q) {
		if s, err := os.Lstat(q); err == nil && os.SameFile(s, d) {
			return true
		}
		if filepath.Dir(q) == q {
			return false
		}
	}
}

// strictlyBelow is sameOrBelow for a path that is not dir itself.
func strictlyBelow(p, dir string) bool {
	return filepath.Dir(p) != p && sameOrBelow(filepath.Dir(p), dir)
}

// under reports whether p is dir or lies below it by spelling, ignoring case.
func under(p, dir string) bool {
	return len(p) >= len(dir) && strings.EqualFold(p[:len(dir)], dir) && (len(p) == len(dir) || p[len(dir)] == filepath.Separator)
}

// checkNoRootLink refuses a manifest with a link entry at the profile root,
// whose resolved parent and name are root. The root is the one allowed path that
// is followed when it is a link, so a restore never creates or retargets it,
// whatever lies below it and however it is spelled. An entry whose path cannot
// be resolved is left to checkAgainst.
func (m *Manifest) checkNoRootLink(root string) error {
	for _, e := range m.Entries {
		if c, err := canonical(e.Path); isLinkKind(e.Kind) && err == nil && strings.EqualFold(c, root) {
			return fmt.Errorf("backup %s: %s is a link at the profile root; the restore was refused before anything was written (a restore never creates a link there, because the root is followed when it is a link)", m.ID, filepath.Base(e.Path))
		}
	}
	return nil
}

// reach lists the paths that resolving p passes through: p as spelled, and p
// with the links among its parent directories replaced by their targets one at
// a time (read link by link, so a link whose target does not exist yet, or a
// chain of links, is followed too). A link at the last component is not
// followed: p's own name stays.
func reach(p string) []string {
	out := []string{p}
	for hops, cur := 0, filepath.Dir(p); hops < 40; hops++ {
		next, ok := replaceFirstLink(cur)
		if !ok {
			break
		}
		out = append(out, filepath.Join(next, filepath.Base(p)))
		cur = next
	}
	return out
}

// replaceFirstLink replaces the outermost link among the components of p by
// where it leads.
func replaceFirstLink(p string) (string, bool) {
	var prefixes []string
	for q := p; ; q = filepath.Dir(q) {
		prefixes = append([]string{q}, prefixes...)
		if filepath.Dir(q) == q {
			break
		}
	}
	for _, q := range prefixes {
		if to, ok := fsutil.LinkTarget(q); ok {
			if !filepath.IsAbs(to) {
				to = filepath.Join(filepath.Dir(q), to)
			}
			return filepath.Join(to, p[len(q):]), true
		}
	}
	return "", false
}

// holdsAllowed reports whether an allowed path lies strictly below p, as
// spelled, as resolved now through the links on disk (an existing one, a
// dangling one, a chain of them) and as the file system names the entries. A
// link at p would then be on the way to that allowed path, and from the next
// restore on the allowed path would resolve to wherever the link leads.
func holdsAllowed(p string, allowed []string) bool {
	for _, a := range allowed {
		for _, r := range reach(filepath.Clean(a)) {
			if strictlyBelow(r, filepath.Clean(p)) {
				return true
			}
		}
	}
	return false
}

// checkAgainst rejects the whole restore unless every path in the manifest is
// absolute, clean and, with its real parent directory (symlinks resolved),
// inside one of the allowed roots. Nothing has been written yet. A link the
// restore itself creates is not there yet, so Restore checks each path again
// right before touching it (guardPath).
func (m *Manifest) checkAgainst(roots []string) error {
	paths := append(m.Dirs[:len(m.Dirs):len(m.Dirs)], entryPaths(m)...)
	for _, l := range m.Links {
		paths = append(paths, l.Path) // read and hashed later: judged like every other path
	}
	for _, p := range paths {
		name := filepath.Base(p)
		switch {
		case !filepath.IsAbs(p):
			return fmt.Errorf("backup %s: path %s is not absolute", m.ID, name)
		case filepath.Clean(p) != p:
			return fmt.Errorf("backup %s: path %s is not clean (no dot segments or double separators)", m.ID, name)
		}
		c, err := canonical(p)
		if err != nil {
			return fmt.Errorf("backup %s: %s: %w", m.ID, name, err)
		}
		if !within(c, roots) {
			return fmt.Errorf("backup %s: %s is outside the configured profile paths (checked with symlinks resolved)", m.ID, name)
		}
	}
	return nil
}

// canonicalOf is a variable so tests can make the file system answer the way
// Windows does for a dangling link (access denied instead of not found).
var canonicalOf = fsutil.Canonical

// maxLinkHops is how many links danglingLink follows (what filepath.EvalSymlinks
// allows), so a chain the system itself resolves is not given up on early.
const maxLinkHops = 255

// danglingLink reports whether p passes through a link, or chain of links,
// that leads to nothing: following them one at a time ends at a name that does
// not exist. Windows reports such a path as access denied, not as missing, but
// it is missing all the same. A path that exists, or whose links end at
// something that exists, is not dangling, so a genuine denial stays an error.
func danglingLink(p string) bool {
	for hops := 0; hops < maxLinkHops; hops++ {
		next, ok := replaceFirstLink(p)
		if !ok {
			_, err := os.Lstat(p)
			return errors.Is(err, fs.ErrNotExist)
		}
		p = next
	}
	return false
}

// canonical resolves the symlinks of p's parent directory (as far as it
// exists) and appends p's own name, so a link as the last component is judged
// as the link, not as its target.
func canonical(p string) (string, error) {
	p = filepath.Clean(p)
	dir, rest := filepath.Dir(p), []string{}
	for {
		r, err := canonicalOf(dir)
		if err == nil {
			for i := len(rest) - 1; i >= 0; i-- {
				r = filepath.Join(r, rest[i])
			}
			return filepath.Join(r, filepath.Base(p)), nil
		}
		parent := filepath.Dir(dir)
		if !(errors.Is(err, fs.ErrNotExist) || danglingLink(dir)) || parent == dir {
			return "", err
		}
		rest, dir = append(rest, filepath.Base(dir)), parent
	}
}

// Restore puts back exactly the files in the manifest after verifying all
// hashes and that every path lies within the allowed paths: root, the profile
// root, and others. Files that did not exist at backup time are removed. With
// pruneNew, files under backed-up directories that are not in the manifest are
// removed too: only right after a failed run, never for a later manual restore.
//
// A restore never creates a link that it or a later restore would follow when
// it resolves the allowed paths. Only root is followed when it is a link, and a
// manifest with a link entry there is refused. A link entry with an allowed
// path below it is left alone unless it is already on disk as recorded, and the
// result says so; what lies at or below it is not touched.
func Restore(state, profile, id, root string, others []string, pruneNew bool) (RestoreResult, error) {
	var res RestoreResult
	m, err := Load(state, profile, id)
	if err != nil {
		return res, err
	}
	// The allowed roots are resolved once, here, before the first write, and
	// every path is judged against them: resolving them again later would admit
	// whatever a link created by this very restore points at.
	roots, err := allowedRoots(root, others)
	if err != nil {
		return res, err
	}
	if err := m.checkNoRootLink(roots[0]); err != nil {
		return res, err
	}
	if err := m.checkAgainst(roots); err != nil {
		return res, err
	}
	if err := m.Verify(state); err != nil {
		return res, err
	}
	// Everything was validated above, before the first write. From here on a
	// failure on one file (on Windows: held open by another process) must not
	// leave the others unrestored and new files unpruned, so errors are
	// collected and returned together.
	inc := &IncompleteError{Backup: m.ID, Dir: backupDir(state, profile, id)}
	fail := func(list *[]string, path, what string, err error) {
		*list = append(*list, path)
		inc.Reasons = append(inc.Reasons, fmt.Sprintf("%s: %s%s", path, what, reasonOf(err)))
	}
	w := &walls{root: root, others: others, roots: roots}
	for _, e := range m.Entries {
		// Decided before the first write, so nothing below a refused link is written.
		if isLinkKind(e.Kind) && !linkAsRecorded(e) && w.onTheWay(e.Path) {
			w.barred = append(w.barred, linkRef{filepath.Clean(e.Path), e.Link})
		}
	}
	var blocked []string // links that became non-empty directories or were refused: never pruned either
	for _, l := range w.barred {
		blocked = append(blocked, l.path)
	}
	for _, e := range m.Entries {
		if e.Kind == kindSpecial {
			continue // never read, never touched
		}
		if e.Kind != kindAbsent {
			inc.Total++
		}
		if err := w.guardPath(e.Path); err != nil {
			if e.Kind == kindAbsent {
				fail(&inc.NotRemoved, e.Path, "not removed: ", err)
			} else {
				fail(&inc.NotRestored, e.Path, "not restored: ", err)
			}
			continue
		}
		// Putting a link back, or a file where a link now stands, removes what
		// is there, which never happens in a kept directory.
		if m.kept(e.Path) && (isLinkKind(e.Kind) || fsutil.LinkKind(e.Path) != "") {
			fail(&inc.NotRestored, e.Path, "not restored: ", errLinkInKept)
			continue
		}
		if l := m.LinkOnTheWay(e.Path); l != "" {
			list, what := &inc.NotRestored, "not restored: "
			if e.Kind == kindAbsent {
				list, what = &inc.NotRemoved, "not removed: "
			}
			fail(list, e.Path, what, fmt.Errorf("%s is a link that was not there when the backup was taken, and nothing is written or removed through it; remove the link and restore again", l))
			continue
		}
		out, err := restoreEntry(state, m, e)
		switch {
		case err != nil && e.Kind == kindAbsent:
			fail(&inc.NotRemoved, e.Path, "not removed: ", err)
			continue
		case err != nil:
			fail(&inc.NotRestored, e.Path, "not restored: ", err)
			continue
		}
		switch {
		case out.note != "":
			res.Notes = append(res.Notes, out.note)
			blocked = append(blocked, e.Path)
		case out.kept:
			res.LinksKept++
		case out.created != "" && w.onTheWay(e.Path):
			// Created, and only now seen to be on the way to an allowed path (a
			// name the file system takes for another one, say, with nothing there
			// before to compare): taken away again, only the link itself.
			l := linkRef{filepath.Clean(e.Path), e.Link}
			w.barred, blocked = append(w.barred, l), append(blocked, l.path)
			if err := removeCreatedLink(e.Path); err != nil {
				err = fmt.Errorf("it was created, an allowed path lies below it, and it could not be removed again (%s): remove the link by hand", reasonOf(err))
				fail(&inc.NotRestored, e.Path, "not restored: ", err)
			} else {
				fail(&inc.NotRestored, e.Path, "not restored: ", w.guardPath(e.Path))
			}
		case out.created != "":
			w.created = append(w.created, linkRef{filepath.Clean(e.Path), e.Link})
			res.Restored++
			res.Notes = append(res.Notes, fmt.Sprintf("created %s %s -> %s (the target comes from the backup and its location is not checked: it may point outside the profile, for example into a dotfiles repository)", out.created, e.Path, e.Link))
		case e.Kind == kindAbsent:
			res.Removed++
		default:
			res.Restored++
		}
	}
	if pruneNew {
		known := map[string]bool{}
		for _, p := range entryPaths(m) {
			known[p] = true
		}
		inBlocked := func(p string) bool {
			for _, b := range blocked {
				if sameOrBelow(p, b) {
					return true
				}
			}
			return false
		}
		keep := func(p string) bool { return known[p] }
		for _, d := range m.Dirs {
			if slices.Contains(m.KeepDirs, d) {
				continue
			}
			if err := w.guardPath(d); err != nil {
				fail(&inc.NotWalked, d, "not pruned: ", err)
				continue
			}
			r := pruneDir(d, keep, inBlocked)
			if r.pruned > 0 && slices.Contains(m.AbsentDirs, d) && !inBlocked(d) {
				// Only an empty directory goes, so whatever could not be pruned keeps it.
				if st, err := os.Lstat(d); err == nil && st.IsDir() {
					_ = os.Remove(d)
				}
			}
			res.Pruned += r.pruned
			for _, f := range r.notRemoved {
				fail(&inc.NotRemoved, f.path, "not removed: ", f.err)
			}
			for _, f := range r.notWalked {
				fail(&inc.NotWalked, f.path, "could not be walked: ", f.err)
			}
		}
	}
	res.Notes = append(res.Notes, m.newInKept()...)
	res.OwnNotes = res.Notes[:len(res.Notes):len(res.Notes)]
	res.Notes = append(res.Notes, m.DescribeLinks(state, true)...)
	if len(inc.Reasons) > 0 {
		return res, inc
	}
	return res, nil
}

func entryPaths(m *Manifest) []string {
	out := make([]string, len(m.Entries))
	for i, e := range m.Entries {
		out[i] = e.Path
	}
	return out
}

type restoreOutcome struct {
	kept    bool   // a link already had the right target and was left alone
	created string // a link was created: its kind word ("symlink" or "junction")
	note    string // a link could not be put back; what was found instead
}

func restoreEntry(state string, m *Manifest, e Entry) (restoreOutcome, error) {
	if e.Kind == kindAbsent {
		err := os.Remove(e.Path)
		if errors.Is(err, fs.ErrNotExist) {
			return restoreOutcome{}, nil
		}
		return restoreOutcome{}, err
	}
	if err := fsutil.MkdirAllPrivate(filepath.Dir(e.Path)); err != nil {
		return restoreOutcome{}, err
	}
	if isLinkKind(e.Kind) {
		return restoreLink(e)
	}
	if fsutil.LinkKind(e.Path) != "" {
		// The original was a regular file; a link took its place.
		if err := os.Remove(e.Path); err != nil {
			return restoreOutcome{}, err
		}
	}
	data, _, err := m.Blob(state, e.Path)
	if err != nil {
		return restoreOutcome{}, err
	}
	mode := fs.FileMode(e.Mode).Perm() // never setuid, setgid or sticky from a manifest
	if err := restoreWrite(e.Path, data, mode); err != nil {
		return restoreOutcome{}, err
	}
	return restoreOutcome{}, os.Chmod(e.Path, mode)
}

// restoreLink puts a link back without touching what it points at: a link
// that still has the same target is left alone, a regular file or an empty
// directory in its place is replaced, and a non-empty directory is never
// deleted (it is reported instead). Removing a link removes only the link: a
// junction is removed as a directory entry, never entered.
func restoreLink(e Entry) (restoreOutcome, error) {
	word := linkWord(e.Kind)
	if e.Kind == kindJunction {
		if runtime.GOOS != "windows" {
			return restoreOutcome{}, fmt.Errorf("%s is a junction in the backup and cannot be recreated on %s", e.Path, runtime.GOOS)
		}
		if st, err := os.Stat(e.Link); err != nil || !st.IsDir() {
			return restoreOutcome{note: fmt.Sprintf("%s was a junction (-> %s) and is not put back: that directory no longer exists", e.Path, e.Link)}, nil
		}
	}
	st, err := os.Lstat(e.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return restoreOutcome{}, err
	case fsutil.LinkKind(e.Path) != "":
		if linkAsRecorded(e) {
			return restoreOutcome{kept: true}, nil
		}
		if err := os.Remove(e.Path); err != nil {
			return restoreOutcome{}, err
		}
	case st.IsDir():
		// os.Remove only removes an empty directory. "Not empty" is the one
		// failure that is a note (fs.ErrExist is what both Unix and Windows say
		// for it); any other failure is an error of this entry.
		if err := restoreRemoveDir(e.Path); err != nil {
			if !errors.Is(err, fs.ErrExist) {
				return restoreOutcome{}, err
			}
			return restoreOutcome{note: fmt.Sprintf("%s was a %s (-> %s) and is now a non-empty directory: not deleted and not replaced, its contents are untouched; move it away and restore again to get the link back", e.Path, word, e.Link)}, nil
		}
	default:
		if err := os.Remove(e.Path); err != nil {
			return restoreOutcome{}, err
		}
	}
	out := restoreOutcome{created: word}
	if e.Kind == kindJunction {
		return out, link.Dir(e.Link, e.Path)
	}
	return out, os.Symlink(e.Link, e.Path)
}

// linkAsRecorded reports whether e.Path is already a link of e's kind that
// leads where the entry says.
func linkAsRecorded(e Entry) bool {
	word := linkWord(e.Kind)
	if fsutil.LinkKind(e.Path) != word {
		return false
	}
	cur, err := os.Readlink(e.Path)
	return err == nil && (cur == e.Link || (word == kindJunction && fsutil.EqualPath(cur, e.Link)))
}

// isLinkKind reports whether an entry kind is a link whose content is copied.
func isLinkKind(kind string) bool { return kind == kindSymlink || kind == kindJunction }

// linkWord is the word used for a link of this entry kind in reports.
func linkWord(kind string) string {
	if kind == kindJunction {
		return kindJunction
	}
	return kindSymlink
}

// Changed lists the paths under the backup's targets whose current state
// differs from the manifest (modified, added or created), sorted.
func Changed(m *Manifest) ([]string, error) {
	set := map[string]bool{}
	known := map[string]Entry{}
	for _, e := range m.Entries {
		known[e.Path] = e
		cur, err := snapshot(e.Path)
		switch {
		case err != nil && m.kept(e.Path):
			set[e.Path] = true
			continue
		case err != nil:
			return nil, err
		}
		if cur.Kind != e.Kind || cur.SHA256 != e.SHA256 || cur.Link != e.Link {
			set[e.Path] = true
		}
	}
	for _, d := range m.Dirs {
		add := func(p string) error {
			if _, ok := known[p]; !ok {
				set[p] = true
			}
			return nil
		}
		if slices.Contains(m.KeepDirs, d) {
			for _, p := range readableFiles(d) {
				_ = add(p)
			}
			continue
		}
		if err := walkFiles(d, add); err != nil {
			return nil, err
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}

// Remove deletes one backup (manifest and blobs).
func Remove(state, profile, id string) error {
	if !safeName.MatchString(profile) || !safeName.MatchString(id) {
		return fmt.Errorf("invalid profile or backup id %q/%q", profile, id)
	}
	return os.RemoveAll(backupDir(state, profile, id))
}

// maxNamedNew is how many new files of a kept directory a restore names.
const maxNamedNew = 10

var errLinkInKept = errors.New("a link is involved and nothing is removed from this directory; see to it by hand")

// kept reports whether p is, or lies in, a directory nothing is removed from.
func (m *Manifest) kept(p string) bool {
	return slices.ContainsFunc(m.KeepDirs, func(d string) bool { return sameOrBelow(p, d) })
}

// readableFiles lists what is not a directory below root, passing over what
// cannot be read.
func readableFiles(root string) (files []string) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	return files
}

// newInKept names the files a restore leaves in the kept directories because
// the backup does not hold them.
func (m *Manifest) newInKept() (notes []string) {
	known := map[string]bool{}
	for _, p := range entryPaths(m) {
		known[p] = true
	}
	for _, d := range m.KeepDirs {
		files := slices.DeleteFunc(readableFiles(d), func(p string) bool { return known[p] })
		if len(files) == 0 {
			continue
		}
		list := strings.Join(files[:min(len(files), maxNamedNew)], ", ")
		if more := len(files) - maxNamedNew; more > 0 {
			list += fmt.Sprintf(" and %d more", more)
		}
		notes = append(notes, fmt.Sprintf("left in place, not in this backup: %s", list))
	}
	return notes
}

// LinkOnTheWay returns the first folder, from a backed-up directory down to the
// one holding p, that is now a link or junction the backup did not record there:
// p would be reached through it. It is "" when there is none.
func (m *Manifest) LinkOnTheWay(p string) string {
	for _, d := range m.Dirs {
		rel, err := filepath.Rel(d, p)
		if err != nil || rel == "." || !filepath.IsLocal(rel) {
			continue
		}
		at := d
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			recorded := func(e Entry) bool { return e.Path == at && isLinkKind(e.Kind) && linkAsRecorded(e) }
			if fsutil.LinkKind(at) != "" && !slices.ContainsFunc(m.Entries, recorded) {
				return at
			}
			at = filepath.Join(at, part)
		}
	}
	return ""
}
