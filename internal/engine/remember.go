package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/fsutil"
)

// A new top-level entry of a profile root is remembered in the state directory
// only when gentle-ai's own output lists a file below it, and is then part of
// the profile's backup and restore from the next sync on. A guard is applied to
// all it holds at every sync: what may be live or secret data is left out.
// Rollback and restore never delete anything in a remembered entry.

// Limits on an entry taken into the backups: every sync copies it again.
var (
	maxRememberedFiles = 500
	maxRememberedBytes = int64(10 << 20)
)

var databaseName = regexp.MustCompile(`(\.(db|db3|sqlite|sqlite3|mdb|ldb)([-.](wal|shm|journal))?|[.-](wal|shm|journal))$`)

// credentialWords mark a name when one of its words (split at . - _ and
// spaces) is one of them.
var credentialWords = []string{"credential", "credentials", "secret", "secrets", "token", "tokens", "auth", "oauth", "password", "passwords", "passwd", "apikey", "cookie", "cookies", "key", "keys"}

var credentialExtensions = []string{".env", ".pem", ".key", ".p12", ".pfx", ".keystore", ".jks", ".netrc", ".npmrc"}

// privateKeys begin the names SSH gives private keys; any other "id_" name
// without an extension is taken for one too.
var privateKeys = []string{"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "id_xmss"}

// sensitiveName says what a file or folder name stands for when it must not be
// copied or put back; "" for any other.
func sensitiveName(name string) string {
	lower := strings.ToLower(name)
	words := strings.FieldsFunc(lower, func(r rune) bool { return strings.ContainsRune(".-_ ", r) })
	switch {
	case lower == ".git":
		return "is a git repository"
	case databaseName.MatchString(lower):
		return "looks like a database"
	case slices.Contains(credentialExtensions, filepath.Ext(lower)), strings.HasPrefix(lower, ".env."),
		strings.HasPrefix(lower, "id_") && filepath.Ext(lower) == "",
		slices.ContainsFunc(privateKeys, func(k string) bool { return strings.HasPrefix(lower, k) }),
		slices.ContainsFunc(words, func(w string) bool { return slices.Contains(credentialWords, w) }):
		return "looks like credentials"
	}
	return ""
}

func plainName(name string) bool {
	return name != "" && name != "." && name != ".." && filepath.Base(name) == name
}

// notRememberable says why the top-level entry name must not be taken into the
// backups by its name alone; "" when nothing speaks against it.
func notRememberable(name string, runtime []string) string {
	switch {
	case !plainName(name):
		return "it is not a name in the profile root"
	case slices.ContainsFunc(runtime, func(r string) bool { return strings.EqualFold(r, name) }):
		return "the agent keeps its own state there"
	}
	if why := sensitiveName(name); why != "" {
		return "it " + why
	}
	return ""
}

var errDisqualified = errors.New("refused")

// notRememberableContent says why what is at path, with everything in it, must
// not be taken into the backups; "" when nothing speaks against it.
func notRememberableContent(path string) string {
	st, err := os.Lstat(path)
	switch {
	case err != nil:
		return "it could not be inspected"
	case fsutil.IsReparsePoint(st):
		return "it is a link"
	}
	files, size, why := 0, int64(0), ""
	refuse := func(format string, a ...any) error {
		why = fmt.Sprintf(format, a...)
		return errDisqualified
	}
	err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		rel, relErr := filepath.Rel(filepath.Dir(path), p)
		if relErr != nil {
			rel = p
		}
		if err != nil {
			return refuse("%s could not be read", rel)
		}
		if what := sensitiveName(d.Name()); what != "" && p != path {
			return refuse("%s %s", rel, what)
		}
		info, err := d.Info()
		switch {
		case err != nil:
			return refuse("%s could not be read", rel)
		case fsutil.IsReparsePoint(info):
			return refuse("%s is a link", rel)
		case d.IsDir():
			return nil
		case !info.Mode().IsRegular():
			return refuse("%s is a special file", rel)
		}
		if files, size = files+1, size+info.Size(); files > maxRememberedFiles || size > maxRememberedBytes {
			return refuse("it is larger than %d files or %d MiB", maxRememberedFiles, maxRememberedBytes>>20)
		}
		switch database, err := sqliteFile(p); {
		case err != nil:
			return refuse("%s could not be read", rel)
		case database:
			return refuse("%s looks like a database", rel)
		}
		return nil
	})
	if err != nil && why == "" {
		return "it could not be read completely"
	}
	return why
}

