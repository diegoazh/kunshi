package claudecode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/jsonedit"
)

// outside merges the mcpServers gentle-ai wrote to the temporary HOME's
// .claude.json into the profile's own .claude.json. Nothing else in that file
// is ever touched: it holds sessions and OAuth state. Errors name keys, never
// values.
type outside struct {
	dest string
	seed []byte
}

// Seed copies the profile's .claude.json into the temporary HOME.
func (o *outside) Seed(tempHome string) error {
	data, err := os.ReadFile(o.dest)
	if errors.Is(err, fs.ErrNotExist) {
		o.seed = nil
		return nil
	}
	if err != nil {
		return err
	}
	o.seed = data
	return os.WriteFile(filepath.Join(tempHome, stateFile), data, 0o600)
}

// Merge applies the server changes the run made to the temporary copy.
func (o *outside) Merge(tempHome string) (string, []agents.Notice, error) {
	const unchanged = "mcpServers unchanged"
	after, err := os.ReadFile(filepath.Join(tempHome, stateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return unchanged, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	added, changed, removed, other, err := mergeMCP(o.seed, after, o.dest)
	var notices []agents.Notice
	if len(other) > 0 {
		keys := strings.Join(other, ", ")
		notices = append(notices, agents.Notice{Kind: agents.NoticeOutsideState, Subject: keys, Text: ".claude.json: gentle-ai changed top-level keys other than mcpServers; they were not merged, to protect your state: " + keys})
	}
	parts := serverChanges(added, changed, removed)
	var lk *linkedDestError
	if errors.As(err, &lk) {
		text := fmt.Sprintf("mcpServers changes NOT merged (%s): .claude.json is a symlink to %s (this tool never replaces a link with a regular file); merge them by hand if needed", strings.Join(parts, "; "), lk.target)
		return text, append(notices, agents.Notice{Kind: agents.NoticeLinked, Subject: ".claude.json", Text: text}), nil
	}
	if err != nil {
		return "", nil, err
	}
	if len(parts) == 0 {
		return unchanged, notices, nil
	}
	return "merged mcpServers (" + strings.Join(parts, "; ") + ")", notices, nil
}

// serverChanges lists what a run did to the servers, by name only: "added a, b",
// "changed c", "removed d".
func serverChanges(added, changed, removed []string) []string {
	var parts []string
	for _, x := range []struct {
		verb  string
		names []string
	}{{"added", added}, {"changed", changed}, {"removed", removed}} {
		if len(x.names) > 0 {
			parts = append(parts, x.verb+" "+strings.Join(x.names, ", "))
		}
	}
	return parts
}

func parseTop(data []byte) (map[string]json.RawMessage, error) {
	if data == nil {
		return map[string]json.RawMessage{}, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, errors.New(".claude.json is not a valid JSON object")
	}
	return m, nil
}

func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

func mergeMCP(seed, after []byte, dest string) (added, changed, removed, other []string, err error) {
	before, err := parseTop(seed)
	if err != nil {
		return
	}
	now, err := parseTop(after)
	if err != nil {
		return
	}
	for k, v := range now {
		if b, ok := before[k]; k != "mcpServers" && (!ok || !sameJSON(b, v)) {
			other = append(other, fmt.Sprintf("%q", k))
		}
	}
	for k := range before {
		if _, ok := now[k]; !ok && k != "mcpServers" {
			other = append(other, fmt.Sprintf("%q", k))
		}
	}
	sort.Strings(other)

	oldS, newS := servers(before), servers(now)
	for _, k := range sortedKeys(newS) {
		switch o, ok := oldS[k]; {
		case !ok:
			added = append(added, k)
		case !sameJSON(o, newS[k]):
			changed = append(changed, k)
		}
	}
	for _, k := range sortedKeys(oldS) {
		if _, ok := newS[k]; !ok {
			removed = append(removed, k)
		}
	}
	if len(added)+len(changed)+len(removed) == 0 {
		return
	}

	if target, linked := fsutil.LinkTarget(dest); linked {
		err = &linkedDestError{target}
		return
	}
	cur, err := os.ReadFile(dest)
	if errors.Is(err, fs.ErrNotExist) {
		cur, err = []byte("{}\n"), nil
	} else if err != nil {
		return
	}
	if raw, ok, gerr := jsonedit.Get(cur, "mcpServers"); gerr != nil {
		err = gerr
		return
	} else if !ok {
		if cur, err = jsonedit.Set(cur, nil, "mcpServers", []byte("{}")); err != nil {
			return
		}
	} else if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		err = errors.New(".claude.json: mcpServers is not an object")
		return
	}
	for _, k := range append(append([]string{}, added...), changed...) {
		var raw []byte
		if raw, _, err = jsonedit.Get(after, "mcpServers", k); err != nil {
			return
		}
		if cur, err = jsonedit.Set(cur, []string{"mcpServers"}, k, raw); err != nil {
			return
		}
	}
	for _, k := range removed {
		if cur, err = jsonedit.Delete(cur, []string{"mcpServers"}, k); err != nil {
			return
		}
	}
	err = fsutil.WriteFileAtomic(dest, cur, 0o600)
	return
}

// linkedDestError reports that the profile's .claude.json is a symlink, which
// is never replaced by a regular file.
type linkedDestError struct{ target string }

func (e *linkedDestError) Error() string { return ".claude.json is a symlink to " + e.target }

func servers(top map[string]json.RawMessage) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	if raw, ok := top["mcpServers"]; ok {
		_ = json.Unmarshal(raw, &m)
	}
	return m
}

func sortedKeys(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
