package backup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/testutil"
)

// mkBackup makes <state>/backups/<profile>/<id> with the given files (name ->
// content) and returns its path.
func mkBackup(t *testing.T, state, profile, id string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(state, "backups", profile, id)
	must(t, os.MkdirAll(dir, 0o700))
	for name, c := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		must(t, os.MkdirAll(filepath.Dir(p), 0o700))
		must(t, os.WriteFile(p, []byte(c), 0o600))
	}
	return dir
}

func TestIsIDAcceptsOnlyBackupIDs(t *testing.T) {
	for id, want := range map[string]bool{
		"20261203T190422Z": true, "20261203T190422Z-2": true, "20261203T190422Z-10": true,
		"": false, "..": false, ".": false, "notes": false, "20261203T190422": false,
		"20261203T190422Z-": false, "20261203T190422Z-x": false, "20261203T190422Z/x": false,
		"x20261203T190422Z": false, "20261203T190422Z\n": false,
	} {
		if IsID(id) != want {
			t.Errorf("IsID(%q) != %v", id, want)
		}
	}
}

func TestIDTimeReadsTheCreationTimeFromTheID(t *testing.T) {
	got, ok := IDTime("20261203T190422Z-3")
	if !ok || !got.Equal(time.Date(2026, 12, 3, 19, 4, 22, 0, time.UTC)) {
		t.Errorf("got %v %v", got, ok)
	}
	if _, ok := IDTime("nope"); ok {
		t.Error("a bad id has a time")
	}
}

func TestListIDsKeepsDirectoriesWithBackupNamesAndReportsTheRest(t *testing.T) {
	state := t.TempDir()
	for _, id := range []string{"20261203T190422Z-10", "20261203T190422Z", "20261203T190422Z-2", "20261101T000000Z"} {
		mkBackup(t, state, "work", id, map[string]string{"manifest.json": "{}"})
	}
	parent := filepath.Join(state, "backups", "work")
	mkBackup(t, state, "work", "junk", nil)
	must(t, os.WriteFile(filepath.Join(parent, "notes.txt"), []byte("x"), 0o600))
	must(t, os.WriteFile(filepath.Join(parent, "20261204T000000Z"), []byte("a file named like an id"), 0o600))
	outside := t.TempDir()
	testutil.DirLink(t, outside, filepath.Join(parent, "20261205T000000Z"))

	l, err := ListIDs(state, "work")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"20261101T000000Z", "20261203T190422Z", "20261203T190422Z-2", "20261203T190422Z-10"}; !reflect.DeepEqual(l.IDs, want) {
		t.Errorf("ids=%v", l.IDs)
	}
	if want := []string{"20261204T000000Z", "20261205T000000Z", "junk", "notes.txt"}; !reflect.DeepEqual(l.Ignored, want) {
		t.Errorf("ignored=%v", l.Ignored)
	}
	if none, err := ListIDs(state, "missing"); err != nil || len(none.IDs)+len(none.Ignored) != 0 {
		t.Errorf("missing profile: %v %v", none, err)
	}
	if _, err := ListIDs(state, "../x"); err == nil {
		t.Error("bad profile name accepted")
	}
}

func TestListIDsFailsWhenTheProfileDirIsAFile(t *testing.T) {
	state := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(state, "backups"), 0o700))
	must(t, os.WriteFile(filepath.Join(state, "backups", "work"), []byte("x"), 0o600))
	if _, err := ListIDs(state, "work"); err == nil {
		t.Error("no error")
	}
}

func TestListingTreatsNotExistOverAFileAsAnError(t *testing.T) {
	// Windows says "not found" for a path that runs through a file; inject it.
	old := readDir
	t.Cleanup(func() { readDir = old })
	readDir = func(string) ([]os.DirEntry, error) { return nil, fs.ErrNotExist }

	state := t.TempDir()
	if l, err := ListIDs(state, "work"); err != nil || len(l.IDs) != 0 {
		t.Errorf("truly missing: %v %v", l, err)
	}
	must(t, os.WriteFile(filepath.Join(state, "backups"), nil, 0o600))
	if _, err := ListIDs(state, "work"); err == nil {
		t.Error("backups as a file: no error")
	}
	if _, err := ProfilesWithBackups(state); err == nil {
		t.Error("backups as a file: no error")
	}
	must(t, os.Remove(filepath.Join(state, "backups")))
	must(t, os.MkdirAll(filepath.Join(state, "backups"), 0o700))
	must(t, os.WriteFile(filepath.Join(state, "backups", "work"), nil, 0o600))
	if _, err := ListIDs(state, "work"); err == nil {
		t.Error("profile dir as a file: no error")
	}
	if l, err := ListIDs(state, "other"); err != nil || len(l.IDs) != 0 {
		t.Errorf("missing profile: %v %v", l, err)
	}
}

