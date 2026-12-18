package claudecode

import (
	"reflect"
	"strings"
	"testing"
)

const claudeJSON = `{
  "oauthAccount": {"emailAddress": "x@example.invalid"},
  "mcpServers": {
    "engram": {"command": "engram", "env": {"API_TOKEN": "SECRET-VALUE"}},
    "keep-me": {"command": "keep"}
  },
  "projects": {"/p": {"mcpServers": {"engram": {}}}}
}
`

var mapping = map[string]string{"engram": "engram@engram"}

func TestFindMCPDuplicates(t *testing.T) {
	dir := t.TempDir()
	settings := write(t, dir, "settings.json", `{"enabledPlugins": {"engram@engram": true, "other@x": false}}`, 0o600)
	cj := write(t, dir, ".claude.json", claudeJSON, 0o600)
	got, err := FindMCPDuplicates(settings, cj, mapping)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []Duplicate{{Server: "engram", Plugin: "engram@engram"}}) {
		t.Fatalf("got %+v", got)
	}
}

func TestFindMCPDuplicatesNoneWhenPluginDisabledOrMissing(t *testing.T) {
	dir := t.TempDir()
	cj := write(t, dir, ".claude.json", claudeJSON, 0o600)
	disabled := write(t, dir, "s1.json", `{"enabledPlugins": {"engram@engram": false}}`, 0o600)
	noPlugins := write(t, dir, "s2.json", `{}`, 0o600)
	for name, s := range map[string]string{"disabled": disabled, "no enabledPlugins": noPlugins, "missing settings": dir + "/nope.json"} {
		got, err := FindMCPDuplicates(s, cj, mapping)
		if err != nil || len(got) != 0 {
			t.Errorf("%s: got %+v err=%v", name, got, err)
		}
	}
	got, err := FindMCPDuplicates(disabled, dir+"/missing.json", mapping)
	if err != nil || len(got) != 0 {
		t.Errorf("missing .claude.json: %+v %v", got, err)
	}
}

func TestFindMCPDuplicatesSortedAndSkipsAbsentServers(t *testing.T) {
	dir := t.TempDir()
	settings := write(t, dir, "s.json", `{"enabledPlugins": {"b@x": true, "a@x": true, "c@x": true}}`, 0o600)
	cj := write(t, dir, ".claude.json", `{"mcpServers": {"b": {}, "a": {}}}`, 0o600)
	got, err := FindMCPDuplicates(settings, cj, map[string]string{"b": "b@x", "a": "a@x", "c": "c@x"})
	if err != nil || !reflect.DeepEqual(got, []Duplicate{{"a", "a@x"}, {"b", "b@x"}}) {
		t.Fatalf("got %+v err=%v", got, err)
	}
}

func TestFindMCPDuplicatesErrorsNeverLeakValues(t *testing.T) {
	dir := t.TempDir()
	settings := write(t, dir, "s.json", `{"enabledPlugins": {"engram@engram": true}}`, 0o600)
	bad := write(t, dir, ".claude.json", `{"token": "SECRET-VALUE", "mcpServers": `, 0o600)
	_, err := FindMCPDuplicates(settings, bad, mapping)
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("error leaks content: %v", err)
	}
	if _, err := FindMCPDuplicates(write(t, dir, "bad-s.json", `[`, 0o600), bad, mapping); err == nil {
		t.Fatal("invalid settings.json must be an error")
	}
}

func TestRemoveMCPServersTouchesOnlyNamedKeys(t *testing.T) {
	dir := t.TempDir()
	cj := write(t, dir, ".claude.json", claudeJSON, 0o600)
	if err := RemoveMCPServers(cj, []string{"engram", "not-there"}); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(claudeJSON, `    "engram": {"command": "engram", "env": {"API_TOKEN": "SECRET-VALUE"}},
`, "", 1)
	if got := read(t, cj); got != want {
		t.Fatalf("got:\n%s", got)
	}
}

func TestRemoveMCPServersNoopCases(t *testing.T) {
	dir := t.TempDir()
	if err := RemoveMCPServers(dir+"/missing.json", []string{"engram"}); err != nil {
		t.Fatalf("missing file: %v", err)
	}
	cj := write(t, dir, ".claude.json", `{"a": 1}`, 0o600)
	if err := RemoveMCPServers(cj, nil); err != nil || read(t, cj) != `{"a": 1}` {
		t.Fatalf("no servers: err=%v", err)
	}
	if err := RemoveMCPServers(cj, []string{"engram"}); err != nil || read(t, cj) != `{"a": 1}` {
		t.Fatalf("no mcpServers: err=%v", err)
	}
	bad := write(t, dir, "bad.json", `{"mcpServers": {`, 0o600)
	if err := RemoveMCPServers(bad, []string{"x"}); err == nil {
		t.Fatal("invalid JSON must be an error")
	}
}
