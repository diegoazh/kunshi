package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/fsutil"
)

// A new entry the user refused is asked about again when a gentle-ai run
// changes it. What it held is recorded as a hash. Files that change by
// themselves, databases and credentials are left out of the hash, and are
// never opened.

// refusal is one refused entry.
type refusal struct {
	// Hash is what the entry held when it was last refused.
	Hash string `json:"hash"`
	// Changed is set when a run of gentle-ai changed it since.
	Changed bool `json:"changed,omitempty"`
}

// temporaryHome is the temporary HOME of an extra profile's run, which
// gentle-ai may spell into its files and which differs every time.
var temporaryHome = regexp.MustCompile(`[^\s"'=]*` + tempPrefix + `[0-9]+[/\\]+home`)

var volatileExtensions = []string{".log", ".tmp", ".temp", ".cache", ".lock", ".pid"}

var volatileWords = []string{"log", "logs", "cache", "caches", "tmp", "temp"}

// volatileName reports a file or folder whose changes say nothing, or that
// must not be read.
func volatileName(name string) bool {
	lower := strings.ToLower(name)
	words := strings.FieldsFunc(lower, func(r rune) bool { return strings.ContainsRune(".-_ ", r) })
	return sensitiveName(name) != "" || slices.Contains(volatileExtensions, filepath.Ext(lower)) ||
		slices.ContainsFunc(words, func(w string) bool { return slices.Contains(volatileWords, w) })
}

// fileHash is the hash of one regular file; "" for a database, a link, a
// special file or one that cannot be read. A large file counts by its size.
func fileHash(path string) string {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || fsutil.IsReparsePoint(st) {
		return ""
	}
	if database, err := sqliteFile(path); database || err != nil {
		return ""
	}
	if st.Size() > maxRememberedBytes {
		return fmt.Sprintf("size %d", st.Size())
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(temporaryHome.ReplaceAll(data, []byte("HOME")))
	return hex.EncodeToString(sum[:])
}

// fingerprint says what the entry at path holds; "" when nothing there counts.
// A folder counts at most maxRememberedFiles files, in name order.
func fingerprint(path string) string {
	st, err := os.Lstat(path)
	if err != nil || volatileName(filepath.Base(path)) {
		return ""
	}
	if !st.IsDir() {
		return fileHash(path)
	}
	h, files := sha256.New(), 0
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil || p == path:
		case volatileName(d.Name()):
			if d.IsDir() {
				return fs.SkipDir
			}
		case !d.IsDir():
			if one := fileHash(p); one != "" {
				rel, _ := filepath.Rel(path, p)
				fmt.Fprintf(h, "%s\x00%s\n", filepath.ToSlash(rel), one)
				if files++; files >= maxRememberedFiles {
					return fs.SkipAll
				}
			}
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))
}

// readDeclined lists the new entries the user did not want backed up. The
// record is data on disk, so only plain names are taken.
func readDeclined(env Env, profile string) map[string]refusal {
	out := map[string]refusal{}
	if data, err := os.ReadFile(declinedPath(env, profile)); err == nil {
		_ = json.Unmarshal(data, &out)
	}
	for name := range out {
		if !plainName(name) {
			delete(out, name)
		}
	}
	return out
}

func writeDeclined(env Env, profile string, list map[string]refusal) error {
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	path := declinedPath(env, profile)
	if err := fsutil.MkdirAllPrivate(filepath.Dir(path)); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, data, 0o600)
}

// refusedNow fingerprints the refused entries, before gentle-ai runs.
func refusedNow(env Env, pa paths) map[string]string {
	out := map[string]string{}
	for name := range readDeclined(env, pa.p.Name) {
		out[name] = fingerprint(filepath.Join(pa.root, name))
	}
	return out
}

// refusedChanged marks the refused entries the run changed to something else
// than what was refused. before is what refusedNow saw ahead of the run.
func refusedChanged(env Env, pa paths, before map[string]string) (notices []agents.Notice) {
	list := readDeclined(env, pa.p.Name)
	changed := false
	for name, was := range before {
		r, ok := list[name]
		now := fingerprint(filepath.Join(pa.root, name))
		if !ok || now == "" || now == was {
			continue
		}
		if again := now != r.Hash; again != r.Changed {
			r.Changed, changed = again, true
			list[name] = r
			if again {
				notices = append(notices, agents.Notice{Kind: agents.NoticeNewEntry, Subject: name, Text: fmt.Sprintf("gentle-ai changed %s, which you had refused", name)})
			}
		}
	}
	if changed {
		if err := writeDeclined(env, pa.p.Name, list); err != nil {
			notices = append(notices, agents.Notice{Kind: agents.NoticeWarning, Text: fmt.Sprintf("warning: kunshi could not record what gentle-ai changed (%s)", failureReason(err))})
		}
	}
	return notices
}

// changedEntries are the refused entries to ask about again, in name order.
func changedEntries(env Env, pa paths) (out []string) {
	for name, r := range readDeclined(env, pa.p.Name) {
		if _, err := os.Lstat(filepath.Join(pa.root, name)); err == nil && r.Changed {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// seenRefused records the refused entries as they are now, as accept does.
func seenRefused(env Env, pa paths) error {
	list := readDeclined(env, pa.p.Name)
	changed := false
	for name, r := range list {
		if r.Changed {
			list[name], changed = refusal{Hash: fingerprint(filepath.Join(pa.root, name))}, true
		}
	}
	if !changed {
		return nil
	}
	return writeDeclined(env, pa.p.Name, list)
}