func TestReadDirOrNoneReportsAnUnexpectedLstatError(t *testing.T) {
	old := readDir
	t.Cleanup(func() { readDir = old })
	readDir = func(string) ([]os.DirEntry, error) { return nil, fs.ErrNotExist }
	f := filepath.Join(t.TempDir(), "f")
	must(t, os.WriteFile(f, nil, 0o600))
	if runtime.GOOS != "windows" { // "not a directory" on Unix, not a not-exist
		if _, err := readDirOrNone(filepath.Join(f, "child")); err == nil {
			t.Error("no error")
		}
	}
}

func TestProfilesWithBackupsListsDirectoryNames(t *testing.T) {
	state := t.TempDir()
	if names, err := ProfilesWithBackups(state); err != nil || len(names) != 0 {
		t.Fatalf("no backups dir: %v %v", names, err)
	}
	mkBackup(t, state, "zeta", "20261203T190422Z", nil)
	mkBackup(t, state, "alpha", "20261203T190422Z", nil)
	must(t, os.WriteFile(filepath.Join(state, "backups", "stray.txt"), nil, 0o600))
	names, err := ProfilesWithBackups(state)
	if err != nil || !reflect.DeepEqual(names, []string{"alpha", "zeta"}) {
		t.Errorf("names=%v err=%v", names, err)
	}
	bad := t.TempDir()
	must(t, os.WriteFile(filepath.Join(bad, "backups"), nil, 0o600))
	if _, err := ProfilesWithBackups(bad); err == nil {
		t.Error("a file named backups is not an error")
	}
}

func TestSelectKeepsTheNewestAndTheProtected(t *testing.T) {
	ids := []string{"a1", "a2", "a3", "a4", "a5"} // oldest first
	r := Select(ids, 2)
	if !reflect.DeepEqual(r.Kept, []string{"a4", "a5"}) || !reflect.DeepEqual(r.Drop, []string{"a1", "a2", "a3"}) || len(r.Protected) != 0 {
		t.Errorf("plain: %+v", r)
	}
	r = Select(ids, 2, "a2", "a5", "zzz")
	if !reflect.DeepEqual(r.Kept, []string{"a2", "a4", "a5"}) || !reflect.DeepEqual(r.Drop, []string{"a1", "a3"}) || !reflect.DeepEqual(r.Protected, []string{"a2"}) {
		t.Errorf("protected: %+v", r)
	}
	if r = Select(ids, 10); len(r.Drop) != 0 || len(r.Kept) != 5 {
		t.Errorf("keep more than there is: %+v", r)
	}
	if r = Select(nil, 3); len(r.Kept)+len(r.Drop) != 0 {
		t.Errorf("empty: %+v", r)
	}
}

func TestSizeSumsRegularFileBytesAndNeverFollowsLinks(t *testing.T) {
	state := t.TempDir()
	dir := mkBackup(t, state, "work", "20261203T190422Z", map[string]string{"manifest.json": "12345", "files/0000": "1234567", "linked/0001/deep/x": "123"})
	outside := t.TempDir()
	must(t, os.WriteFile(filepath.Join(outside, "big"), make([]byte, 5000), 0o600))
	testutil.DirLink(t, outside, filepath.Join(dir, "linked", "out"))
	n, err := Size(state, "work", "20261203T190422Z")
	if err != nil || n != 15 {
		t.Errorf("size=%d err=%v", n, err)
	}
	if _, err := Size(state, "work", "../x"); err == nil {
		t.Error("bad id accepted")
	}
}

func TestSizeOfALinkedBackupDirIsAnError(t *testing.T) {
	state := t.TempDir()
	outside := t.TempDir()
	must(t, os.WriteFile(filepath.Join(outside, "big"), make([]byte, 50), 0o600))
	must(t, os.MkdirAll(filepath.Join(state, "backups", "work"), 0o700))
	testutil.DirLink(t, outside, filepath.Join(state, "backups", "work", "20261203T190422Z"))
	if _, err := Size(state, "work", "20261203T190422Z"); err == nil {
		t.Error("followed a link")
	}
}

func TestDeleteRemovesTheBackupAndNeverWhatItsLinksPointTo(t *testing.T) {
	state := t.TempDir()
	dir := mkBackup(t, state, "work", "20261203T190422Z", map[string]string{"manifest.json": "{}", "files/0000": "x"})
	keep := mkBackup(t, state, "work", "20261204T190422Z", map[string]string{"manifest.json": "{}"})
	outside := t.TempDir()
	must(t, os.WriteFile(filepath.Join(outside, "precious"), []byte("keep me"), 0o600))
	testutil.DirLink(t, outside, filepath.Join(dir, "linked"))
	if err := Delete(state, "work", "20261203T190422Z"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Errorf("backup still there: %v", err)
	}
	if read(t, filepath.Join(outside, "precious")) != "keep me" {
		t.Error("link target touched")
	}
	if _, err := os.Lstat(keep); err != nil {
		t.Error("sibling removed")
	}
	if err := Delete(state, "work", "20261203T190422Z"); err != nil {
		t.Errorf("deleting a missing backup: %v", err)
	}
}

