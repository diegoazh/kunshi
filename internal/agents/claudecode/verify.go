package claudecode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/jsonedit"
)

// guardedKeys must not change in settings.json unless gentle-ai changed them.
var guardedKeys = []string{"enabledPlugins", "hooks", "permissions"}

// Verify checks that settings.json and .claude.json are valid JSON and reports
// guarded settings keys that changed.
func (r *rules) Verify(rc agents.RuleCtx) ([]string, error) {
	var lines []string
	settings, err := readJSON(settingsPath(rc.Profile))
	if err != nil {
		return lines, fmt.Errorf("settings.json: %w", err)
	}
	if _, err := readJSON(stateJSON(rc.Profile)); err != nil {
		return lines, fmt.Errorf(".claude.json: %w", err)
	}
	if rc.Manifest == nil {
		return lines, nil
	}
	if old, ok, err := rc.Manifest.Blob(rc.StateDir, settingsPath(rc.Profile)); err == nil && ok && settings != nil {
		for _, k := range guardedKeys {
			a, aok, _ := jsonedit.Get(old, k)
			b, bok, _ := jsonedit.Get(settings, k)
			if aok != bok || !bytes.Equal(compact(a), compact(b)) {
				lines = append(lines, fmt.Sprintf("verify: settings.json %s changed by gentle-ai (reported, not an error)", k))
			}
		}
	}
	return lines, nil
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

func compact(b []byte) []byte {
	var buf bytes.Buffer
	if err := json.Compact(&buf, b); err != nil {
		return b
	}
	return buf.Bytes()
}
