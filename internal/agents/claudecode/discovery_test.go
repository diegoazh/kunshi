package claudecode

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/testutil"
)

func spec(t *testing.T, env map[string]string) agents.DiscoverySpec {
	t.Helper()
	d, ok := New().(agents.Discoverer)
	if !ok {
		t.Fatal("the claude-code driver must implement agents.Discoverer")
	}
	return d.Discovery(filepath.Join(testutil.Abs("/h")), func(k string) string { return env[k] })
}

func TestDiscoveryCandidatesAndMarkers(t *testing.T) {
	h := testutil.Abs("/h")
	got := spec(t, nil)
	if want := []string{filepath.Join(h, ".claude")}; !reflect.DeepEqual(got.Exact, want) {
		t.Errorf("Exact=%v want %v", got.Exact, want)
	}
	if want := []string{filepath.Join(h, ".claude")}; !reflect.DeepEqual(got.Siblings, want) {
		t.Errorf("Siblings=%v want %v", got.Siblings, want)
	}
	for _, m := range []string{"CLAUDE.md", "settings.json", ".claude.json"} {
		found := false
		for _, g := range got.Markers {
			found = found || g == m
		}
		if !found {
			t.Errorf("markers %v lack %s", got.Markers, m)
		}
	}
}

func TestDiscoveryAddsAnAbsoluteClaudeConfigDirOnly(t *testing.T) {
	h, abs := testutil.Abs("/h"), testutil.Abs("/elsewhere/cc")
	got := spec(t, map[string]string{"CLAUDE_CONFIG_DIR": abs})
	if want := []string{filepath.Join(h, ".claude"), abs}; !reflect.DeepEqual(got.Exact, want) {
		t.Errorf("Exact=%v want %v", got.Exact, want)
	}
	for _, v := range []string{"", "relative/cc", "  "} {
		if got := spec(t, map[string]string{"CLAUDE_CONFIG_DIR": v}); len(got.Exact) != 1 {
			t.Errorf("CLAUDE_CONFIG_DIR=%q must be ignored, Exact=%v", v, got.Exact)
		}
	}
}
