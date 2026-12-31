// Package claudecode is the Claude Code driver. It owns everything specific to
// Claude Code: the default root (~/.claude), the temporary-HOME layout (gentle-ai
// ignores CLAUDE_CONFIG_DIR and always writes $HOME/.claude), the MCP state kept
// in ~/.claude.json outside the root, the CLAUDE.md instruction file and the
// Claude-only post-rules (output_style, native_review, the MCP plugin-duplicate
// guard).
package claudecode

import (
	"path/filepath"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/link"
	"github.com/diegoazh/kunshi/internal/reconcile"
)

// ID is the agent id of Claude Code.
const ID = "claude-code"

const (
	stateFile = ".claude.json"
	home      = ".claude"
)

// managedDirs are the root directories a run may touch.
var managedDirs = []string{"output-styles", "skills", "agents", "commands", "gentle-ai", "themes"}

type driver struct{}

// New returns the Claude Code driver.
func New() agents.Driver { return driver{} }

func (driver) ID() string { return ID }

func (driver) DefaultRoot(h string) string { return filepath.Join(h, home) }

// StockRoot ignores CLAUDE_CONFIG_DIR: gentle-ai always writes $HOME/.claude.
func (driver) StockRoot(h string, _ func(string) string) string { return filepath.Join(h, home) }

func (driver) EnvDrop() []string { return []string{"CLAUDE_CONFIG_DIR"} }

func (driver) InstructionFile() string  { return "CLAUDE.md" }
func (driver) InstructionAlias() string { return "claude_md" }
func (driver) ConfigRootRel() string    { return home }
func (driver) RootNoise() []string      { return nil }
func (driver) GlobalKeys() []string     { return []string{"mcp_plugin_map"} }

// Isolate links <tempHome>/.claude to the profile root.
func (driver) Isolate(p agents.Profile, tempHome string) (agents.Layout, error) {
	if err := link.Dir(p.Root, filepath.Join(tempHome, home)); err != nil {
		return agents.Layout{}, err
	}
	return agents.Layout{Skip: []string{home}}, nil
}

// stateJSON is the file holding the MCP servers: ~/.claude.json for the
// default profile, <root>/.claude.json for an extra one.
func stateJSON(p agents.Profile) string {
	if p.Default {
		return filepath.Join(p.Home, stateFile)
	}
	return filepath.Join(p.Root, stateFile)
}

func (driver) Outside(p agents.Profile) agents.Outside {
	if p.Default {
		return nil
	}
	return &outside{dest: stateJSON(p)}
}

func (driver) Targets(p agents.Profile) []backup.Target {
	t := []backup.Target{{Path: filepath.Join(p.Root, "CLAUDE.md")}, {Path: filepath.Join(p.Root, "settings.json")}}
	for _, d := range managedDirs {
		t = append(t, backup.Target{Path: filepath.Join(p.Root, d), Dir: true})
	}
	return append(t, backup.Target{Path: stateJSON(p)})
}

func (driver) Allowlist(string) []reconcile.AllowEntry {
	return []reconcile.AllowEntry{
		{Pattern: home, Action: reconcile.Skip, Reason: "link to the profile root; its contents are the sync target, not a stray write"},
		{Pattern: stateFile, Action: reconcile.Merge, Reason: "gentle-ai writes MCP servers to ~/.claude.json; only mcpServers is merged into <root>/.claude.json"},
	}
}

// RuntimeEntries are the folders and files Claude Code keeps its own state in.
func (driver) RuntimeEntries() []string {
	return []string{"projects", "sessions", "plugins", "todos", "tasks", "plans", "statsig", "telemetry", "shell-snapshots", "file-history", "session-env", "paste-cache", "cache", "debug", "logs", "history.jsonl", "stats-cache.json", "backups", "downloads", "ide", "chrome", "local", "teams", "jobs", "daemon", "settings.local.json", ".claude.json", ".credentials.json"}
}

// Discovery lists ~/.claude, its "-*" siblings and CLAUDE_CONFIG_DIR. A
// directory is an install when it holds one of the markers: CLAUDE.md,
// settings.json, .claude.json and output-styles, which this driver manages, and
// projects, plugins and sessions, which Claude Code itself creates. skills,
// agents and commands are managed folders too, but they are not markers: a
// folder holding only those is not taken for an install. Each driver declares
// its own list (OpenCode's, for one, does accept commands, plugins and skills).
func (driver) Discovery(h string, getenv func(string) string) agents.DiscoverySpec {
	std := filepath.Join(h, home)
	exact := []string{std}
	if v := agents.AbsEnv(getenv, "CLAUDE_CONFIG_DIR"); v != "" {
		exact = append(exact, v)
	}
	return agents.DiscoverySpec{
		Exact:    exact,
		Siblings: []string{std},
		Markers:  []string{"CLAUDE.md", "settings.json", stateFile, "output-styles", "projects", "plugins", "sessions"},
	}
}
