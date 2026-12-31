package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/diegoazh/kunshi/internal/fsutil"
)

// Link statuses in a LinkRecord.
const (
	StatusCopied      = "copied"      // the linked content was copied completely
	StatusPartial     = "partial"     // some of it could not be copied (see Skipped)
	StatusUnavailable = "unavailable" // broken, looping or unreadable link: nothing was copied
	kindSpecial       = "special"     // socket, FIFO, device: listed, never read
)

// Limits on the linked content copied for one link, so a link to a huge tree
// (a home directory) cannot fill the disk. Variables so tests can lower them.
var (
	maxLinkedFiles = 20000
	maxLinkedBytes = int64(256 << 20)
)

// NestedLink is a symlink found inside linked content. It is recorded, never
// followed or copied, which is what ends cycles.
type NestedLink struct {
	Path   string `json:"path"` // slash path relative to the copy's directory
	Target string `json:"target"`
	Kind   string `json:"kind,omitempty"` // "junction"; empty means symlink (older manifests)
}

// LinkRecord describes one symlink (or, on Windows, junction) among the managed paths. The link itself
// is an ordinary manifest entry (kind "symlink"); the record adds what the
// link pointed at, copied for MANUAL recovery only: the linked content may be
// shared with another profile or a dotfiles repository and gentle-ai, a
// separate program, may write through the link, so it is never restored
// automatically.
type LinkRecord struct {
	Kind     string       `json:"kind,omitempty"` // "junction"; empty means symlink (older manifests)
	Path     string       `json:"path"`
	Target   string       `json:"target"`             // the link's own text
	Resolved string       `json:"resolved,omitempty"` // where it led when the backup was taken
	Status   string       `json:"status"`
	Reason   string       `json:"reason,omitempty"` // why nothing was copied
	Copy     string       `json:"copy,omitempty"`   // directory under <backup>/linked
	Digest   string       `json:"digest,omitempty"` // of the linked content, to detect later writes
	Nested   []NestedLink `json:"nested,omitempty"`
	Special  []string     `json:"special,omitempty"` // listed, never read
	Skipped  []string     `json:"skipped,omitempty"` // "path: reason" for what was not copied
}

// linkedItem is one thing found in linked content.
type linkedItem struct {
	rel    string // slash path starting with the linked root's base name
	abs    string
	kind   string // "dir", "file", "link", "special", "error" (not readable, see err) or "statedir"
	target string // for kind "link"
	word   string // for kind "link": "symlink" or "junction"
	over   bool   // beyond the limits: listed, not read
	size   int64
	err    error // for kind "error"
}

// Why an item of linked content is listed instead of copied.
const (
	reasonOverLimit = "over the size or file-count limit for linked content"
	reasonStateDir  = "this tool's state directory is never copied"
)

// stateInfo identifies this tool's state directory by what it is, not by how
// its path is spelled (a case-insensitive volume has several spellings); nil
// when there is none.
func stateInfo(state string) os.FileInfo {
	if state == "" {
		return nil
	}
	fi, err := os.Stat(state)
	if err != nil || !fi.IsDir() {
		return nil
	}
	return fi
}

