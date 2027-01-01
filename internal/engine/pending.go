package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/fsutil"
)

// Review writes several files, and a run can be killed between any two. Before
// the first write it records all of them in a journal; the config is written
// last, and once it records the answers they are never taken back. The next run
// that holds the lock deals with a journal it finds:
//
//	journal                        files                        outcome
//	a failed Apply, or a restore   any                          taken back
//	settings record the answers    any                          finished
//	settings do not record them    each as it was or as meant   finished
//	settings do not record them    one edited since             taken back
//
// Finishing writes the files that are still as they were; taking back rewrites
// those that hold what review wrote. A file edited since is never touched.

// fileChange is one write of the journal; a nil side is a file that does not
// exist.
type fileChange struct {
	Path   string      `json:"path"`
	Before *[]byte     `json:"before,omitempty"`
	After  *[]byte     `json:"after,omitempty"`
	Mode   os.FileMode `json:"mode"`
}

type journalBackup struct {
	Profile string `json:"profile"`
	ID      string `json:"id"`
}

type journal struct {
	Config  string          `json:"config"`
	Backups []journalBackup `json:"backups"`
	// Undo is set while a failed Apply takes its writes back.
	Undo  bool         `json:"undo,omitempty"`
	Files []fileChange `json:"files"`
	// Records are the last-sync records as they were, kunshi's own files.
	Records []fileChange `json:"records,omitempty"`
	// What was answered, to take it off the last-sync records.
	Text    map[string][]string `json:"text,omitempty"`
	Kept    map[string][]string `json:"kept,omitempty"`
	Refused map[string][]string `json:"refused,omitempty"`
}

func journalPath(env Env) string { return filepath.Join(env.StateDir, "review-pending.json") }

// ReviewInterrupted reports a review that did not finish saving its answers.
func ReviewInterrupted(env Env) bool {
	_, err := os.Lstat(journalPath(env))
	return err == nil
}

func (j *journal) save(env Env) error {
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	if err := fsutil.MkdirAllPrivate(env.StateDir); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(journalPath(env), data, 0o600)
}

// content is what path holds now; nil when it does not exist.
func content(path string) (*[]byte, error) {
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return &data, nil
}

func same(a, b *[]byte) bool {
	if a == nil || b == nil {
		return a == b
	}
	return bytes.Equal(*a, *b)
}

// change records that path is about to hold after.
func change(path string, after *[]byte, mode os.FileMode) (fileChange, error) {
	before, err := content(path)
	return fileChange{Path: path, Before: before, After: after, Mode: mode}, err
}

// put makes path hold data.
func put(path string, data *[]byte, mode os.FileMode) error {
	if data == nil {
		if fsutil.BeforeWrite != nil {
			fsutil.BeforeWrite(path)
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := fsutil.MkdirAllPrivate(filepath.Dir(path)); err != nil {
		return err
	}
	return fsutil.WriteFileKeepLink(path, *data, mode)
}

// undo turns the journal around: the writes it made are to be taken back, the
// config first.
func (j *journal) undo() {
	j.Undo = true
	slices.Reverse(j.Files)
	for i, f := range j.Files {
		j.Files[i].Before, j.Files[i].After = f.After, f.Before
	}
}

// writeFiles brings every file that still holds its before to its after.
func (j *journal) writeFiles() (failed []string) {
	for _, f := range j.Files {
		cur, err := content(f.Path)
		if err == nil && same(cur, f.Before) {
			err = put(f.Path, f.After, f.Mode)
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("could not put %s back: %s", f.Path, failureReason(err)))
		}
	}
	return failed
}

// putBack restores the last-sync records.
func (j *journal) putBack() (failed []string) {
	for _, r := range j.Records {
		if err := put(r.Path, r.Before, r.Mode); err != nil {
			failed = append(failed, fmt.Sprintf("could not put %s back: %s", r.Path, failureReason(err)))
		}
	}
	return failed
}

// recorded reports settings that say what was answered, whatever else was
// edited in them since.
func (j *journal) recorded() bool {
	return slices.ContainsFunc(j.Files, func(f fileChange) bool {
		if f.Path != j.Config || f.Before == nil || f.After == nil {
			return false
		}
		cur, err := content(f.Path)
		return err == nil && cur != nil && config.Holds(*f.Before, *f.After, *cur)
	})
}

// edited are the files that hold neither side.
func (j *journal) edited() (out []string) {
	for _, f := range j.Files {
		if cur, err := content(f.Path); err == nil && !same(cur, f.Before) && !same(cur, f.After) {
			out = append(out, f.Path)
		}
	}
	return out
}

// generated reads the files the post-rules may rewrite.
func (pa paths) generated() map[string]*[]byte {
	out := map[string]*[]byte{}
	for _, path := range pa.generatedPaths() {
		if data, err := content(path); err == nil {
			out[path] = data
		}
	}
	return out
}

func (pa paths) generatedPaths() []string {
	out := []string{pa.instr}
	for _, t := range pa.targets() {
		out = append(out, t.Path)
	}
	return out
}

// add records what the post-rules changed since was, so taking the answers
// back takes these writes back too, also after a kill.
func (j *journal) add(was map[string]*[]byte) {
	for _, path := range slices.Sorted(maps.Keys(was)) {
		cur, err := content(path)
		if err == nil && !same(was[path], cur) {
			j.Files = append(j.Files, fileChange{Path: path, Before: was[path], After: cur, Mode: 0o644})
		}
	}
}

// ours drops the writes to anything review does not write: the journal is data
// on disk.
func (j *journal) ours(env Env, cfg *config.Config) {
	j.Records = slices.DeleteFunc(j.Records, func(r fileChange) bool {
		return !slices.ContainsFunc(cfg.Profiles, func(p config.Profile) bool { return r.Path == lastSyncPath(env, p.Name) })
	})
	j.Files = slices.DeleteFunc(j.Files, func(f fileChange) bool {
		if f.Path == j.Config {
			return false
		}
		for _, p := range cfg.Profiles {
			if f.Path == rememberedPath(env, p.Name) || f.Path == declinedPath(env, p.Name) ||
				slices.Contains(p.Rules.Allowed(), f.Path) || slices.Contains(env.pathsOf(p).generatedPaths(), f.Path) {
				return false
			}
			// A log or temporary file the user asked to delete.
			if filepath.Dir(f.Path) == filepath.Clean(p.Root) && plainName(filepath.Base(f.Path)) &&
				slices.Contains(j.Refused[p.Name], filepath.Base(f.Path)) {
				return false
			}
		}
		return true
	})
}

// readJournal returns the journal, or nil with no error when there is none. An
// error is something at its path that is not a journal kunshi wrote.
func readJournal(env Env) (*journal, error) {
	st, err := os.Lstat(journalPath(env))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	case !st.Mode().IsRegular():
		return nil, errors.New("it is not a plain file")
	}
	data, err := os.ReadFile(journalPath(env))
	if err != nil {
		return nil, err
	}
	var j journal
	if err := json.Unmarshal(data, &j); err != nil {
		return nil, err
	}
	if j.Config == "" {
		return nil, errors.New("it names no settings file")
	}
	return &j, nil
}

