// Package all is the single registration point of the compiled-in agents.
// Importing it registers every driver and sets the default agent. Adding an
// agent means a new package under internal/agents and one line here.
package all

import (
	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/agents/claudecode"
	"github.com/diegoazh/kunshi/internal/agents/codex"
	"github.com/diegoazh/kunshi/internal/agents/opencode"
)

func init() {
	agents.Register(claudecode.New())
	agents.Register(codex.New())
	agents.Register(opencode.New())
	agents.SetDefault(claudecode.ID)
}
