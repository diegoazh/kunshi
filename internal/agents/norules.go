package agents

import (
	"fmt"
	"sort"
	"strings"

	"github.com/diegoazh/kunshi/internal/backup"
)

// NoRules is the Rules of an agent without agent-specific post-rules.
type NoRules struct{}

// NeedsInstruction implements Rules.
func (NoRules) NeedsInstruction() bool { return false }

// Targets implements Rules.
func (NoRules) Targets() []backup.Target { return nil }

// Allowed implements Rules.
func (NoRules) Allowed() []string { return nil }

// Before implements Rules.
func (NoRules) Before(RuleCtx) (Outcome, error) { return Outcome{}, nil }

// After implements Rules.
func (NoRules) After(RuleCtx) (Outcome, error) { return Outcome{}, nil }

// Verify implements Rules.
func (NoRules) Verify(RuleCtx) (Outcome, error) { return Outcome{}, nil }

// Drift implements Rules.
func (NoRules) Drift(RuleCtx) []string { return nil }

// PlanAccept implements Rules.
func (NoRules) PlanAccept(RuleCtx) (AcceptPlan, error) { return nil, nil }

// RejectUnknown returns an error naming the post_rules keys in in.Post that
// the agent does not understand, so a typo or a rule of another agent is never
// ignored silently.
func RejectUnknown(agent string, in RulesInput, known ...string) error {
	var bad []string
	for k := range in.Post {
		ok := false
		for _, n := range known {
			ok = ok || n == k
		}
		if !ok {
			bad = append(bad, k)
		}
	}
	if len(bad) == 0 {
		return nil
	}
	sort.Strings(bad)
	return fmt.Errorf("post_rules key(s) not supported by agent %s: %s", agent, strings.Join(bad, ", "))
}
