package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/runlock"
	"github.com/diegoazh/kunshi/internal/testutil"
)

// Backup IDs older than the fixture clock (2026-12-03T19:00:00Z). Each backup
// holds a manifest.json of len(id) = 16 bytes.
var oldIDs = []string{"20261101T100000Z", "20261102T100000Z", "20261103T100000Z", "20261104T100000Z"}

func (x *fx) state() string { return filepath.Join(x.dir, "state") }

func (x *fx) seed(profile string, ids ...string) {
	x.t.Helper()
	for _, id := range ids {
		d := filepath.Join(x.state(), "backups", profile, id)
		if err := os.MkdirAll(d, 0o700); err != nil {
			x.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "manifest.json"), []byte(id), 0o600); err != nil {
			x.t.Fatal(err)
		}
	}
}

func (x *fx) remaining(profile string) []string {
	x.t.Helper()
	ents, _ := os.ReadDir(filepath.Join(x.state(), "backups", profile))
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

// setBackups rewrites the fixture config so the profile has a backups block.
func (x *fx) setBackups(block string) {
	x.t.Helper()
	raw := x.read(x.cfg)
	line := "    default: true\n"
	if !strings.Contains(raw, line) {
		x.t.Fatal("fixture changed")
	}
	if err := os.WriteFile(x.cfg, []byte(strings.Replace(raw, line, line+"    backups: "+block+"\n", 1)), 0o644); err != nil {
		x.t.Fatal(err)
	}
}

const defaultsBlock = "    backups:\n      auto_prune: true\n      keep: 10\n"

func TestInitProfileAddAndDiscoverWriteTheBackupsBlock(t *testing.T) {
	x := newFx(t)
	x.install(".claude-work", "settings.json")
	cfg := x.newCfg()
	if code, _, errOut := x.run("init", "--yes", "--gentle-ai", x.ga(), "--config", cfg); code != ExitOK {
		t.Fatalf("init %d %s", code, errOut)
	}
	has(t, "init config", x.read(cfg), "name: claude\n", defaultsBlock)
	if n := strings.Count(x.read(cfg), "backups:"); n != 2 {
		t.Errorf("init wrote %d blocks for 2 profiles", n)
	}

	x.install(".codex", "config.toml")
	if code, _, errOut := x.run("profile", "discover", "--yes", "--config", cfg); code != ExitOK {
		t.Fatalf("discover %d %s", code, errOut)
	}
	has(t, "discover config", x.read(cfg), "name: codex\n")
	if n := strings.Count(x.read(cfg), "backups:"); n != 3 {
		t.Errorf("discover: %d blocks for 3 profiles", n)
	}

	root := filepath.Join(x.home, ".manual")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := x.run("profile", "add", "manual", "--root", root, "--config", cfg); code != ExitOK {
		t.Fatalf("add %d %s", code, errOut)
	}
	if n := strings.Count(x.read(cfg), "backups:"); n != 4 {
		t.Errorf("add: %d blocks for 4 profiles", n)
	}
	if c := x.load(cfg); c.Profiles[3].KeepBackups() != 10 || !c.Profiles[3].AutoPrune() || !c.Profiles[3].HasBackupsBlock() {
		t.Errorf("%+v", c.Profiles[3])
	}
}

func TestSyncAddsTheMissingBackupsBlockBeforeRunningAndSaysSo(t *testing.T) {
	x := newFx(t)
	code, out, errOut := x.run("sync", "--config", x.cfg)
	if code != ExitOK || errOut != "" {
		t.Fatalf("code=%d err=%q\n%s", code, errOut, out)
	}
	notice := "added backups settings to profile personal (auto_prune: true, keep: 10); edit " + x.cfg + " to change them"
	has(t, "stdout", out, notice)
	if strings.Index(out, notice) > strings.Index(out, "kunshi sync with") {
		t.Errorf("the notice must come before the sync output:\n%s", out)
	}
	raw := x.read(x.cfg)
	has(t, "config", raw, defaultsBlock, "first_block: core")
	if _, out2, _ := x.run("sync", "--config", x.cfg); strings.Contains(out2, "backups settings") || x.read(x.cfg) != raw {
		t.Errorf("a second sync must not say or write anything:\n%s", out2)
	}
}

func TestSyncNeverRewritesExistingBackupsValues(t *testing.T) {
	x := newFx(t)
	x.setBackups("{auto_prune: false, keep: 3}")
	before := x.read(x.cfg)
	code, out, _ := x.run("sync", "--config", x.cfg)
	if code != ExitOK || strings.Contains(out, "backups settings") || x.read(x.cfg) != before {
		t.Errorf("code=%d\n%s", code, out)
	}
}

func TestSyncDryRunWritesNothingAndSaysWhatItWouldAdd(t *testing.T) {
	x := newFx(t)
	before := x.read(x.cfg)
	_, out, _ := x.run("sync", "--dry-run", "--config", x.cfg)
	has(t, "stdout", out, "would add backups settings to profile personal (auto_prune: true, keep: 10)")
	if x.read(x.cfg) != before {
		t.Error("a dry-run wrote the config")
	}
}

func TestSyncUsesTheDefaultsAndWarnsWhenTheConfigCannotBeWritten(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory this user cannot write to")
	}
	x := newFx(t)
	ro := filepath.Join(x.dir, "ro")
	if err := os.MkdirAll(ro, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(ro, "config.yaml")
	if err := os.WriteFile(cfg, []byte(x.read(x.cfg)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(ro, 0o755)
	x.seed("personal", oldIDs...)
	code, out, errOut := x.run("sync", "--config", cfg)
	if code != ExitOK {
		t.Fatalf("code=%d\n%s\n%s", code, out, errOut)
	}
	has(t, "stderr", errOut, "warning: could not add backups settings to profile personal in "+cfg, "using the defaults (auto_prune: true, keep: 10)")
	if strings.Contains(out, "added backups settings") {
		t.Errorf("claims a write that did not happen:\n%s", out)
	}
	if strings.Contains(x.read(cfg), "backups:") {
		t.Error("the config was written")
	}
}

func TestSyncPrunesWithTheSettingsOfTheConfig(t *testing.T) {
	x := newFx(t)
	x.setBackups("{keep: 2}")
	x.seed("personal", oldIDs...)
	code, out, _ := x.run("sync", "--verbose", "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d\n%s", code, out)
	}
	has(t, "stdout", out, "removed 3 old backups (keeps 2)")
	if got := x.remaining("personal"); strings.Join(got, ",") != oldIDs[3]+",20261203T190000Z" {
		t.Errorf("remaining=%v", got)
	}
}

func TestBackupPruneIsInTheHelp(t *testing.T) {
	x := newFx(t)
	_, out, _ := x.run("help")
	has(t, "help", out, "kunshi backup prune [--profile NAME ...] [--keep N] [--dry-run] [--yes] [--config PATH]", "auto_prune")
}

func TestBackupPruneDryRunPrintsThePlanAndDeletesNothing(t *testing.T) {
	x := newFx(t)
	x.seed("personal", oldIDs...)
	x.seed("gone", oldIDs[:2]...)
	before := x.read(x.cfg)
	code, out, errOut := x.run("backup", "prune", "--keep", "2", "--dry-run", "--config", x.cfg)
	if code != ExitOK || errOut != "" {
		t.Fatalf("code=%d err=%q\n%s", code, errOut, out)
	}
	has(t, "plan", out,
		"would add backups settings to profile personal",
		"personal (keeps 2)",
		"delete  "+oldIDs[0]+"  32 days old  16 B",
		"delete  "+oldIDs[1]+"  31 days old  16 B",
		"keep    "+oldIDs[2]+"  30 days old  16 B",
		"keep    "+oldIDs[3]+"  29 days old  16 B",
		"delete 2 backups (32 B)",
		"not in the config",
		"gone: 2 backups",
		"--profile gone",
		"dry-run: nothing was deleted")
	if x.read(x.cfg) != before || len(x.remaining("personal")) != 4 || len(x.remaining("gone")) != 2 {
		t.Error("a dry-run changed something")
	}
}

func TestBackupPruneWithoutATerminalNeedsYes(t *testing.T) {
	x := newFx(t)
	x.seed("personal", oldIDs...)
	code, out, errOut := x.run("backup", "prune", "--keep", "1", "--config", x.cfg)
	if code != ExitError {
		t.Fatalf("code=%d", code)
	}
	has(t, "plan", out, "delete 3 backups (48 B)")
	has(t, "stderr", errOut, "not a terminal", "--yes", "nothing was deleted")
	if len(x.remaining("personal")) != 4 {
		t.Error("deleted without a confirmation")
	}
}

func TestBackupPruneYesDeletesAndReports(t *testing.T) {
	x := newFx(t)
	x.seed("personal", oldIDs...)
	code, out, errOut := x.run("backup", "prune", "--keep", "1", "--yes", "--config", x.cfg)
	if code != ExitOK || errOut != "" {
		t.Fatalf("code=%d err=%q\n%s", code, errOut, out)
	}
	has(t, "stdout", out, "added backups settings to profile personal", "personal: removed 3 backups (48 B)", "total: removed 3 backups (48 B)")
	if got := x.remaining("personal"); strings.Join(got, ",") != oldIDs[3] {
		t.Errorf("remaining=%v", got)
	}
	has(t, "config", x.read(x.cfg), defaultsBlock)
	if strings.Index(out, "added backups settings") > strings.Index(out, "delete  ") {
		t.Errorf("the settings are written before the plan:\n%s", out)
	}
}

func TestBackupPruneAsksOnATerminalAndDefaultsToNo(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		deleted  bool
		code     int
	}{
		{"yes", "y\n", true, ExitOK},
		{"YES", "YES\n", true, ExitOK},
		{"no", "n\n", false, ExitOK},
		{"enter", "\n", false, ExitOK},
		{"unclear then yes", "maybe\ny\n", true, ExitOK},
		{"input ends", "", false, ExitError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newFx(t)
			x.seed("personal", oldIDs...)
			x.tty, x.stdin = true, tc.in
			code, out, errOut := x.run("backup", "prune", "--keep", "1", "--config", x.cfg)
			if code != tc.code {
				t.Fatalf("code=%d err=%q\n%s", code, errOut, out)
			}
			has(t, "stdout", out, "Delete 3 backups (48 B)? [y/N] ")
			if got := len(x.remaining("personal")) == 1; got != tc.deleted {
				t.Errorf("deleted=%v remaining=%v", got, x.remaining("personal"))
			}
		})
	}
}

