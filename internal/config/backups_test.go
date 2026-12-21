package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/testutil"
)

func TestBackupsDefaultsWhenTheBlockIsMissing(t *testing.T) {
	c, err := Parse([]byte(valid), home)
	if err != nil {
		t.Fatal(err)
	}
	p := c.Profiles[0]
	if !p.AutoPrune() || p.KeepBackups() != 10 || p.HasBackupsBlock() {
		t.Errorf("auto=%v keep=%d has=%v", p.AutoPrune(), p.KeepBackups(), p.HasBackupsBlock())
	}
}

func TestBackupsBlockIsReadPerProfile(t *testing.T) {
	text := testutil.YAML("gentle_ai: /bin/ga\nprofiles:\n  - name: a\n    root: /r/a\n    backups: {auto_prune: false, keep: 3}\n  - name: b\n    root: /r/b\n    backups:\n      keep: 7\n  - name: c\n    root: /r/c\n    backups: {auto_prune: true}\n")
	c, err := Parse([]byte(text), home)
	if err != nil {
		t.Fatal(err)
	}
	a, b, cc := c.Profiles[0], c.Profiles[1], c.Profiles[2]
	if a.AutoPrune() || a.KeepBackups() != 3 || !a.HasBackupsBlock() {
		t.Errorf("a: %v %d", a.AutoPrune(), a.KeepBackups())
	}
	if !b.AutoPrune() || b.KeepBackups() != 7 {
		t.Errorf("b: %v %d", b.AutoPrune(), b.KeepBackups())
	}
	if !cc.AutoPrune() || cc.KeepBackups() != 10 {
		t.Errorf("c: %v %d", cc.AutoPrune(), cc.KeepBackups())
	}
}

func TestBackupsKeepBelowOneIsRejectedNamingTheProfile(t *testing.T) {
	for _, keep := range []string{"0", "-3"} {
		text := testutil.YAML("gentle_ai: /bin/ga\nprofiles:\n  - name: work\n    root: /r/a\n    backups: {keep: " + keep + "}\n")
		_, err := Parse([]byte(text), home)
		if err == nil || !strings.Contains(err.Error(), `profile "work"`) || !strings.Contains(err.Error(), "backups.keep") || !strings.Contains(err.Error(), ">= 1") {
			t.Errorf("keep %s: err=%v", keep, err)
		}
	}
}

func TestBackupsRejectsUnknownKeysAndNonIntegers(t *testing.T) {
	for _, body := range []string{"{prune: true}", "{keep: lots}", "{keep: 2.5}", "{auto_prune: maybe}"} {
		text := testutil.YAML("gentle_ai: /bin/ga\nprofiles:\n  - name: a\n    root: /r/a\n    backups: " + body + "\n")
		if _, err := Parse([]byte(text), home); err == nil {
			t.Errorf("%s accepted", body)
		}
	}
}

const noBackups = `# top comment
gentle_ai: /bin/ga
profiles:
  # first
  - name: a
    root: /r/a
  - name: b
    root: /r/b
    backups:
      keep: 4
  - name: c
    root: /r/c   # trailing
`

func TestEnsureBackupsAddsOnlyMissingBlocksKeepingComments(t *testing.T) {
	p := write(t, testutil.YAML(noBackups))
	added, err := EnsureBackups(p, h)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(added, ",") != "a,c" {
		t.Errorf("added=%v", added)
	}
	raw := read(t, p)
	for _, w := range []string{"# top comment", "# first", "# trailing", "    backups:\n      auto_prune: true\n      keep: 10\n", "      keep: 4\n"} {
		if !strings.Contains(raw, w) {
			t.Errorf("%q missing:\n%s", w, raw)
		}
	}
	if strings.Count(raw, "backups:") != 3 || strings.Contains(raw, "keep: 4\n      auto_prune") {
		t.Errorf("existing block was touched:\n%s", raw)
	}
	c, err := Load(p, h)
	if err != nil || !c.Profiles[0].HasBackupsBlock() || c.Profiles[1].KeepBackups() != 4 {
		t.Fatalf("err=%v", err)
	}
	if again, err := EnsureBackups(p, h); err != nil || len(again) != 0 {
		t.Errorf("second call: %v %v", again, err)
	}
}

func TestEnsureBackupsReportsAnUnwritableFileAndLeavesIt(t *testing.T) {
	if _, err := EnsureBackups(filepath.Join(t.TempDir(), "none.yaml"), h); err == nil {
		t.Error("missing file accepted")
	}
	p := write(t, testutil.YAML("gentle_ai: /bin/ga\nprofiles: []\n"))
	if added, err := EnsureBackups(p, h); err != nil || added != nil {
		t.Errorf("no profiles: %v %v", added, err)
	}
	bad := write(t, "- just\n- a list\n")
	if _, err := EnsureBackups(bad, h); err == nil {
		t.Error("non-mapping accepted")
	}
}

func TestNewProfilesAreWrittenWithTheBackupsDefaults(t *testing.T) {
	p := write(t, testutil.YAML("gentle_ai: /bin/ga\nprofiles: []\n"))
	if _, err := AddProfiles(p, h, []NewProfile{{Name: "a", Root: filepath.Join(h, ".alpha")}}); err != nil {
		t.Fatal(err)
	}
	raw := read(t, p)
	if !strings.Contains(raw, "    backups:\n      auto_prune: true\n      keep: 10\n") {
		t.Errorf("add:\n%s", raw)
	}
	np := filepath.Join(t.TempDir(), "c.yaml")
	if _, err := Create(np, h, testutil.Abs("/bin/ga"), []NewProfile{{Name: "a", Root: filepath.Join(h, ".alpha")}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(np)
	if !strings.Contains(string(b), "backups:\n      auto_prune: true\n      keep: 10\n") {
		t.Errorf("create:\n%s", b)
	}
}

func TestEnsureBackupsFillsAnEmptyBlockAndIgnoresAMissingProfilesKey(t *testing.T) {
	p := write(t, testutil.YAML("gentle_ai: /bin/ga\nprofiles:\n  - name: a\n    root: /r/a\n    backups:\n"))
	added, err := EnsureBackups(p, h)
	if err != nil || strings.Join(added, ",") != "a" {
		t.Fatalf("%v %v", added, err)
	}
	if raw := read(t, p); strings.Count(raw, "backups:") != 1 || !strings.Contains(raw, "auto_prune: true") {
		t.Errorf("%s", raw)
	}
	none := write(t, testutil.YAML("gentle_ai: /bin/ga\n"))
	if added, err := EnsureBackups(none, h); err != nil || added != nil {
		t.Errorf("%v %v", added, err)
	}
	notMap := write(t, testutil.YAML("gentle_ai: /bin/ga\nprofiles: [oops]\n"))
	if added, err := EnsureBackups(notMap, h); err != nil || added != nil {
		t.Errorf("%v %v", added, err)
	}
	if raw := read(t, notMap); !strings.Contains(raw, "[oops]") || strings.Contains(raw, "backups") {
		t.Errorf("the file was rewritten: %s", raw)
	}
}

func TestBackupsKeepTooBigForAnIntegerIsRejected(t *testing.T) {
	text := testutil.YAML("gentle_ai: /bin/ga\nprofiles:\n  - name: a\n    root: /r/a\n    backups: {keep: 99999999999999999999}\n")
	if _, err := Parse([]byte(text), home); err == nil {
		t.Error("accepted")
	}
}