func TestDeleteRefusesWhatIsNotAPlainBackupDirectory(t *testing.T) {
	state := t.TempDir()
	parent := filepath.Join(state, "backups", "work")
	must(t, os.MkdirAll(parent, 0o700))
	outside := t.TempDir()
	must(t, os.WriteFile(filepath.Join(outside, "precious"), []byte("keep me"), 0o600))
	testutil.DirLink(t, outside, filepath.Join(parent, "20261203T190422Z"))
	must(t, os.WriteFile(filepath.Join(parent, "20261204T190422Z"), []byte("file"), 0o600))
	for _, id := range []string{"20261203T190422Z", "20261204T190422Z", "..", "notes", "../work/20261203T190422Z", ""} {
		if err := Delete(state, "work", id); err == nil {
			t.Errorf("Delete(%q) accepted", id)
		}
	}
	if err := Delete(state, "../work", "20261203T190422Z"); err == nil {
		t.Error("bad profile accepted")
	}
	if read(t, filepath.Join(outside, "precious")) != "keep me" {
		t.Error("link target touched")
	}
}

func TestDeleteRefusesALinkedProfileOrBackupsDirectory(t *testing.T) {
	outside := t.TempDir()
	mkBackup(t, outside, "x", "20261203T190422Z", map[string]string{"manifest.json": "{}"})
	real := filepath.Join(outside, "backups", "x")

	state := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(state, "backups"), 0o700))
	testutil.DirLink(t, real, filepath.Join(state, "backups", "work"))
	if err := Delete(state, "work", "20261203T190422Z"); err == nil {
		t.Error("deleted through a linked profile directory")
	}

	state2 := t.TempDir()
	testutil.DirLink(t, filepath.Join(outside, "backups"), filepath.Join(state2, "backups"))
	if err := Delete(state2, "x", "20261203T190422Z"); err == nil {
		t.Error("deleted through a linked backups directory")
	}
	if _, err := os.Stat(filepath.Join(real, "20261203T190422Z", "manifest.json")); err != nil {
		t.Errorf("outside backup damaged: %v", err)
	}
}

func TestDeleteNeverFollowsADirectorySwappedForALinkWhileItRuns(t *testing.T) {
	state := t.TempDir()
	dir := mkBackup(t, state, "work", "20261203T190422Z", map[string]string{"manifest.json": "{}"})
	outside := t.TempDir()
	must(t, os.WriteFile(filepath.Join(outside, "precious"), []byte("keep me"), 0o600))
	testutil.DirLink(t, outside, filepath.Join(state, "swap"))
	old := retentionRemove
	t.Cleanup(func() { retentionRemove = old })
	retentionRemove = func(r *os.Root, name string) error {
		must(t, os.RemoveAll(dir))
		must(t, os.Rename(filepath.Join(state, "swap"), dir))
		return old(r, name)
	}
	if err := Delete(state, "work", "20261203T190422Z"); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(outside, "precious")) != "keep me" {
		t.Error("the swapped-in link was followed")
	}
}

func TestDeleteReportsARemovalFailureAndKeepsTheRest(t *testing.T) {
	state := t.TempDir()
	dir := mkBackup(t, state, "work", "20261203T190422Z", map[string]string{"manifest.json": "{}"})
	old := retentionRemove
	t.Cleanup(func() { retentionRemove = old })
	retentionRemove = func(*os.Root, string) error { return errors.New("busy") }
	err := Delete(state, "work", "20261203T190422Z")
	if err == nil || !strings.Contains(err.Error(), "busy") {
		t.Errorf("err=%v", err)
	}
	if _, e := os.Stat(dir); e != nil {
		t.Error("removed anyway")
	}
}

func TestDeleteRefusesADirectoryReplacedBetweenInspectionAndOpen(t *testing.T) {
	state := t.TempDir()
	mkBackup(t, state, "work", "20261203T190422Z", map[string]string{"manifest.json": "{}"})
	old := openedBackup
	t.Cleanup(func() { openedBackup = old })
	openedBackup = func(r *os.Root, name string) (os.FileInfo, error) {
		return nil, errors.New("gone")
	}
	if err := Delete(state, "work", "20261203T190422Z"); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Errorf("err=%v", err)
	}
}

func TestSizeReportsAFolderItCannotRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory this user cannot read")
	}
	state := t.TempDir()
	dir := mkBackup(t, state, "work", "20261203T190422Z", map[string]string{"files/0000": "x"})
	must(t, os.Chmod(filepath.Join(dir, "files"), 0o000))
	t.Cleanup(func() { os.Chmod(filepath.Join(dir, "files"), 0o700) })
	if _, err := Size(state, "work", "20261203T190422Z"); err == nil {
		t.Error("no error")
	}
}
