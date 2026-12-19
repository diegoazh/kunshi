package cli

import (
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/backup"
)

const unfinishedLabel = "(from a sync that did not finish)"

func (x *fx) mark(profile, id string) {
	x.t.Helper()
	if err := backup.MarkUnfinished(x.state(), profile, id); err != nil {
		x.t.Fatal(err)
	}
}

func TestBackupPrunePlanLabelsABackupOfASyncThatDidNotFinish(t *testing.T) {
	x := newFx(t)
	x.seed("personal", oldIDs...)
	x.mark("personal", oldIDs[0]) // older than the newest keep: planned for deletion, but labelled
	x.mark("personal", oldIDs[3]) // kept, and still labelled
	code, out, errOut := x.run("backup", "prune", "--keep", "1", "--dry-run", "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d err=%q\n%s", code, errOut, out)
	}
	for _, id := range []string{oldIDs[0], oldIDs[3]} {
		found := false
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, id) && strings.Contains(l, unfinishedLabel) {
				found = true
			}
		}
		if !found {
			t.Errorf("no labelled line for %s:\n%s", id, out)
		}
	}
	for _, l := range strings.Split(out, "\n") {
		if (strings.Contains(l, oldIDs[1]) || strings.Contains(l, oldIDs[2])) && strings.Contains(l, unfinishedLabel) {
			t.Errorf("an ordinary backup is labelled: %s", l)
		}
	}
	if len(x.remaining("personal")) != 4 {
		t.Error("dry-run deleted something")
	}
}

func TestBackupPruneDeletesALabelledBackupOnConfirmation(t *testing.T) {
	x := newFx(t)
	x.seed("personal", oldIDs...)
	x.mark("personal", oldIDs[0])
	x.tty, x.stdin = true, "y\n"
	code, out, errOut := x.run("backup", "prune", "--keep", "1", "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d err=%q\n%s", code, errOut, out)
	}
	has(t, "stdout", out, unfinishedLabel, "Delete 3 backups")
	if got := strings.Join(x.remaining("personal"), ","); got != oldIDs[3] {
		t.Errorf("remaining=%s", got)
	}
}

func TestBackupPruneKeepsALabelledBackupWhenTheAnswerIsNo(t *testing.T) {
	x := newFx(t)
	x.seed("personal", oldIDs...)
	x.mark("personal", oldIDs[0])
	x.tty, x.stdin = true, "n\n"
	x.run("backup", "prune", "--keep", "1", "--config", x.cfg)
	if len(x.remaining("personal")) != 4 {
		t.Errorf("remaining=%v", x.remaining("personal"))
	}
}

func TestBackupPruneYesDeletesALabelledBackup(t *testing.T) {
	x := newFx(t)
	x.seed("personal", oldIDs...)
	x.mark("personal", oldIDs[1])
	code, out, errOut := x.run("backup", "prune", "--keep", "1", "--yes", "--config", x.cfg)
	if code != ExitOK || errOut != "" {
		t.Fatalf("code=%d err=%q\n%s", code, errOut, out)
	}
	has(t, "stdout", out, unfinishedLabel, "total: removed 3 backups")
	if got := strings.Join(x.remaining("personal"), ","); got != oldIDs[3] {
		t.Errorf("remaining=%s", got)
	}
}

func TestSyncDoesNotDeleteALabelledBackupEvenWithKeepOne(t *testing.T) {
	x := newFx(t)
	x.setBackups("{keep: 1}")
	x.seed("personal", oldIDs...)
	x.mark("personal", oldIDs[1])
	code, out, _ := x.run("sync", "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d\n%s", code, out)
	}
	if got := strings.Join(x.remaining("personal"), ","); got != oldIDs[1]+",20261203T190000Z" {
		t.Errorf("remaining=%s", got)
	}
}

func TestStatusSaysHowToRestoreABackupOfASyncThatDidNotFinish(t *testing.T) {
	x := newFx(t)
	x.seed("personal", oldIDs[0], oldIDs[1])
	x.mark("personal", oldIDs[1])
	code, out, _ := x.run("status", "--config", x.cfg)
	want := "backup " + oldIDs[1] + " is from a sync that did not finish; restore it with kunshi restore --profile personal --backup " + oldIDs[1] + " if the profile looks wrong"
	has(t, "stdout", out, want, "backups: "+oldIDs[0]+", "+oldIDs[1])
	if strings.Contains(out, "backup "+oldIDs[0]+" is from") {
		t.Errorf("only the marked one:\n%s", out)
	}
	// The marker alone is a note, not drift: the exit code keeps its meaning.
	if code != ExitOK {
		t.Errorf("code=%d\n%s", code, out)
	}
}

func TestRestoreWorksOnAMarkedBackup(t *testing.T) {
	x := newFx(t)
	if code, out, _ := x.run("sync", "--config", x.cfg); code != ExitOK {
		t.Fatal(out)
	}
	x.mark("personal", "20261203T190000Z")
	code, out, errOut := x.run("restore", "--profile", "personal", "--backup", "20261203T190000Z", "--config", x.cfg)
	if code != ExitOK {
		t.Fatalf("code=%d err=%q\n%s", code, errOut, out)
	}
}