func TestBackupPruneWithNothingToDeleteSaysSoAndSucceeds(t *testing.T) {
	x := newFx(t)
	x.seed("personal", oldIDs[:2]...)
	x.tty = true
	code, out, _ := x.run("backup", "prune", "--config", x.cfg)
	if code != ExitOK || !strings.Contains(out, "nothing to delete") || strings.Contains(out, "[y/N]") {
		t.Errorf("code=%d\n%s", code, out)
	}
}

func TestBackupPruneIgnoresAutoPruneFalse(t *testing.T) {
	x := newFx(t)
	x.setBackups("{auto_prune: false, keep: 2}")
	x.seed("personal", oldIDs...)
	code, out, _ := x.run("backup", "prune", "--yes", "--config", x.cfg)
	if code != ExitOK || len(x.remaining("personal")) != 2 {
		t.Errorf("code=%d remaining=%v\n%s", code, x.remaining("personal"), out)
	}
}

func TestBackupPruneProtectsTheBackupOfTheLastSync(t *testing.T) {
	x := newFx(t)
	x.seed("personal", oldIDs...)
	rec := filepath.Join(x.state(), "last-sync", "personal.json")
	if err := os.MkdirAll(filepath.Dir(rec), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rec, []byte(`{"status":"ok","backup_id":"`+oldIDs[0]+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := x.run("backup", "prune", "--keep", "1", "--yes", "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d\n%s", code, out)
	}
	has(t, "stdout", out, "keep    "+oldIDs[0]+"  32 days old  16 B  (last sync: always kept)")
	if got := x.remaining("personal"); strings.Join(got, ",") != oldIDs[0]+","+oldIDs[3] {
		t.Errorf("remaining=%v", got)
	}
}

func TestBackupPruneDeletesAnOrphanOnlyWhenNamed(t *testing.T) {
	x := newFx(t)
	x.seed("gone", oldIDs...)
	if code, _, _ := x.run("backup", "prune", "--keep", "1", "--yes", "--config", x.cfg); code != ExitOK || len(x.remaining("gone")) != 4 {
		t.Errorf("an orphan was touched without being named: %v", x.remaining("gone"))
	}
	code, out, _ := x.run("backup", "prune", "--profile", "gone", "--keep", "1", "--yes", "--config", x.cfg)
	if code != ExitOK || strings.Join(x.remaining("gone"), ",") != oldIDs[3] {
		t.Errorf("code=%d remaining=%v\n%s", code, x.remaining("gone"), out)
	}
	has(t, "stdout", out, "gone (not in the config; keeps 1)")
}

func TestBackupPruneRejectsBadInput(t *testing.T) {
	x := newFx(t)
	for _, args := range [][]string{
		{"backup"}, {"backup", "bogus"}, {"backup", "prune", "extra"},
		{"backup", "prune", "--keep", "0"}, {"backup", "prune", "--keep", "-2"}, {"backup", "prune", "--keep", "many"},
		{"backup", "prune", "--profile", "nobody"}, {"backup", "prune", "--profile", "../x"},
		{"backup", "prune", "--config", filepath.Join(x.dir, "none.yaml")},
	} {
		if code, _, errOut := x.run(args...); code != ExitError || errOut == "" {
			t.Errorf("%v: code=%d err=%q", args, code, errOut)
		}
	}
	if code, out, _ := x.run("backup", "--help"); code != ExitOK || !strings.Contains(out, "prune") {
		t.Errorf("backup --help: %d %q", code, out)
	}
	if code, out, _ := x.run("backup", "prune", "--help"); code != ExitOK || !strings.Contains(out, "-keep N") {
		t.Errorf("backup prune --help: %d %q", code, out)
	}
}

func TestBackupPruneFailsWhileAnotherRunHoldsTheLock(t *testing.T) {
	x := newFx(t)
	x.seed("personal", oldIDs...)
	lock, err := runlock.Acquire(x.state())
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	before := x.read(x.cfg)
	code, _, errOut := x.run("backup", "prune", "--keep", "1", "--yes", "--config", x.cfg)
	if code != ExitError || !strings.Contains(errOut, "kunshi is already running") {
		t.Errorf("code=%d err=%q", code, errOut)
	}
	if len(x.remaining("personal")) != 4 || x.read(x.cfg) != before {
		t.Error("something changed")
	}
}

func TestBackupPruneDryRunRunsWhileAnotherRunHoldsTheLock(t *testing.T) {
	x := newFx(t)
	x.seed("personal", oldIDs...)
	lock, err := runlock.Acquire(x.state())
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	before := x.read(x.cfg)
	code, out, errOut := x.run("backup", "prune", "--keep", "1", "--dry-run", "--config", x.cfg)
	if code != ExitOK || strings.Contains(errOut, "kunshi is already running") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	has(t, "dry-run", out, "delete", "would add backups settings", "dry-run: nothing was deleted")
	if len(x.remaining("personal")) != 4 || x.read(x.cfg) != before {
		t.Error("a dry-run changed something")
	}
}

func TestBackupPruneLeavesLinksAndStrangersAlone(t *testing.T) {
	x := newFx(t)
	x.seed("personal", oldIDs...)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "precious"), []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(x.state(), "backups", "personal")
	testutil.DirLink(t, outside, filepath.Join(parent, "20260101T000000Z"))
	if err := os.WriteFile(filepath.Join(parent, "notes.txt"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := x.run("backup", "prune", "--keep", "1", "--yes", "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d\n%s", code, out)
	}
	has(t, "stdout", out, "left alone (not backups): 20260101T000000Z, notes.txt")
	if b, _ := os.ReadFile(filepath.Join(outside, "precious")); string(b) != "keep me" {
		t.Error("the link target was touched")
	}
	if _, err := os.Lstat(filepath.Join(parent, "notes.txt")); err != nil {
		t.Error("a stray file was removed")
	}
}

func TestBackupPruneReportsABackupItCannotDeleteAndExitsWithAnError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory this user cannot write to")
	}
	x := newFx(t)
	x.seed("personal", oldIDs...)
	parent := filepath.Join(x.state(), "backups", "personal")
	if err := os.Chmod(parent, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(parent, 0o700)
	code, out, errOut := x.run("backup", "prune", "--keep", "1", "--yes", "--config", x.cfg)
	if code != ExitError || !strings.Contains(errOut, "could not remove backup "+oldIDs[0]+" of personal") {
		t.Errorf("code=%d err=%q\n%s", code, errOut, out)
	}
}

