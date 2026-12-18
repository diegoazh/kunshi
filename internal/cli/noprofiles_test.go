package cli

import (
	"os"
	"strings"
	"testing"
)

func TestSyncAndStatusRefuseAConfigWithoutProfiles(t *testing.T) {
	x := newFx(t)
	if err := os.WriteFile(x.cfg, []byte("gentle_ai: "+x.dir+"/bin/gentle-ai\nprofiles: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range [][]string{{"sync", "--config", x.cfg}, {"sync", "--dry-run", "--config", x.cfg}, {"status", "--config", x.cfg}} {
		code, out, errOut := x.run(cmd...)
		if code != ExitError || out != "" || !strings.Contains(errOut, "no profiles configured; add one with `kunshi profile discover` or `kunshi profile add`") {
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