// walkLinked visits the content below resolved without following any link.
// Digest and copy use the same walk, so both see the same limits. Something it
// cannot read is a visited item of kind "error", never the end of the walk, and
// the state directory of this tool is a visited item of kind "statedir" that
// is not entered: a link to one of its ancestors would otherwise make the copy
// walk into its own output.
func walkLinked(resolved, state string, visit func(linkedItem) error) error {
	base := filepath.Base(resolved)
	skipState := stateInfo(state)
	files, bytes := 0, int64(0)
	return filepath.WalkDir(resolved, func(p string, d fs.DirEntry, err error) error {
		rel := base
		if r, _ := filepath.Rel(resolved, p); r != "." {
			rel = base + "/" + filepath.ToSlash(r)
		}
		it := linkedItem{rel: rel, abs: p}
		unreadable := func(err error) error {
			it.kind, it.err = "error", err
			if verr := visit(it); verr != nil {
				return verr
			}
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if err != nil {
			return unreadable(err)
		}
		switch t := d.Type(); {
		case t&(fs.ModeSymlink|fs.ModeIrregular) != 0 && fsutil.LinkKind(p) != "":
			// A nested junction is recorded like a nested symlink and never
			// entered; an irregular entry that is not a link stays "special".
			it.kind, it.word = "link", fsutil.LinkKind(p)
			if it.target, err = os.Readlink(p); err != nil {
				return unreadable(err)
			}
		case d.IsDir():
			if fi, ierr := d.Info(); skipState != nil && ierr == nil && os.SameFile(fi, skipState) {
				it.kind = "statedir"
				if verr := visit(it); verr != nil {
					return verr
				}
				return fs.SkipDir
			}
			it.kind = "dir"
		case t.IsRegular():
			it.kind = "file"
			info, err := d.Info()
			if err != nil {
				return unreadable(err)
			}
			it.size = info.Size()
			files++
			bytes += it.size
			it.over = files > maxLinkedFiles || bytes > maxLinkedBytes
		default:
			it.kind = "special"
		}
		return visit(it)
	})
}

// linkedWalk is the outcome of the one walk that both the copy and the later
// digest make: the digest, and what the walk listed instead of reading.
type linkedWalk struct {
	sum     hash.Hash
	nested  []NestedLink
	special []string
	skipped []string // "path: reason" for what was not read
	stopped error    // why the whole walk ended early, if it did
}

// skip lists an item that was not read. The reason is not part of the digest.
func (w *linkedWalk) skip(rel, why string) {
	w.skipped = append(w.skipped, rel+": "+why)
	fmt.Fprintf(w.sum, "E %s\n", rel)
}

func (w *linkedWalk) digest() string { return hex.EncodeToString(w.sum.Sum(nil)) }

// runLinkedWalk walks resolved and writes the digest in the one form that the
// backup and the later comparison share. file reads one file and returns its
// SHA-256 or why it was not read (the copy also stores it); dir, when not nil,
// is called for every directory. An item that cannot be read is skipped and
// listed, the rest is still read; only an error of dir ends the walk.
func runLinkedWalk(resolved, state string, file func(linkedItem) (string, error), dir func(linkedItem) error) *linkedWalk {
	w := &linkedWalk{sum: sha256.New()}
	err := walkLinked(resolved, state, func(it linkedItem) error {
		switch it.kind {
		case "dir":
			fmt.Fprintf(w.sum, "D %s\n", it.rel)
			if dir != nil {
				return dir(it)
			}
		case "link":
			fmt.Fprintf(w.sum, "L %s %s\n", it.rel, it.target)
			nl := NestedLink{Path: it.rel, Target: it.target}
			if it.word == kindJunction {
				nl.Kind = kindJunction
			}
			w.nested = append(w.nested, nl)
		case "special":
			fmt.Fprintf(w.sum, "S %s\n", it.rel)
			w.special = append(w.special, it.rel)
		case "error":
			w.skip(it.rel, reasonOf(it.err))
		case "statedir":
			w.skip(it.rel, reasonStateDir)
		default:
			if it.over {
				w.skip(it.rel, reasonOverLimit)
				return nil
			}
			sum, err := file(it)
			if err != nil {
				w.skip(it.rel, reasonOf(err))
				return nil
			}
			fmt.Fprintf(w.sum, "F %s %s\n", it.rel, sum)
		}
		return nil
	})
	if err != nil {
		w.stopped = err
		fmt.Fprint(w.sum, "W\n") // the reason is not part of the digest
	}
	return w
}

// inState reports whether resolved is the state directory or lies in it: the
// path and each of its ancestors are compared with it by identity.
func inState(resolved, state string) bool {
	want := stateInfo(state)
	if want == nil {
		return false
	}
	for p := filepath.Clean(resolved); ; {
		if fi, err := os.Stat(p); err == nil && os.SameFile(fi, want) {
			return true
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
	}
}

// backupLink records the link at path and copies what it leads to into
// <dir>/linked/<n>. Nothing here may fail the backup: whatever cannot be read
// is listed in the record. state is this tool's state directory, which is never
// copied.
func backupLink(state, dir string, n int, path, target, word string) LinkRecord {
	rec := LinkRecord{Path: path, Target: target, Status: StatusUnavailable}
	if word == kindJunction {
		rec.Kind = kindJunction
	}
	resolved, err := fsutil.Canonical(path)
	if err != nil {
		rec.Reason = reasonOf(err)
		return rec
	}
	rec.Resolved = resolved
	st, err := os.Lstat(resolved)
	if err != nil {
		rec.Reason = reasonOf(err)
		return rec
	}
	if st.Mode()&(fs.ModeSocket|fs.ModeNamedPipe|fs.ModeDevice|fs.ModeCharDevice|fs.ModeIrregular) != 0 {
		rec.Reason = "the link leads to a special file, which is never read"
		return rec
	}
	if inState(resolved, state) {
		rec.Reason = "the link leads into this tool's state directory, which is never copied"
		return rec
	}
	rec.Copy = fmt.Sprintf("%04d", n)
	root := filepath.Join(dir, "linked", rec.Copy)
	if err := os.MkdirAll(root, 0o700); err != nil {
		rec.Copy, rec.Reason = "", "could not create the copy: "+reasonOf(err)
		return rec
	}
	w := runLinkedWalk(resolved, state,
		func(it linkedItem) (string, error) {
			return copyPrivate(it.abs, filepath.Join(root, filepath.FromSlash(it.rel)))
		},
		func(it linkedItem) error { return os.MkdirAll(filepath.Join(root, filepath.FromSlash(it.rel)), 0o700) })
	rec.Nested, rec.Special, rec.Skipped = w.nested, w.special, w.skipped
	rec.Status = StatusCopied
	if len(w.skipped) > 0 {
		rec.Status = StatusPartial
	}
	if w.stopped != nil {
		rec.Status, rec.Reason = StatusPartial, "walk stopped: "+reasonOf(w.stopped)
	}
	rec.Digest = w.digest()
	if st.Mode().IsRegular() && rec.Status == StatusPartial && len(rec.Skipped) == 1 {
		// A link to one file that could not be read: nothing was backed up.
		rec.Status, rec.Reason = StatusUnavailable, strings.TrimPrefix(rec.Skipped[0], filepath.Base(resolved)+": ")
		rec.Skipped, rec.Copy = nil, ""
		_ = os.RemoveAll(root)
	}
	return rec
}

// copyPrivate copies src to dst with mode 0600 and returns the SHA-256 of the
// bytes it read.
func copyPrivate(src, dst string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, cerr := io.Copy(io.MultiWriter(out, h), in)
	if err := errors.Join(cerr, out.Close()); err != nil {
		_ = os.Remove(dst)
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// digestLinked is the digest of what the link at path leads to right now, in
// the same form backupLink recorded (one shared writer); "" when it cannot be
// resolved.
func digestLinked(path, state string) string {
	resolved, err := fsutil.Canonical(path)
	if err != nil {
		return ""
	}
	if st, err := os.Lstat(resolved); err != nil || st.Mode()&(fs.ModeSocket|fs.ModeNamedPipe|fs.ModeDevice|fs.ModeCharDevice|fs.ModeIrregular) != 0 || inState(resolved, state) {
		return ""
	}
	return runLinkedWalk(resolved, state, func(it linkedItem) (string, error) { return hashPath(it.abs) }, nil).digest()
}

// hashPath hashes a file.
func hashPath(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func reasonOf(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// LinkedChanged lists the links whose linked content differs from what the
// backup copied (written through the link, files added or removed, target
// gone). It compares content only: a changed link itself is reported by Changed.
// What the backup did not read (over a limit, unreadable) is not compared, so a
// partial record is never called unchanged (see DescribeLinks and LinkedScanSets).
func (m *Manifest) LinkedChanged() []string {
	var out []string
	for _, r := range m.Links {
		if digestLinked(r.Path, m.state) != r.Digest {
			out = append(out, r.Path)
		}
	}
	return out
}

// ScanSet is a set of files the leak scan reads: the regular files of one tree.
// Nothing is followed and nothing is written.
type ScanSet struct {
	Path   string   // the link (or, for a plain tree, its root)
	Target string   // the link's own text; empty for a plain tree
	Copy   string   // directory holding the pre-run copy of linked content; "" when none was made
	Files  []string // regular files, within the limits
	Note   string   // why the set is incomplete; "" when every file is listed
}

// ScanFiles lists the regular files below root (or root itself when it is one)
// without following any link, within the limits that bound the linked-content
// copy. Links, sockets, FIFOs and devices are never listed. A root that is a
// link is not followed. note says why the list is incomplete (a limit, an
// unreadable directory); a missing root has nothing to scan and no note.
func ScanFiles(root string) (files []string, note string) { return scanFiles(root, "") }

func scanFiles(root, state string) (files []string, note string) {
	over, unreadable, inState := 0, 0, false
	first := ""
	_ = walkLinked(root, state, func(it linkedItem) error {
		switch {
		case it.kind == "statedir":
			inState = true
		case it.kind == "error" && !errors.Is(it.err, fs.ErrNotExist):
			if unreadable++; unreadable == 1 {
				first = reasonOf(it.err)
			}
		case it.kind != "file":
		case it.over:
			over++
		default:
			files = append(files, it.abs)
		}
		return nil
	})
	var parts []string
	if over > 0 {
		parts = append(parts, fmt.Sprintf("the limit of %d files or %d MiB was reached and %d file(s) were not scanned", maxLinkedFiles, maxLinkedBytes>>20, over))
	}
	if unreadable > 0 {
		parts = append(parts, fmt.Sprintf("it could not be read completely: %d item(s) were not read (first reason: %s)", unreadable, first))
	}
	if inState {
		parts = append(parts, "this tool's state directory was not scanned")
	}
	return files, strings.Join(parts, "; ")
}

// LinkedScanSets returns, for every link whose linked content differs from
// what the backup copied, the files that content holds now. The leak scan
// reads them: gentle-ai may have written through the link, which is outside
// the managed paths the other scan covers. Content that did not change cannot
// hold this run's temporary path and is not listed, except when only part of it
// was ever compared (a limit, an unreadable item): that part could have
// changed unseen, so every readable file of it is listed, with a note.
func (m *Manifest) LinkedScanSets(state string) []ScanSet {
	var out []ScanSet
	for _, r := range m.Links {
		unchanged := digestLinked(r.Path, m.state) == r.Digest
		if unchanged && r.Status != StatusPartial {
			continue
		}
		set := ScanSet{Path: r.Path, Target: r.Target}
		if r.Copy != "" {
			set.Copy = filepath.Join(backupDir(state, m.Profile, m.ID), "linked", r.Copy)
		}
		if resolved, err := fsutil.Canonical(r.Path); err == nil {
			set.Files, set.Note = scanFiles(resolved, m.state)
		} else {
			set.Note = "the link no longer resolves: " + reasonOf(err)
		}
		if unchanged {
			if set.Note != "" {
				set.Note = "; " + set.Note
			}
			set.Note = "part of this content was never compared with the backup (over a limit or unreadable), so it cannot be called unchanged and all of it that can be read is scanned" + set.Note
		}
		out = append(out, set)
	}
	return out
}

// DescribeLinks returns the report lines for every link of the manifest.
// copiesKept is false when the backup is being removed (nothing changed), so
// no copy location is claimed. The lines never say linked content was
// restored: this tool only ever puts links back.
func (m *Manifest) DescribeLinks(state string, copiesKept bool) []string {
	changed := map[string]bool{}
	for _, p := range m.LinkedChanged() {
		changed[p] = true
	}
	var out []string
	for _, r := range m.Links {
		head := fmt.Sprintf("%s %s -> %s", linkWord(r.Kind), r.Path, r.Target)
		switch {
		case r.Status == StatusUnavailable:
			out = append(out, fmt.Sprintf("%s: the linked content could not be backed up (%s); this tool does not manage it", head, r.Reason))
			continue
		case !copiesKept && r.Status == StatusPartial:
			// Never "unchanged": what was not read was never compared.
			out = append(out, fmt.Sprintf("%s: linked content could only be partly read, so whether it changed is not known; no copy kept", head))
		case !copiesKept:
			out = append(out, fmt.Sprintf("%s: linked content unchanged (nothing to recover, no copy kept)", head))
		default:
			where := filepath.Join(backupDir(state, m.Profile, m.ID), "linked", r.Copy)
			what := "linked content copied"
			if r.Status == StatusPartial {
				what = "linked content could not be fully backed up; the part that could be read is copied"
			}
			out = append(out, fmt.Sprintf("%s: %s to %s for manual recovery; it is never restored automatically (it may be shared with another profile or a dotfiles repository)", head, what, where))
			if r.Status == StatusPartial && r.Reason != "" {
				out = append(out, "  not read completely: "+r.Reason)
			}
			if changed[r.Path] {
				out = append(out, fmt.Sprintf("  the linked content of %s CHANGED during this run (gentle-ai may write through the link); rollback and restore leave it as it is", r.Path))
			}
		}
		for _, n := range r.Nested {
			out = append(out, fmt.Sprintf("  nested %s %s -> %s (recorded, not followed)", linkWord(n.Kind), n.Path, n.Target))
		}
		for _, s := range r.Special {
			out = append(out, fmt.Sprintf("  special file %s listed, never read", s))
		}
		for _, s := range r.Skipped {
			out = append(out, fmt.Sprintf("  could not be backed up: %s", s))
		}
	}
	for _, e := range m.Entries {
		if e.Kind == kindSpecial {
			out = append(out, fmt.Sprintf("special file %s is not backed up (sockets, FIFOs and devices are listed, never read)", e.Path))
		}
	}
	return out
}

// validateLinks checks the link records of a manifest against its entries.
// A record makes the tool read and hash whatever its path leads to, so it is
// accepted only when it describes a link entry of the same path, kind and
// target, once each. Manifests written before link records existed have none
// and stay valid; once a manifest has records, every link entry needs one.
func (m *Manifest) validateLinks() error {
	for _, l := range m.Links {
		if err := validLink(l); err != nil {
			return err
		}
	}
	if len(m.Links) == 0 {
		return nil
	}
	entries := map[string]Entry{}
	for _, e := range m.Entries {
		if isLinkKind(e.Kind) {
			entries[e.Path] = e
		}
	}
	seen := map[string]bool{}
	for _, l := range m.Links {
		e, ok := entries[l.Path]
		if !ok || seen[l.Path] || e.Kind != linkWord(l.Kind) || e.Link != l.Target {
			return fmt.Errorf("invalid manifest: link record for %s does not match exactly one link entry of the same kind and target", filepath.Base(l.Path))
		}
		seen[l.Path] = true
	}
	for p := range entries {
		if !seen[p] {
			return fmt.Errorf("invalid manifest: link entry %s has no link record while others do", filepath.Base(p))
		}
	}
	return nil
}

// validLink checks a record read from a manifest.
func validLink(r LinkRecord) error {
	switch {
	case !filepath.IsAbs(r.Path):
		return fmt.Errorf("invalid manifest: link record path %s is not absolute", filepath.Base(r.Path))
	case filepath.Clean(r.Path) != r.Path:
		return fmt.Errorf("invalid manifest: link record path %s is not clean (no dot segments or double separators)", filepath.Base(r.Path))
	}
	if r.Copy != "" && !blobName.MatchString(r.Copy) {
		return fmt.Errorf("invalid manifest: bad linked copy name for %s", filepath.Base(r.Path))
	}
	if r.Kind != "" && r.Kind != kindSymlink && r.Kind != kindJunction {
		return fmt.Errorf("invalid manifest: bad link kind")
	}
	for _, n := range r.Nested {
		if n.Kind != "" && n.Kind != kindSymlink && n.Kind != kindJunction {
			return fmt.Errorf("invalid manifest: bad nested link kind")
		}
	}
	if strings.ContainsAny(r.Status, "/\\") {
		return fmt.Errorf("invalid manifest: bad link status")
	}
	return nil
}

// SummarizeLinks is DescribeLinks in one line: how many linked paths there are,
// the folder their content was copied to and the ones that need a look.
// attention reports that one changed or was not fully copied. It returns ""
// when there is no link and no special file.
func (m *Manifest) SummarizeLinks(state string, copiesKept bool) (line string, attention bool) {
	var special, notFull []string
	for _, e := range m.Entries {
		if e.Kind == kindSpecial {
			special = append(special, e.Path)
		}
	}
	for _, r := range m.Links {
		if r.Status != StatusCopied || len(r.Skipped) > 0 {
			notFull = append(notFull, r.Path)
		}
	}
	var parts []string
	if n := len(m.Links); n > 0 {
		what := "linked content unchanged, no copy kept"
		switch {
		case copiesKept:
			what = "copies in " + filepath.Join(backupDir(state, m.Profile, m.ID), "linked") + "; linked content is never restored automatically"
		case len(notFull) > 0:
			what = "no copy kept"
		}
		parts = append(parts, fmt.Sprintf("%d symlinked path(s): %s", n, what))
		if changed := m.LinkedChanged(); copiesKept && len(changed) > 0 {
			parts, attention = append(parts, "CHANGED during this run, and rollback and restore leave it as it is: "+strings.Join(changed, ", ")), true
		}
	}
	if len(notFull) > 0 {
		what := "could not be fully backed up: "
		if !copiesKept {
			what = "could only be partly read, so whether it changed is not known: "
		}
		parts, attention = append(parts, what+strings.Join(notFull, ", ")), true
	}
	if len(special) > 0 {
		parts = append(parts, "special files, never read or backed up: "+strings.Join(special, ", "))
	}
	return strings.Join(parts, "; "), attention
}