func TestFormatBytesAndAge(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 16: "16 B", 1023: "1023 B", 1024: "1.0 KiB", 1536: "1.5 KiB", 5 << 20: "5.0 MiB", 3 << 30: "3.0 GiB"} {
		if got := formatBytes(n); got != want {
			t.Errorf("formatBytes(%d)=%q want %q", n, got, want)
		}
	}
	for d, want := range map[time.Duration]string{
		-time.Hour: "just now", 30 * time.Second: "just now", time.Minute: "1 minute old", 59 * time.Minute: "59 minutes old",
		time.Hour: "1 hour old", 23 * time.Hour: "23 hours old", 24 * time.Hour: "1 day old", 48 * 24 * time.Hour: "48 days old",
	} {
		if got := formatAge(d); got != want {
			t.Errorf("formatAge(%v)=%q want %q", d, got, want)
		}
	}
}

func TestBackupPruneSaysOneBackupInTheSingular(t *testing.T) {
	x := newFx(t)
	x.seed("personal", oldIDs[:2]...)
	code, out, _ := x.run("backup", "prune", "--keep", "1", "--yes", "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d\n%s", code, out)
	}
	has(t, "stdout", out, "personal: removed 1 backup (16 B)", "total: delete 1 backup (16 B)")
}

// The notice about the default backups block must say what the loader really
// defaults to; it is built from the same constants.
func TestBackupDefaultsNoticeMatchesTheConfigDefaults(t *testing.T) {
	want := fmt.Sprintf("auto_prune: %t, keep: %d", config.DefaultAutoPrune, config.DefaultKeep)
	if backupDefaults != want {
		t.Fatalf("backupDefaults = %q, want %q", backupDefaults, want)
	}
}
