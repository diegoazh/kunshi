// Package agents defines the agent-neutral contract between kunshi
// and the coding agents it manages, and the registry of the agents that are
// compiled in.
//
// Everything specific to one agent (default root, isolation, instruction file,
// MCP handling, outside-root allowlist entries, managed files, post-rules)
// lives in that agent's own package under internal/agents/. The engine, config,
// CLI, backup, reconcile and post-rules code only talk to the Driver and Rules
// interfaces below. A new agent is a new package plus one registration line in
// internal/agents/all.
package agents

import (
	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/reconcile"
	"gopkg.in/yaml.v3"
)

// Profile is the part of a configured profile a driver needs.
type Profile struct {
	Name    string
	Root    string // absolute, "~" already expanded
	Home    string // the real HOME
	Default bool   // runs with the real HOME and the agent's default root
}

// Layout is what Isolate sets up for an extra profile's temporary HOME.
type Layout struct {
	// Env overrides the environment of the stock run (CODEX_HOME, ...).
	Env map[string]string
	// Skip lists temporary-HOME-relative paths that are links to the profile
	// root: reconcile must not treat them as stray writes.
	Skip []string
	// Watch lists directories outside the temporary HOME whose new top-level
	// entries are reported as a notice after the run.
	Watch []string
}

// Outside is the state an agent keeps outside its root, for extra profiles.
type Outside interface {
	// Seed prepares the temporary HOME before the run.
	Seed(tempHome string) error
	// Merge applies what the run left in the temporary HOME to the real files
	// and describes it, with the notices about what it did not apply.
	Merge(tempHome string) (string, []Notice, error)
}

// Driver is everything the generic code needs to know about one agent.
type Driver interface {
	// ID is the agent id used in the config (`agent:`) and in
	// `gentle-ai sync --agent <id>`.
	ID() string
	// DefaultRoot is the root the default profile must use.
	DefaultRoot(home string) string
	// StockRoot is where stock gentle-ai writes for this HOME and environment.
	// The engine uses it to prove an isolation works before running.
	StockRoot(home string, getenv func(string) string) string
	// EnvDrop lists environment variables removed from every stock run.
	EnvDrop() []string
	// InstructionFile is the base name of the instruction file in the root.
	InstructionFile() string
	// InstructionAlias is an extra config key accepted for instruction_file
	// ("" for none).
	InstructionAlias() string
	// ConfigRootRel is the config root relative to HOME in slash form (".codex");
	// stock blocks mention it and extra profiles get it rewritten.
	ConfigRootRel() string
	// Isolate sets up tempHome (already created, symlink-free) so that stock
	// gentle-ai writes into p.Root.
	Isolate(p Profile, tempHome string) (Layout, error)
	// Outside returns the agent's outside-root state handler, or nil.
	Outside(p Profile) Outside
	// Targets lists what a run may touch, for backup, change detection and
	// the leak scan. Absolute paths.
	Targets(p Profile) []backup.Target
	// RootNoise lists top-level names in the root that the agent's own binary
	// leaves behind and that are never reported.
	RootNoise() []string
	// RuntimeEntries lists the top-level names in the root that hold the
	// agent's own runtime state (sessions, caches, credentials). A new entry
	// with one of them is never taken into the backups.
	RuntimeEntries() []string
	// Allowlist returns the agent's outside-root entries for the given GOOS.
	Allowlist(goos string) []reconcile.AllowEntry
	// GlobalKeys lists top-level config keys the driver owns.
	GlobalKeys() []string
	// ParseRules validates and compiles the agent-specific post-rules.
	ParseRules(in RulesInput) (Rules, error)
}

// RulesInput is the raw post-rule configuration of one profile.
type RulesInput struct {
	Home string
	// Global holds the top-level config keys that no generic code owns.
	Global map[string]yaml.Node
	// Post holds the post_rules keys that no generic code owns.
	Post map[string]yaml.Node
}

// RuleCtx is what the agent-specific rules see of a run.
type RuleCtx struct {
	Profile  Profile
	StateDir string
	// Write is false when the run only plans (dry-run).
	Write bool
	// Dry reports a dry-run.
	Dry bool
	// UseSnapshot lets rules fall back to stored upstream text (accept, dry-run).
	UseSnapshot bool
	// Instruction is the instruction file as stock gentle-ai wrote it, before
	// any generic rule ran. Empty when the file does not exist.
	Instruction string
	// Manifest is the run's backup, set for Verify.
	Manifest *backup.Manifest
}

// Outcome is what a rule step reports: lines for the report and notices the
// user may want to review. A notice is never a failure.
type Outcome struct {
	Lines   []string
	Notices []Notice
}

// AcceptPlan is what `accept` would record in the config for agent-specific
// rules.
type AcceptPlan interface {
	// Describe returns report lines; empty means nothing to accept.
	Describe() []string
	// Apply edits the profile's post_rules mapping node.
	Apply(postRules *yaml.Node) error
}

// Rules is an agent's compiled post-rules for one profile.
type Rules interface {
	// NeedsInstruction reports whether Before or PlanAccept read RuleCtx.Instruction.
	NeedsInstruction() bool
	// Targets and Allowed extend the driver's backup targets and the paths a
	// restore may write.
	Targets() []backup.Target
	Allowed() []string
	// Before runs ahead of the generic rules, on the unfiltered instruction file.
	Before(RuleCtx) (Outcome, error)
	// After runs once the generic rules are done.
	After(RuleCtx) (Outcome, error)
	// Verify checks the files after all rules; an error is a corrupt result.
	Verify(RuleCtx) (Outcome, error)
	// Drift lists differences between the current files and the rules.
	Drift(RuleCtx) []string
	// PlanAccept computes what accept would record (read-only).
	PlanAccept(RuleCtx) (AcceptPlan, error)
}

// Notice is something worth a look that is never a failure: it is shown as an
// optional review and stored with the last-sync record.
type Notice struct {
	Profile string `json:"profile"`
	Kind    string `json:"kind"`
	// Subject is what the notice is about: a block, a heading, a path.
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

// The kinds of notice.
const (
	NoticeTempPath     = "temp_path"
	NoticeOutsideFile  = "outside_file"
	NoticeOutsideState = "outside_state"
	NoticeBlock        = "instruction_block"
	NoticeText         = "instruction_text"
	NoticeMissingBlock = "instruction_missing"
	NoticeNativeReview = "native_review"
	NoticeSection      = "native_review_section"
	NoticeHeading      = "native_review_heading"
	// NoticeRemoved is a copied part gentle-ai no longer has.
	NoticeRemoved = "native_review_removed"
	// NoticeNote is something review says and asks nothing about.
	NoticeNote = "note"
	// NoticeUnknownPart is a part a file asks for that gentle-ai never sent
	// this profile. It is a mistake unless another profile gets it from there.
	NoticeUnknownPart = "unknown_part"
	NoticeNewEntry    = "new_entry"
	NoticeNotBackedUp = "not_backed_up"
	NoticeLinked      = "linked"
	NoticeSetting     = "setting_changed"
	NoticeWarning     = "warning"
)
