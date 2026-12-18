package opencode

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
		t.Fatal("the opencode driver must implement agents.Discoverer")
	}
	return d.Discovery(testutil.Abs("/h"), func(k string) string { return env[k] })
}

func TestDiscoveryCandidatesAndMarkers(t *testing.T) {
	h := testutil.Abs("/h")
	got := spec(t, nil)
	want := []string{filepath.Join(h, ".config", "opencode")}
	if !reflect.DeepEqual(got.Exact, want) || !reflect.DeepEqual(got.Siblings, want) {
		t.Errorf("Exact=%v Siblings=%v want %v", got.Exact, got.Siblings, want)
	}
	for _, m := range []string{"opencode.json", "opencode.jsonc", "tui.json", "AGENTS.md", ".gentle-ai-default-agent.json"} {
		if !slices.Contains(got.Markers, m) {
			t.Errorf("markers %v lack %s", got.Markers, m)
		}
	}
}

func TestDiscoveryAddsAnAbsoluteXDGConfigHomeOnly(t *testing.T) {
	h, x := testutil.Abs("/h"), testutil.Abs("/xdg")
	got := spec(t, map[string]string{"XDG_CONFIG_HOME": x})
	want := []string{filepath.Join(h, ".config", "opencode"), filepath.Join(x, "opencode")}
	if !reflect.DeepEqual(got.Exact, want) || !reflect.DeepEqual(got.Siblings, want) {
		t.Errorf("Exact=%v Siblings=%v want %v", got.Exact, got.Siblings, want)
	}
	for _, v := range []string{"", "rel/xdg"} {
		if got := spec(t, map[string]string{"XDG_CONFIG_HOME": v}); len(got.Exact) != 1 {
			t.Errorf("XDG_CONFIG_HOME=%q must be ignored, Exact=%v", v, got.Exact)
		}
	}
}
