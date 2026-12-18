package claudecode

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
	"sort"

	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/jsonedit"
)

// Duplicate is an MCP server also provided by an enabled plugin.
type Duplicate struct {
	Server string
	Plugin string
}

// FindMCPDuplicates reads settings.json (enabledPlugins) and .claude.json
// (top-level mcpServers) and lists servers duplicated by an enabled plugin,
// sorted by server name. Missing files mean nothing to report. Only names are
// returned or put in errors: .claude.json holds secrets.
func FindMCPDuplicates(settingsPath, claudeJSONPath string, mapping map[string]string) ([]Duplicate, error) {
	settings, err := readOptional(settingsPath)
	if err != nil || settings == nil {
		return nil, err
	}
	raw, ok, err := jsonedit.Get(settings, "enabledPlugins")
	if err != nil || !ok {
		return nil, err
	}
	var plugins map[string]any
	if err := json.Unmarshal(raw, &plugins); err != nil {
		return nil, errors.New("settings.json: enabledPlugins is not an object")
	}
	claude, err := readOptional(claudeJSONPath)
	if err != nil || claude == nil {
		return nil, err
	}
	servers, err := jsonedit.Keys(claude, "mcpServers")
	if err != nil {
		return nil, err
	}
	var out []Duplicate
	for _, s := range servers {
		if plugin, ok := mapping[s]; ok && plugins[plugin] == true {
			out = append(out, Duplicate{Server: s, Plugin: plugin})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Server < out[j].Server })
	return out, nil
}

// RemoveMCPServers deletes the named mcpServers keys from .claude.json,
// leaving every other byte untouched. Missing keys and files are ignored.
func RemoveMCPServers(claudeJSONPath string, servers []string) error {
	data, err := readOptional(claudeJSONPath)
	if err != nil || data == nil || len(servers) == 0 {
		return err
	}
	present, err := jsonedit.Keys(data, "mcpServers")
	if err != nil {
		return err
	}
	out := data
	for _, s := range servers {
		if !slices.Contains(present, s) {
			continue
		}
		if out, err = jsonedit.Delete(out, []string{"mcpServers"}, s); err != nil {
			return err
		}
	}
	if string(out) == string(data) {
		return nil
	}
	return fsutil.WriteFileAtomic(claudeJSONPath, out, 0o600)
}

// readOptional returns nil, nil when the file does not exist.
func readOptional(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}