// sqliteFile reports whether the file is a SQLite database whatever its name,
// and fails when it cannot be read.
func sqliteFile(path string) (bool, error) {
	const magic = "SQLite format 3\x00"
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	head := make([]byte, len(magic))
	n, err := io.ReadFull(f, head)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil
	}
	return string(head[:n]) == magic, err
}

func rememberedPath(env Env, profile string) string {
	return filepath.Join(env.StateDir, pieceRemembered, profile, "entries.json")
}

// declinedPath lists the new entries the user did not want backed up.
func declinedPath(env Env, profile string) string {
	return filepath.Join(env.StateDir, pieceRemembered, profile, "declined.json")
}

// readNames reads a list of top-level names; a missing or unreadable record
// holds none. The record is data on disk, so only plain names are taken.
func readNames(path string) []string {
	var out []string
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return slices.DeleteFunc(out, func(n string) bool { return !plainName(n) })
}

// rememberedNames reads the recorded names.
func rememberedNames(env Env, profile string) []string {
	return readNames(rememberedPath(env, profile))
}

// leftOut is a recorded entry that does not qualify for this backup.
type leftOut struct{ name, why string }

// rememberedTargets judges the recorded entries as they are now. All targets
// are walked: walking a file yields the file.
func rememberedTargets(env Env, profile, root string, runtime []string) (in []backup.Target, out []leftOut) {
	for _, name := range rememberedNames(env, profile) {
		path := filepath.Join(root, name)
		why := notRememberable(name, runtime)
		if why == "" {
			if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
				continue
			}
			why = notRememberableContent(path)
		}
		if why != "" {
			out = append(out, leftOut{name, why})
			continue
		}
		in = append(in, backup.Target{Path: path, Dir: true, Keep: true})
	}
	return in, out
}

// unmanaged names the entries to judge after a successful run: those the run
// created, and any other that nothing covers and gentle-ai listed.
func unmanaged(pa paths, created []string, listed map[string]bool) []string {
	var out []string
	for _, name := range newTopLevel(nil, listTop(pa.root), pa) {
		if listed[name] || slices.Contains(created, name) {
			out = append(out, name)
		}
	}
	return out
}

// remember records those of the entries that gentle-ai listed and says for
// each what will happen to it.
func (s *syncer) remember(pa paths, names []string, listed map[string]bool) (notices []agents.Notice) {
	note := func(kind, subject, format string, a ...any) {
		notices = append(notices, agents.Notice{Kind: kind, Subject: subject, Text: fmt.Sprintf(format, a...)})
	}
	list := rememberedNames(s.env, pa.p.Name)
	declined := readDeclined(s.env, pa.p.Name)
	added := false
	for _, name := range names {
		if _, refused := declined[name]; refused || slices.Contains(list, name) {
			continue
		}
		why := notRememberable(name, pa.p.Driver.RuntimeEntries())
		if why == "" && !listed[name] {
			why = "gentle-ai did not list it among the files it changed"
		}
		if why == "" {
			why = notRememberableContent(filepath.Join(pa.root, name))
		}
		if why != "" {
			note(agents.NoticeNotBackedUp, name, "top-level entry %s is not added to the backups: %s", name, why)
			continue
		}
		list = append(list, name)
		added = true
		note(agents.NoticeNewEntry, name, "top-level entry %s: part of this profile's backup and restore from the next sync", name)
	}
	if !added {
		return notices
	}
	path := rememberedPath(s.env, pa.p.Name)
	data, err := json.MarshalIndent(list, "", "  ")
	if err == nil {
		err = fsutil.MkdirAllPrivate(filepath.Dir(path))
	}
	if err == nil {
		err = fsutil.WriteFileAtomic(path, data, 0o600)
	}
	if err != nil {
		note(agents.NoticeWarning, path, "warning: the new entries could not be remembered (%s); they stay outside the backups", failureReason(err))
	}
	return notices
}
