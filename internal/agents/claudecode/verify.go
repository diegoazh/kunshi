package claudecode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/jsonedit"
)

// guardedKeys must not change in settings.json unless gentle-ai changed them.
var guardedKeys = []string{"enabledPlugins", "hooks", "permissions"}

// Verify checks that settings.json and .claude.json are valid JSON and reports
// guarded settings keys that changed.
func (r *rules) Verify(rc agents.RuleCtx) (agents.Outcome, error) {
	var out agents.Outcome
	settings, err := readJSON(settingsPath(rc.Profile))
	if err != nil {
		return out, fmt.Errorf("settings.json: %w", err)
	}
	if _, err := readJSON(stateJSON(rc.Profile)); err != nil {
		return out, fmt.Errorf(".claude.json: %w", err)
	}
	if rc.Manifest == nil {
		return out, nil
	}
	if old, ok, err := rc.Manifest.Blob(rc.StateDir, settingsPath(rc.Profile)); err == nil && ok && settings != nil {
		for _, k := range guardedKeys {
			a, aok, _ := jsonedit.Get(old, k)
			b, bok, _ := jsonedit.Get(settings, k)
			if aok != bok || !sameValue(a, b) {
				out.Notices = append(out.Notices, agents.Notice{Kind: agents.NoticeSetting, Subject: k, Text: fmt.Sprintf("settings.json %s was changed by gentle-ai", k)})
			}
		}
	}
	return out, nil
}

// readJSON returns nil, nil for a missing file and an error for invalid JSON.
func readJSON(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := jsonedit.Keys(data); err != nil {
		return nil, fmt.Errorf("not a valid JSON object")
	}
	return data, nil
}

// sameValue compares two JSON values by what they say: object key order and
// layout are ignored, array order and the spelling of numbers are kept.
func sameValue(a, b []byte) bool {
	decode := func(data []byte) (v any, ok bool) {
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		return v, len(data) == 0 || d.Decode(&v) == nil
	}
	x, xok := decode(a)
	y, yok := decode(b)
	return xok && yok && reflect.DeepEqual(x, y)
}
