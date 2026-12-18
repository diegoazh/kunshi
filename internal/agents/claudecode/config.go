package claudecode

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/diegoazh/kunshi/internal/agents"
)

// AdaptedSection is a native_review section adapted locally; the hash is of
// the upstream text it was adapted from.
type AdaptedSection struct {
	Heading        string `yaml:"heading"`
	UpstreamSHA256 string `yaml:"upstream_sha256"`
}

// NativeReview configures the regeneration of a local review-rules file from
// the upstream orchestrator block.
type NativeReview struct {
	Target           string           `yaml:"target"`
	Template         string           `yaml:"template"`
	SourceBlock      string           `yaml:"source_block"`
	AdaptedSections  []AdaptedSection `yaml:"adapted_sections"`
	ForbiddenPhrases []string         `yaml:"forbidden_phrases"`
	// IgnoredUpstreamSections lists upstream headings deliberately not
	// imported; any other heading that is not imported or adapted needs review.
	IgnoredUpstreamSections []string `yaml:"ignored_upstream_sections"`
}

// postRules is the Claude-only part of post_rules.
type postRules struct {
	OutputStyle               string        `yaml:"output_style"`
	DropMCPDuplicatedByPlugin bool          `yaml:"drop_mcp_duplicated_by_plugins"`
	NativeReview              *NativeReview `yaml:"native_review"`
}

var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// rules implements agents.Rules for Claude Code.
type rules struct {
	postRules
	// plugins maps an MCP server name to the plugin id that provides it.
	plugins map[string]string
}

var _ agents.Rules = (*rules)(nil)

func (driver) ParseRules(in agents.RulesInput) (agents.Rules, error) {
	if err := agents.RejectUnknown(ID, in, "output_style", "drop_mcp_duplicated_by_plugins", "native_review"); err != nil {
		return nil, err
	}
	r := &rules{plugins: map[string]string{"engram": "engram@engram"}}
	if n, ok := in.Global["mcp_plugin_map"]; ok {
		r.plugins = nil
		if err := n.Decode(&r.plugins); err != nil {
			return nil, fmt.Errorf("mcp_plugin_map: %w", err)
		}
	}
	if len(in.Post) > 0 {
		raw, err := yaml.Marshal(in.Post)
		if err != nil {
			return nil, err
		}
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		if err := dec.Decode(&r.postRules); err != nil {
			return nil, err
		}
	}
	if nr := r.NativeReview; nr != nil {
		nr.Target = expand(nr.Target, in.Home)
		nr.Template = expand(nr.Template, in.Home)
		if err := nr.validate(); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (nr *NativeReview) validate() error {
	for _, f := range []struct{ name, value string }{{"target", nr.Target}, {"template", nr.Template}, {"source_block", nr.SourceBlock}} {
		if f.value == "" {
			return fmt.Errorf("native_review.%s is required", f.name)
		}
	}
	for _, a := range nr.AdaptedSections {
		if a.Heading == "" {
			return errors.New("native_review.adapted_sections: heading is required")
		}
		if !sha256Re.MatchString(a.UpstreamSHA256) {
			return fmt.Errorf("native_review.adapted_sections %q: upstream_sha256 must be 64 lowercase hex characters", a.Heading)
		}
	}
	return nil
}

// expand replaces a leading "~" or "~/" with home.
func expand(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

// settingsPath is the profile's settings.json.
func settingsPath(p agents.Profile) string { return filepath.Join(p.Root, "settings.json") }
