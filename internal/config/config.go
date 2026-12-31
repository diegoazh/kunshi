// Package config loads and validates the kunshi configuration.
//
// The loader is agent-neutral: it owns the keys every agent shares (profile
// name, agent, root, default, instruction_file, rewrite_config_root_paths) and
// hands every other key to the profile's agent driver, which validates it.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/diegoazh/kunshi/internal/agents"
)

// InstructionFile configures the block filter of the agent's instruction file
// (CLAUDE.md, AGENTS.md).
type InstructionFile struct {
	KeepBlocks []string `yaml:"keep_blocks"`
	// DropBlocks lists blocks deliberately removed; a block in neither list is
	// kept and named in a notice.
	DropBlocks []string `yaml:"drop_blocks"`
	// AcceptedText lists exact lines of unmarked text outside blocks that the
	// user reviewed; any other new such line is named in a notice.
	AcceptedText []string `yaml:"accepted_text"`
	FirstBlock   string   `yaml:"first_block"`
}

// PostRules holds the generic post-rules. Rest is every other key; the agent's
// driver compiles it into Profile.Rules.
type PostRules struct {
	InstructionFile *InstructionFile `yaml:"instruction_file,omitempty"`
	// RewriteConfigRootPaths (default on) rewrites the agent's stock config root
	// to the profile root inside gentle-ai blocks of non-default profiles.
	RewriteConfigRootPaths *bool                `yaml:"rewrite_config_root_paths,omitempty"`
	Rest                   map[string]yaml.Node `yaml:",inline"`
}

// RewriteRoot reports whether config-root path rewriting is enabled.
func (r PostRules) RewriteRoot() bool {
	return r.RewriteConfigRootPaths == nil || *r.RewriteConfigRootPaths
}

// Profile is one configured profile.
type Profile struct {
	Name      string    `yaml:"name"`
	Agent     string    `yaml:"agent,omitempty"`
	Root      string    `yaml:"root"`
	Default   bool      `yaml:"default,omitempty"`
	PostRules PostRules `yaml:"post_rules"`
	// Backups holds the pruning settings; nil when the block is missing (or
	// empty), which means the defaults.
	Backups *BackupSettings `yaml:"backups,omitempty"`

	// Driver and Rules are set by Parse.
	Driver agents.Driver `yaml:"-"`
	Rules  agents.Rules  `yaml:"-"`
}

// Defaults of the per-profile backups block.
const (
	DefaultAutoPrune = true
	DefaultKeep      = 10
)

// BackupSettings is the backups block of a profile. A missing key means the
// default.
type BackupSettings struct {
	AutoPrune *bool `yaml:"auto_prune,omitempty"`
	Keep      *Keep `yaml:"keep,omitempty"`
}

// Keep is a backup count. It decodes only a YAML integer: yaml.v3 would
// otherwise truncate 2.5 to 2.
type Keep int

// UnmarshalYAML implements yaml.Unmarshaler.
func (k *Keep) UnmarshalYAML(n *yaml.Node) error {
	if n.ShortTag() != "!!int" {
		return fmt.Errorf("line %d: backups.keep must be an integer >= 1, got %q", n.Line, n.Value)
	}
	var v int
	if err := n.Decode(&v); err != nil {
		return err
	}
	*k = Keep(v)
	return nil
}

// HasBackupsBlock reports whether the profile's config has a backups block.
func (p Profile) HasBackupsBlock() bool { return p.Backups != nil }

// AutoPrune reports whether a successful sync prunes this profile's old backups.
func (p Profile) AutoPrune() bool {
	if p.Backups == nil || p.Backups.AutoPrune == nil {
		return DefaultAutoPrune
	}
	return *p.Backups.AutoPrune
}

// KeepBackups is how many of the newest backups pruning keeps.
func (p Profile) KeepBackups() int {
	if p.Backups == nil || p.Backups.Keep == nil {
		return DefaultKeep
	}
	return int(*p.Backups.Keep)
}

// AgentProfile returns the profile in the form drivers take.
func (p Profile) AgentProfile(home string) agents.Profile {
	return agents.Profile{Name: p.Name, Root: p.Root, Home: home, Default: p.Default}
}

// Config is the parsed configuration file.
type Config struct {
	GentleAI string    `yaml:"gentle_ai"`
	Profiles []Profile `yaml:"profiles"`
	// Extra holds top-level keys owned by agent drivers.
	Extra map[string]yaml.Node `yaml:",inline"`
}

