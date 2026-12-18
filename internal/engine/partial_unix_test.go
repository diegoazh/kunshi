//go:build !windows

package engine

import (
	"os"
	"strings"
	"testing"
)

// Linked content with a directory that cannot be read was only partly
// compared: the sync never calls it unchanged, keeps its backup, and the leak
// scan reads what it can with an INCOMPLETE note.
func TestPartlyReadLinkedContentDropsTheBackupAndIsLeakScannedWithANote(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permission bits are not enforced for root")
	}
	x := newT(t)
	shared := x.linkSetup()
	x.fixAppend("<!-- /gentle-ai:engram-protocol -->", "skills at ~/.claude/skills\n<!-- /gentle-ai:engram-protocol -->")
	if _, err := x.sync(SyncOptions{Profiles: []string{"work"}}); err != nil {
		t.Fatal(err)
	}
	locked := shared + "/skills/locked"
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	rep, _ := x.sync(SyncOptions{Profiles: []string{"work"}})
	r := x.result(rep, "work")
	out := joined(r)
	if r.Status == StatusFailed {
		t.Fatalf("%v\n%s", r.Err, out)
	}
	// Backups are never pruned and the part that was not read is not in the copy
	// anyway: what was compared is unchanged, so the backup is dropped, and the
	// report does not call the linked content unchanged.
	if r.BackupID != "" || !strings.Contains(out, "no changes; backup removed") {
		t.Errorf("an unchanged sync drops its backup: %q\n%s", r.BackupID, out)
	}
	if !strings.Contains(out, "linked content could only be partly read, so whether it changed is not known; no copy kept") {
		t.Errorf("the report must say what is not known:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "-> "+shared+"/skills") && strings.Contains(line, "unchanged") {
			t.Errorf("never unchanged: %s", line)
		}
	}
	scanned := false
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "leak scan: linked content of "+x.workRoot+"/skills") && strings.Contains(line, "INCOMPLETE") {
			scanned = true
		}
	}
	if !scanned {
		t.Errorf("the leak scan must read it, with a note:\n%s", out)
	}
}
