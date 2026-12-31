package agents

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type fake struct {
	Driver
	id string
}

func (f fake) ID() string { return f.id }

func TestRegistryLookupIDsAllAndDefault(t *testing.T) {
	Register(fake{id: "zeta-test"})
	Register(fake{id: "alpha-test"})
	if d, ok := Lookup("zeta-test"); !ok || d.ID() != "zeta-test" {
		t.Error("lookup")
	}
	if _, ok := Lookup("nope"); ok {
		t.Error("unknown id")
	}
	ids := IDs()
	a, z := -1, -1
	for i, id := range ids {
		switch id {
		case "alpha-test":
			a = i
		case "zeta-test":
			z = i
		}
	}
	if a < 0 || z < 0 || a > z {
		t.Errorf("IDs must be sorted: %v", ids)
	}
	if len(All()) != len(ids) || All()[a].ID() != "alpha-test" {
		t.Error("All must follow IDs order")
	}
	SetDefault("alpha-test")
	if Default() != "alpha-test" {
		t.Error("default")
	}
}

func TestRegisterTwicePanics(t *testing.T) {
	Register(fake{id: "dup-test"})
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(string), `"dup-test" registered twice`) {
			t.Errorf("recover=%v", r)
		}
	}()
	Register(fake{id: "dup-test"})
}

func TestRejectUnknownNamesTheKeysSorted(t *testing.T) {
	var post map[string]yaml.Node
	if err := yaml.Unmarshal([]byte("b: 1\na: 2\nok: 3\n"), &post); err != nil {
		t.Fatal(err)
	}
	err := RejectUnknown("x", RulesInput{Post: post}, "ok")
	if err == nil || !strings.Contains(err.Error(), "agent x: a, b") {
		t.Errorf("err=%v", err)
	}
	if err := RejectUnknown("x", RulesInput{Post: post}, "a", "b", "ok"); err != nil {
		t.Errorf("all known: %v", err)
	}
	if err := RejectUnknown("x", RulesInput{}); err != nil {
		t.Errorf("empty: %v", err)
	}
}

func TestNoRulesDoesNothing(t *testing.T) {
	var r Rules = NoRules{}
	if r.NeedsInstruction() || r.Targets() != nil || r.Allowed() != nil || r.Drift(RuleCtx{}) != nil {
		t.Error("NoRules must be inert")
	}
	if o, err := r.Before(RuleCtx{}); err != nil || len(o.Lines)+len(o.Notices) != 0 {
		t.Error("Before")
	}
	if o, err := r.After(RuleCtx{}); err != nil || len(o.Lines)+len(o.Notices) != 0 {
		t.Error("After")
	}
	if o, err := r.Verify(RuleCtx{}); err != nil || len(o.Lines)+len(o.Notices) != 0 {
		t.Error("Verify")
	}
	if p, err := r.PlanAccept(RuleCtx{}); err != nil || p != nil {
		t.Error("PlanAccept")
	}
}
