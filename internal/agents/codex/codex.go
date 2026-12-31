// Package codex is the Codex driver. Stock gentle-ai honors CODEX_HOME (only
// when the HOME it sees is the process HOME and the directory exists), so an
// extra profile needs no link: CODEX_HOME points at the canonical profile root
// and every write lands there, including the absolute paths gentle-ai puts in
// config.toml.
package codex

import (
	"path/filepath"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/reconcile"
)

// ID is the agent id of Codex.
const ID = "codex"

type driver struct{}

// New returns the Codex driver.
func New() agents.Driver { return driver{} }

func (driver) ID() string                            { return ID }
func (driver) DefaultRoot(h string) string           { return filepath.Join(h, ".codex") }
func (driver) EnvDrop() []string                     { return []string{"CODEX_HOME"} }
func (driver) InstructionFile() string               { return "AGENTS.md" }
func (driver) InstructionAlias() string              { return "" }
func (driver) ConfigRootRel() string                 { return ".codex" }
func (driver) GlobalKeys() []string                  { return nil }
func (driver) Outside(agents.Profile) agents.Outside { return nil }

// RootNoise: the codex binary leaves tmp/arg0-* directories in its home.
func (driver) RootNoise() []string { return []string{"tmp"} }

// StockRoot follows gentle-ai's resolution: an absolute CODEX_HOME wins.
func (driver) StockRoot(h string, getenv func(string) string) string {
	if v := getenv("CODEX_HOME"); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			if canon, err := fsutil.Canonical(abs); err == nil {
				return canon
			}
			return abs
		}
	}
	return filepath.Join(h, ".codex")
}

// Isolate points CODEX_HOME at the canonical profile root.
func (driver) Isolate(p agents.Profile, _ string) (agents.Layout, error) {
	canon, err := fsutil.Canonical(p.Root)
	if err != nil {
		return agents.Layout{}, err
	}
	return agents.Layout{Env: map[string]string{"CODEX_HOME": canon}}, nil
}

func (driver) Targets(p agents.Profile) []backup.Target {
	var t []backup.Target
	for _, f := range []string{"AGENTS.md", "config.toml", "hooks.json", "engram-instructions.md", "engram-compact-prompt.md"} {
		t = append(t, backup.Target{Path: filepath.Join(p.Root, f)})
	}
	for _, d := range []string{"gentle-ai", "skills"} {
		t = append(t, backup.Target{Path: filepath.Join(p.Root, d), Dir: true})
	}
	return t
}

func (driver) Allowlist(string) []reconcile.AllowEntry { return nil }

// RuntimeEntries are the folders and files Codex keeps its own state in.
func (driver) RuntimeEntries() []string {
	return []string{"auth.json", "sessions", "archived_sessions", "history.jsonl", "log", "logs", "cache", "tmp", "memories", "shell_snapshots", "models_cache.json", "version.json"}
}

// ParseRules accepts no agent-specific post-rules.
func (driver) ParseRules(in agents.RulesInput) (agents.Rules, error) {
	if err := agents.RejectUnknown(ID, in); err != nil {
		return nil, err
	}
	return agents.NoRules{}, nil
}

// Discovery lists ~/.codex, its "-*" siblings and CODEX_HOME. Markers are the
// files and folders Codex and gentle-ai create in a root (config.toml,
// AGENTS.md, hooks.json, gentle-ai) plus Codex's own auth.json and sessions.
func (driver) Discovery(h string, getenv func(string) string) agents.DiscoverySpec {
	std := filepath.Join(h, ".codex")
	exact := []string{std}
	if v := agents.AbsEnv(getenv, "CODEX_HOME"); v != "" {
		exact = append(exact, v)
	}
	return agents.DiscoverySpec{
		Exact:    exact,
		Siblings: []string{std},
		Markers:  []string{"config.toml", "AGENTS.md", "hooks.json", "auth.json", "sessions", "gentle-ai"},
	}
}
