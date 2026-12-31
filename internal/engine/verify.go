package engine

import (
	"fmt"
	"os"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/markers"
)

// verify checks the profile after post-rules: the instruction file's markers
// parse, the backup manifest is intact and the agent's own checks pass.
func verify(env Env, m *backup.Manifest, pa paths, p config.Profile) (agents.Outcome, error) {
	var out agents.Outcome
	if data, err := os.ReadFile(pa.instr); err == nil {
		if _, err := markers.Parse(string(data)); err != nil {
			return out, fmt.Errorf("%s: %w", p.Driver.InstructionFile(), err)
		}
	}
	if err := m.Verify(env.StateDir); err != nil {
		return out, err
	}
	rc := ruleCtx{env: env, p: p, pa: pa}.agentCtx("")
	rc.Manifest = m
	agent, err := p.Rules.Verify(rc)
	out.Lines, out.Notices = append(out.Lines, agent.Lines...), agent.Notices
	if err != nil {
		return out, err
	}
	out.Lines = append(out.Lines, "verify: ok")
	return out, nil
}
