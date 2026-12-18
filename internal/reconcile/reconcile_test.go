package reconcile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var agentAllow = []AllowEntry{
	{".agent", Skip, "link to the profile root"},
	{".agent.json", Merge, "agent state merged by the agent"},
}

func TestClassifyAgentAndSharedEntries(t *testing.T) {
	cases := []struct {
		goos, rel string
		want      Action
	}{
		{"darwin", ".agent", Skip},
		{"darwin", ".agent.json", Merge},
		{"darwin", ".config/gga/config", Discard},
		{"darwin", ".local/share/gga/lib/pr_mode.sh", Discard},
		{"darwin", "Library/Caches/Homebrew/tool-selection/git", Discard},
		{"darwin", ".npm/_logs/x.log", Discard},
		{"darwin", "Library/Application Support/go/telemetry/upload.token", Discard},
		{"darwin", "Library/Application Support/Other/x", Unknown},
		{"darwin", ".cache/tool/x", Discard},
		{"darwin", ".config/go/telemetry/x", Unknown}, // Linux only
		{"linux", ".config/go/telemetry/x", Discard},
		{"linux", "Library/Caches/x", Unknown},
		{"windows", "AppData/Local/go-build/ab/x", Discard},
		{"windows", "AppData/Roaming/go/telemetry/x", Discard},
		{"windows", "AppData/Local/Temp/x", Discard},
		{"windows", "AppData/Roaming/other/x", Unknown},
		{"windows", "AppData/Roaming/gga/config", Discard},
		{"windows", "AppData/Roaming/gga/lib/pr_mode.sh", Discard},
		{"windows", "AppData/Roaming/gga", Unknown}, // the directory name itself is not a file entry
		{"windows", "bin/gga.ps1", Discard},
		{"windows", "bin/other.ps1", Unknown},
		{"windows", "bin/gga.ps1.bak", Unknown},
		{"windows", "AppData/Roaming/opencode/auth.json", Unknown}, // credentials stay Unknown
		{"darwin", "bin/gga.ps1", Unknown},
		{"linux", "AppData/Roaming/gga/config", Unknown},
		{"darwin", ".gentle-ai/state.json", Unknown}, // GENTLE_AI_HOME must be redirected
		{"darwin", ".agent.json.bak", Unknown},
		{"darwin", ".config/other/x", Unknown},
		{"darwin", ".ssh/id_rsa", Unknown},
		{"darwin", "stray.txt", Unknown},
		{"darwin", ".config/gga", Unknown}, // the directory name itself is not a file entry
	}
	for _, c := range cases {
		allow := append(append([]AllowEntry{}, agentAllow...), SharedAllowlist(c.goos)...)
		got, reason := Classify(allow, c.rel)
		if got != c.want {
			t.Errorf("%s %s: got %v want %v", c.goos, c.rel, got, c.want)
		}
		if got != Unknown && reason == "" {
			t.Errorf("%s: allowlist entries must document a reason", c.rel)
		}
	}
	for _, goos := range []string{"darwin", "linux", "windows"} {
		for _, e := range SharedAllowlist(goos) {
			if e.Pattern == "" || e.Reason == "" {
				t.Errorf("incomplete entry %+v", e)
			}
		}
	}
}

func put(t *testing.T, p, c string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(c), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReconcileDiscardsKnownRunsMergeAndSkipsLinks(t *testing.T) {
	home := t.TempDir()
	root := t.TempDir()
	put(t, filepath.Join(root, "inside-root.txt"), "x")
	if err := os.Symlink(root, filepath.Join(home, ".agent")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	put(t, filepath.Join(home, ".config/gga/config"), "x")
	put(t, filepath.Join(home, ".agent.json"), "{}")
	merged := false
	res, err := Reconcile(home, append(agentAllow, SharedAllowlist("darwin")...), func() (string, error) { merged = true; return "merged it", nil })
	if err != nil || !merged || res.Merged != "merged it" {
		t.Fatalf("res=%+v err=%v merged=%v", res, err, merged)
	}
	if len(res.Discarded) != 1 || res.Discarded[0] != ".config/gga/config" {
		t.Errorf("discarded=%v", res.Discarded)
	}
}

func TestReconcileSkipEntryThatIsARealDirectoryIsNotWalked(t *testing.T) {
	home := t.TempDir()
	put(t, filepath.Join(home, ".agent", "deep", "f"), "x")
	if _, err := Reconcile(home, agentAllow, nil); err != nil {
		t.Fatalf("a skipped directory must not be walked: %v", err)
	}
}

func TestReconcileUnknownPathsFailNamingThemAndMergeNeverRuns(t *testing.T) {
	home := t.TempDir()
	put(t, filepath.Join(home, "zzz.txt"), "x")
	put(t, filepath.Join(home, ".ssh/id_rsa"), "SECRET")
	called := false
	_, err := Reconcile(home, agentAllow, func() (string, error) { called = true; return "", nil })
	if err == nil || !strings.Contains(err.Error(), ".ssh/id_rsa, zzz.txt") || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("err=%v", err)
	}
	if called {
		t.Error("merge must not run when something is unknown")
	}
}

func TestReconcileMergeErrorIsReturnedAndMissingHomeFails(t *testing.T) {
	home := t.TempDir()
	boom := errors.New("boom")
	if _, err := Reconcile(home, nil, func() (string, error) { return "", boom }); !errors.Is(err, boom) {
		t.Errorf("err=%v", err)
	}
	if _, err := Reconcile(filepath.Join(home, "missing"), nil, nil); err == nil {
		t.Error("walking a missing home must fail")
	}
}
