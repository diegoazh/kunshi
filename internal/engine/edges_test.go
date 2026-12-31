package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
)

func TestVerifyFailsOnBadMarkersADamagedBackupAndBadAgentFiles(t *testing.T) {
	x := newT(t)
	p := x.cfg.Profiles[1]
	pa := x.env.pathsOf(p)
	wr(t, pa.instr, "ok\n")
	m, err := backup.Create(x.state, p.Name, x.env.now(), pa.targets(), "v")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verify(x.env, m, pa, p); err != nil {
		t.Fatalf("clean: %v", err)
	}
	wr(t, pa.root+"/settings.json", "{not json")
	if _, err := verify(x.env, m, pa, p); err == nil {
		t.Error("invalid settings.json")
	}
	removeAll(t, pa.root+"/settings.json")
	wr(t, pa.instr, "<!-- acme:core -->\nnever closed\n")
	if _, err := verify(x.env, m, pa, p); err == nil || !strings.Contains(err.Error(), "CLAUDE.md") {
		t.Errorf("markers: %v", err)
	}
	wr(t, pa.instr, "ok\n")
	removeAll(t, filepath.Join(x.state, "backups", p.Name, m.ID, "files"))
	if _, err := verify(x.env, m, pa, p); err == nil {
		t.Error("damaged backup")
	}
}

func TestAcceptRecordsEachNewTextLineOnce(t *testing.T) {
	x := newT(t)
	text := strings.Replace(x.yamlText, "        first_block: acme:core\n", "        first_block: acme:core\n        accepted_text: [already]\n", 1)
	x.useConfig(text)
	wr(t, lastSyncPath(x.env, "personal"), `{"status":"ok","notices":[{"profile":"personal","kind":"`+agents.NoticeText+`","subject":"already\nfresh"},{"profile":"personal","kind":"`+agents.NoticeText+`","subject":"fresh"}]}`)
	wr(t, x.personalRoot+"/CLAUDE.md", "<!-- acme:core -->\nx\n<!-- /acme:core -->\n")
	cfg := x.writeConfig()
	res, err := Accept(x.env, cfg, "personal")
	if err != nil {
		t.Fatalf("%v\n%s", err, joined(res))
	}
	got := rd(t, cfg)
	if strings.Count(got, "fresh") != 1 || strings.Count(got, "already") != 1 {
		t.Errorf("config:\n%s", got)
	}
}

func TestAnOldPendingRecordThatCannotBeRemovedIsAnError(t *testing.T) {
	x := newT(t)
	p := x.cfg.Profiles[1]
	rc := ruleCtx{env: x.env, p: p, pa: x.env.pathsOf(p), write: true}
	wr(t, x.workRoot+"/CLAUDE.md", "<!-- acme:core -->\nx\n<!-- /acme:core -->\n")
	if err := os.MkdirAll(filepath.Join(rc.legacyPendingPath(), "in"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := rc.apply(); err == nil {
		t.Error("want an error")
	}
}
