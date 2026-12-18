package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
)

// stub is a minimal driver so the config tests do not depend on any real agent.
type stub struct {
	agents.Driver // nil: only the methods below are used by the loader
	id, alias     string
	globals       []string
}

func (s stub) ID() string               { return s.id }
func (s stub) InstructionAlias() string { return s.alias }
func (s stub) GlobalKeys() []string     { return s.globals }

// DefaultRoot is <home>/.<id>, like the real drivers' ~/.claude.
func (s stub) DefaultRoot(home string) string { return filepath.Join(home, "."+s.id) }

// ParseRules accepts the post_rules key "stubrule" and the global key "stubglobal".
func (s stub) ParseRules(in agents.RulesInput) (agents.Rules, error) {
	if err := agents.RejectUnknown(s.id, in, "stubrule"); err != nil {
		return nil, err
	}
	if n, ok := in.Post["stubrule"]; ok && n.Value == "bad" {
		return nil, fmt.Errorf("stubrule: bad value")
	}
	return agents.NoRules{}, nil
}

func TestMain(m *testing.M) {
	agents.Register(stub{id: "alpha", alias: "alpha_md", globals: []string{"stubglobal"}})
	agents.Register(stub{id: "beta"})
	agents.SetDefault("alpha")
	os.Exit(m.Run())
}

func TestStubDriverIsRegistered(t *testing.T) {
	if _, ok := agents.Lookup("alpha"); !ok {
		t.Fatal("alpha not registered")
	}
}
