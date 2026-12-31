// Package opencode is the OpenCode driver. Stock gentle-ai honors an absolute
// XDG_CONFIG_HOME (the root is $XDG_CONFIG_HOME/opencode) when the HOME it sees
// is the process HOME. OPENCODE_CONFIG_DIR is never used: it splits gentle-ai's
// writes between two places.
package opencode

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/link"
	"github.com/diegoazh/kunshi/internal/reconcile"
)

// ID is the agent id of OpenCode.
const ID = "opencode"

type driver struct{}

// New returns the OpenCode driver.
func New() agents.Driver { return driver{} }

func (driver) ID() string                            { return ID }
func (driver) DefaultRoot(h string) string           { return filepath.Join(h, ".config", "opencode") }
func (driver) EnvDrop() []string                     { return []string{"XDG_CONFIG_HOME", "OPENCODE_CONFIG_DIR"} }
func (driver) InstructionFile() string               { return "AGENTS.md" }
func (driver) InstructionAlias() string              { return "" }
func (driver) ConfigRootRel() string                 { return ".config/opencode" }
func (driver) GlobalKeys() []string                  { return nil }
func (driver) RootNoise() []string                   { return nil }
func (driver) Outside(agents.Profile) agents.Outside { return nil }

// StockRoot follows gentle-ai's resolution: an absolute XDG_CONFIG_HOME wins.
func (d driver) StockRoot(h string, getenv func(string) string) string {
	if x := strings.TrimSpace(getenv("XDG_CONFIG_HOME")); filepath.IsAbs(x) {
		return filepath.Join(x, "opencode")
	}
	return d.DefaultRoot(h)
}

// Isolate makes XDG_CONFIG_HOME resolve to the profile root: the root's parent
// when the root is named "opencode", else a link <tempHome>/.config/opencode.
func (driver) Isolate(p agents.Profile, tempHome string) (agents.Layout, error) {
	canon, err := fsutil.Canonical(p.Root)
	if err != nil {
		return agents.Layout{}, err
	}
	if filepath.Base(canon) == "opencode" {
		parent := filepath.Dir(canon)
		return agents.Layout{Env: map[string]string{"XDG_CONFIG_HOME": parent}, Watch: []string{parent}}, nil
	}
	xdg := filepath.Join(tempHome, ".config")
	if err := os.MkdirAll(xdg, 0o700); err != nil {
		return agents.Layout{}, err
	}
	if err := link.Dir(canon, filepath.Join(xdg, "opencode")); err != nil {
		return agents.Layout{}, err
	}
	return agents.Layout{Env: map[string]string{"XDG_CONFIG_HOME": xdg}, Skip: []string{".config/opencode"}}, nil
}

func (driver) Targets(p agents.Profile) []backup.Target {
	var t []backup.Target
	for _, f := range []string{"opencode.json", "AGENTS.md", ".gentle-ai-default-agent.json", ".gentle-ai-telemetry-runtime.json"} {
		t = append(t, backup.Target{Path: filepath.Join(p.Root, f)})
	}
	for _, d := range []string{"commands", "plugins", "skills"} {
		t = append(t, backup.Target{Path: filepath.Join(p.Root, d), Dir: true})
	}
	return t
}

func (driver) Allowlist(string) []reconcile.AllowEntry {
	return []reconcile.AllowEntry{
		{Pattern: ".gentle-ai/bin/opencode", Action: reconcile.Discard, Reason: "gentle-ai installs its opencode launcher here with OpenCode background mode (observed in source); global, not profile state"},
		// Only the log directory: .local/share/opencode also holds credentials (auth.json), which must stay Unknown.
		{Pattern: ".local/share/opencode/log/**", Action: reconcile.Discard, Reason: "gentle-ai runs `opencode --version`; opencode 2.5.1 writes its log here in the temporary HOME (observed on Linux); log noise, not profile state"},
	}
}

// RuntimeEntries are the folders and files OpenCode keeps its own state in,
// and the packages it installs.
func (driver) RuntimeEntries() []string {
	return []string{"auth.json", "node_modules", "package.json", "package-lock.json", "bun.lock", "bun.lockb", "log", "logs", "storage", "snapshot", "cache"}
}

// ParseRules accepts no agent-specific post-rules.
func (driver) ParseRules(in agents.RulesInput) (agents.Rules, error) {
	if err := agents.RejectUnknown(ID, in); err != nil {
		return nil, err
	}
	return agents.NoRules{}, nil
}

// Discovery lists ~/.config/opencode and its "-*" siblings, plus the same under
// an absolute XDG_CONFIG_HOME. Markers are OpenCode's own config files and the
// files gentle-ai writes there.
func (driver) Discovery(h string, getenv func(string) string) agents.DiscoverySpec {
	bases := []string{filepath.Join(h, ".config", "opencode")}
	if x := agents.AbsEnv(getenv, "XDG_CONFIG_HOME"); x != "" {
		bases = append(bases, filepath.Join(x, "opencode"))
	}
	return agents.DiscoverySpec{
		Exact:    bases,
		Siblings: bases,
		Markers:  []string{"opencode.json", "opencode.jsonc", "tui.json", "AGENTS.md", ".gentle-ai-default-agent.json", "commands", "plugins", "skills"},
	}
}
