package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/config"
)

func TestSyncAndStatusRefuseAConfigWithoutProfiles(t *testing.T) {
	x := newFx(t)
	if err := os.WriteFile(x.cfg, []byte("gentle_ai: "+x.dir+"/bin/gentle-ai\nprofiles: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range [][]string{{"sync", "--config", x.cfg}, {"sync", "--dry-run", "--config", x.cfg}, {"status", "--config", x.cfg}} {
		code, out, errOut := x.run(cmd...)
		if code != ExitError || out != "" || !strings.Contains(errOut, "no profiles configured; add one with `kunshi profile discover` or `kunshi profile add NAME --root PATH`") {
			t.Errorf("%v: code=%d out=%q err=%q", cmd, code, out, errOut)
		}
	}
	// restore and accept name a profile, which cannot exist.
	for _, cmd := range [][]string{{"accept", "--profile", "x", "--config", x.cfg}, {"restore", "--profile", "x", "--backup", "b", "--config", x.cfg}} {
		if code, _, errOut := x.run(cmd...); code != ExitError || !strings.Contains(errOut, `unknown profile "x"`) {
			t.Errorf("%v: code=%d err=%q", cmd, code, errOut)
		}
	}
}

// The same guidance everywhere: list, init, sync and status print exactly
// config.ErrNoProfiles, and it names the full add command.
func TestEveryNoProfilesMessageIsTheSharedOne(t *testing.T) {
	want := config.ErrNoProfiles.Error()
	if !strings.Contains(want, "`kunshi profile add NAME --root PATH`") {
		t.Fatalf("the shared message is not the helpful one: %q", want)
	}
	x := newFx(t)
	if err := os.WriteFile(x.cfg, []byte("gentle_ai: "+x.dir+"/bin/gentle-ai\nprofiles: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := x.run("profile", "list", "--config", x.cfg); code != ExitOK || strings.TrimSpace(out) != want {
		t.Errorf("list: code=%d out=%q", code, out)
	}
	if code, _, errOut := x.run("sync", "--config", x.cfg); code != ExitError || !strings.Contains(errOut, want) {
		t.Errorf("sync: code=%d err=%q", code, errOut)
	}
	if code, _, errOut := x.run("status", "--config", x.cfg); code != ExitError || !strings.Contains(errOut, want) {
		t.Errorf("status: code=%d err=%q", code, errOut)
	}
	if err := os.RemoveAll(filepath.Join(x.home, ".claude")); err != nil {
		t.Fatal(err)
	}
	fresh := x.newCfg()
	code, out, errOut := x.run("init", "--yes", "--gentle-ai", x.dir+"/bin/gentle-ai", "--config", fresh)
	if code != ExitOK || !strings.HasSuffix(strings.TrimSpace(out), want) {
		t.Errorf("init: code=%d out=%q err=%q", code, out, errOut)
	}
}
