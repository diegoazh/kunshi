package codex

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/testutil"
)

func spec(t *testing.T, env map[string]string) agents.DiscoverySpec {
	t.Helper()
	d, ok := New().(agents.Discoverer)
	if !ok {
		t.Fatal("the codex driver must implement agents.Discoverer")
	}
	return d.Discovery(testutil.Abs("/h"), func(k string) string { return env[k] })
}

func TestDiscoveryCandidatesAndMarkers(t *testing.T) {
	h := testutil.Abs("/h")
	got := spec(t, nil)
	if want := []string{filepath.Join(h, ".codex")}; !reflect.DeepEqual(got.Exact, want) || !reflect.DeepEqual(got.Siblings, want) {
		t.Errorf("Exact=%v Siblings=%v want %v", got.Exact, got.Siblings, want)
	}
	for _, m := range []string{"config.toml", "auth.json", "hooks.json", "AGENTS.md", "sessions"} {
		if !slices.Contains(got.Markers, m) {
			t.Errorf("markers %v lack %s", got.Markers, m)
		}
	}
}

func TestDiscoveryAddsAnAbsoluteCodexHomeOnly(t *testing.T) {
	h, abs := testutil.Abs("/h"), testutil.Abs("/elsewhere/cx")
	if got := spec(t, map[string]string{"CODEX_HOME": abs}); !reflect.DeepEqual(got.Exact, []string{filepath.Join(h, ".codex"), abs}) {
		t.Errorf("Exact=%v", got.Exact)
	}
	for _, v := range []string{"", "rel/cx"} {
		if got := spec(t, map[string]string{"CODEX_HOME": v}); len(got.Exact) != 1 {
			t.Errorf("CODEX_HOME=%q must be ignored, Exact=%v", v, got.Exact)
		}
	}
}