// setAside moves what is at the journal's path out of the way, so it is dealt
// with once and nothing is deleted.
func setAside(env Env, why string) []string {
	to := journalPath(env) + ".set-aside-" + env.now().UTC().Format("20060102T150405Z")
	for n := 2; ; n++ {
		if _, err := os.Lstat(to); err != nil {
			break
		}
		to = fmt.Sprintf("%s-%d", strings.TrimSuffix(to, fmt.Sprintf("-%d", n-1)), n)
	}
	if err := os.Rename(journalPath(env), to); err != nil {
		return []string{fmt.Sprintf("%s, and its record at %s could not be moved away (%s)", why, journalPath(env), failureReason(err))}
	}
	return []string{fmt.Sprintf("%s. Your files were left as they are, and the record was moved to %s. Run kunshi review to see what is still to decide.", why, to)}
}

// FinishReview deals with a review that was cut short, and says what it did.
// restoring and id name a backup the user is about to restore: the answers of
// the review that took it are then taken back. The caller holds the run lock.
func FinishReview(env Env, restoring, id string) (notes []string) {
	j, err := readJournal(env)
	switch {
	case err != nil:
		return setAside(env, fmt.Sprintf("the record of an interrupted review cannot be read (%s)", failureReason(err)))
	case j == nil:
		return nil
	}
	cfg, err := config.Load(j.Config, env.Home)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return setAside(env, fmt.Sprintf("an interrupted review cannot be finished, because its settings file %s is gone", j.Config))
	case err != nil:
		return []string{fmt.Sprintf("an interrupted review cannot be finished yet, because your settings have a problem: %v", err)}
	}
	j.ours(env, cfg)

	said, back := "finished saving the answers of a review that was interrupted", ""
	switch {
	case j.Undo:
		said = "finished taking back the answers of a review; run kunshi review to answer again"
	case slices.Contains(j.Backups, journalBackup{restoring, id}):
		back = "took back the answers of the review that was interrupted; run kunshi review to answer again"
	case !j.recorded() && len(j.edited()) > 0:
		back = "a review that was interrupted could not be finished, because files changed since; what it had saved was taken back, run kunshi review to answer again"
	}
	if back != "" {
		// Recorded first, so a kill from here on does not save the answers again.
		said = back
		j.undo()
		if err := j.save(env); err != nil {
			return []string{fmt.Sprintf("an interrupted review cannot be taken back yet (%s)", failureReason(err))}
		}
	}
	failed := j.writeFiles()
	if j.Undo {
		failed = append(failed, j.putBack()...)
	}
	if len(failed) > 0 {
		return failed // the journal stays, and the next run tries again
	}
	note := func(format string, a ...any) { notes = append(notes, fmt.Sprintf(format, a...)) }
	note("%s", said)
	if j.Undo {
		for _, path := range j.edited() {
			note("%s was changed since, so it was left as it is", path)
		}
	} else {
		j.apply(env, note)
	}
	for _, b := range j.Backups {
		unmarkBackup(env, b.Profile, b.ID, note)
	}
	if err := os.Remove(journalPath(env)); err != nil {
		note("warning: could not remove the record of the review (%s)", failureReason(err))
	}
	return notes
}

// apply runs the post-rules of the profiles that were answered, as Apply does.
func (j *journal) apply(env Env, note func(string, ...any)) {
	cfg, err := config.Load(j.Config, env.Home)
	if err != nil {
		note("warning: your settings have a problem, run kunshi sync after fixing it: %v", err)
		return
	}
	pl := &plan{text: j.Text, kept: j.Kept, refused: j.Refused}
	for _, b := range j.Backups {
		p, err := findProfile(cfg, b.Profile)
		if err != nil {
			continue
		}
		_, notices, err := ruleCtx{env: env, p: p, pa: env.pathsOf(p), write: true, useSnapshot: true}.apply()
		if err == nil {
			err = pl.record(env, p.Name, notices)
		}
		if err != nil {
			note("warning: %s: run kunshi sync to bring its files up to date (%s)", p.Name, failureReason(err))
		}
	}
}