// Load reads path, expands "~" using home, applies defaults and validates.
func Load(path, home string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := Parse(data, home)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Parse is Load for in-memory YAML. Unknown keys anywhere are an error: the
// generic loader rejects them at the top level and in profiles, drivers reject
// them in post_rules and for their global keys.
func Parse(data []byte, home string) (*Config, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var c Config
	if err := dec.Decode(&c); err != nil {
		return nil, err
	}
	c.GentleAI = expand(c.GentleAI, home)
	if err := c.checkGlobalKeys(); err != nil {
		return nil, err
	}
	for i := range c.Profiles {
		p := &c.Profiles[i]
		p.Root = expand(p.Root, home)
		if p.Agent == "" {
			p.Agent = agents.Default()
		}
		drv, ok := agents.Lookup(p.Agent)
		if !ok {
			return nil, fmt.Errorf("profile %q: unknown agent %q (known: %s)", p.Name, p.Agent, strings.Join(agents.IDs(), ", "))
		}
		p.Driver = drv
		if err := p.adoptAlias(); err != nil {
			return nil, fmt.Errorf("profile %q: %w", p.Name, err)
		}
		rules, err := drv.ParseRules(agents.RulesInput{Home: home, Global: c.Extra, Post: p.PostRules.Rest})
		if err != nil {
			return nil, fmt.Errorf("profile %q: %w", p.Name, err)
		}
		p.Rules = rules
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// checkGlobalKeys rejects top-level keys that no registered driver owns.
func (c *Config) checkGlobalKeys() error {
	var bad []string
	for k := range c.Extra {
		owned := false
		for _, d := range agents.All() {
			owned = owned || slices.Contains(d.GlobalKeys(), k)
		}
		if !owned {
			bad = append(bad, k)
		}
	}
	if len(bad) == 0 {
		return nil
	}
	slices.Sort(bad)
	return fmt.Errorf("unknown top-level key(s): %s", strings.Join(bad, ", "))
}

// adoptAlias moves the driver's instruction-file alias key (claude_md) into
// InstructionFile, so existing configs keep working unchanged.
func (p *Profile) adoptAlias() error {
	alias := p.Driver.InstructionAlias()
	if alias == "" {
		return nil
	}
	n, ok := p.PostRules.Rest[alias]
	if !ok {
		return nil
	}
	if p.PostRules.InstructionFile != nil {
		return fmt.Errorf("both instruction_file and %s are set; use one", alias)
	}
	raw, err := yaml.Marshal(&n)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var f InstructionFile
	if err := dec.Decode(&f); err != nil {
		return fmt.Errorf("%s: %w", alias, err)
	}
	p.PostRules.InstructionFile = &f
	delete(p.PostRules.Rest, alias)
	return nil
}

// ErrNoProfiles is what sync and status report for a valid config without
// profiles: the file is fine, there is just nothing to run yet.
var ErrNoProfiles = errors.New("no profiles configured; add one with `kunshi profile discover` or `kunshi profile add NAME --root PATH`")

// nameRe keeps profile names safe to use as directory names.
var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidName reports whether name satisfies the profile name rule.
func ValidName(name string) bool { return nameRe.MatchString(name) }

func (c *Config) validate() error {
	if c.GentleAI == "" {
		return errors.New("gentle_ai is required")
	}
	if !filepath.IsAbs(c.GentleAI) {
		return fmt.Errorf("gentle_ai must be absolute after expansion, got %q", c.GentleAI)
	}
	seen := map[string]bool{}
	defaults := map[string]int{}
	for _, p := range c.Profiles {
		if p.Name == "" {
			return errors.New("profile name is required")
		}
		if !nameRe.MatchString(p.Name) {
			return fmt.Errorf("invalid profile name %q: use letters, digits, '.', '_' or '-', starting with a letter or digit", p.Name)
		}
		if seen[p.Name] {
			return fmt.Errorf("duplicate profile name %q", p.Name)
		}
		seen[p.Name] = true
		if p.Default {
			if defaults[p.Agent]++; defaults[p.Agent] > 1 {
				return fmt.Errorf("more than one default profile for agent %s", p.Agent)
			}
		}
		if p.Root == "" {
			return fmt.Errorf("profile %q: root is required", p.Name)
		}
		if !filepath.IsAbs(p.Root) {
			return fmt.Errorf("profile %q: root must be absolute after expansion, got %q", p.Name, p.Root)
		}
		if err := p.PostRules.validate(); err != nil {
			return fmt.Errorf("profile %q: %w", p.Name, err)
		}
		if p.Backups != nil && p.Backups.Keep != nil && *p.Backups.Keep < 1 {
			return fmt.Errorf("profile %q: backups.keep must be an integer >= 1, got %d", p.Name, *p.Backups.Keep)
		}
	}
	return nil
}

func (r PostRules) validate() error {
	cm := r.InstructionFile
	if cm == nil {
		return nil
	}
	if len(cm.KeepBlocks) == 0 {
		return fmt.Errorf("instruction_file.keep_blocks is empty: list at least one block to keep")
	}
	if cm.FirstBlock != "" && !slices.Contains(cm.KeepBlocks, cm.FirstBlock) {
		return fmt.Errorf("instruction_file.first_block %q must be listed in keep_blocks", cm.FirstBlock)
	}
	for _, b := range cm.DropBlocks {
		if slices.Contains(cm.KeepBlocks, b) {
			return fmt.Errorf("instruction_file: block %q is listed in both keep_blocks and drop_blocks", b)
		}
	}
	return nil
}

// expand replaces a leading "~", "~/" or `~\` with home.
func expand(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return filepath.Join(home, p[2:])
	}
	return p
}
