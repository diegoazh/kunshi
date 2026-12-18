package agents

import (
	"path/filepath"
	"strings"
)

// DiscoverySpec is what a driver knows about where its agent's installs live.
// The generic discovery code owns the rules (is it a directory, does it look
// like an install, is it a backup copy); the driver only supplies the data.
type DiscoverySpec struct {
	// Exact lists directories that are candidates as they are.
	Exact []string
	// Siblings lists base paths whose siblings named "<base name>-*" are also
	// candidates (~/.claude gives ~/.claude-work).
	Siblings []string
	// Markers are names (files or directories) typical of an install of this
	// agent; a candidate needs at least one of them.
	Markers []string
}

// Discoverer is implemented by drivers whose installs can be found on disk.
// It is separate from Driver so that an agent without discovery needs nothing.
type Discoverer interface {
	// Discovery returns the candidates for this HOME and environment.
	Discovery(home string, getenv func(string) string) DiscoverySpec
}

// AbsEnv returns the value of an environment variable when it is an absolute
// path, cleaned, and "" otherwise (unset, empty or relative).
func AbsEnv(getenv func(string) string, key string) string {
	v := strings.TrimSpace(getenv(key))
	if v == "" || !filepath.IsAbs(v) {
		return ""
	}
	return filepath.Clean(v)
}
