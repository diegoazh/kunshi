package engine

import (
	"fmt"
	"os"

	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/markers"
)

// verify checks the profile after post-rules: the instruction file's markers
// parse, the backup manifest is intact and the agent's own checks pass.
func verify(env Env, m *backup.Manifest, pa paths, p config.Profile) ([]string, error) {
	var lines []string
	if data, err := os.ReadFile(pa.instr); err == nil {
		if _, err := markers.Parse(string(data)); err != nil {
			return lines, fmt.Errorf("%s: %w", p.Driver.InstructionFile(), err)
		}
	}
	if err := m.Verify(env.StateDir); err != nil {
		return lines, err
	}
	rc := ruleCtx{env: env, p: p, pa: pa}.agentCtx("")
	rc.Manifest = m
	agentLines, err := p.Rules.Verify(rc)
	lines = append(lines, agentLines...)
	if err != nil {
		return lines, err
	}
	return append(lines, "verify: ok"), nil
}
