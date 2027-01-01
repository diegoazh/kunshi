package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/engine"
)

func TestShortReportKeepsOnlyWarningNotesAndSaysWhenNoBackupWasTaken(t *testing.T) {
	var out bytes.Buffer
	printReport(&out, &engine.SyncReport{GentleAIVersion: "v", Notes: []string{"a note", "warning: careful"}, Results: []engine.ProfileResult{{Name: "p", Status: engine.StatusFailed, Err: errors.New("no root")}}}, false, false, engine.Found{})
	got := out.String()
	for _, want := range []string{"warning: careful", "no backup was taken"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "a note") {
		t.Errorf("other notes are for --verbose:\n%s", got)
	}
}

func TestStatusSaysThatNoticesWereSummarized(t *testing.T) {
	x := newFx(t)
	n := `{"kind":"native_review_heading","subject":"H","text":"t"}`
	p := filepath.Join(x.dir, "state", "last-sync", "personal.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"status":"ok","notices":[`+strings.Repeat(n+",", 3)+n+`]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, out, _ := x.run("status", "--config", x.cfg)
	if !strings.Contains(out, "lists every item") {
		t.Errorf("out:\n%s", out)
	}
}
