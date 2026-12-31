package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/postrules"
)

// ruleCtx applies a profile's post-rules in a fixed order: the agent's Before
// rules, the generic root-path rewrite and instruction-file filter, then the
// agent's After rules.
//
// write=false plans only (dry-run). useSnapshot lets agent rules fall back to
// stored upstream text when the instruction file no longer has it (accept and
// dry-run); a normal sync never does, so it cannot use stale upstream text.
type ruleCtx struct {
	env         Env
	p           config.Profile
	pa          paths
	write       bool
	dry         bool
	useSnapshot bool
	// preText is the instruction file as it was before the sync (from the
	// backup). nil skips the new-unmarked-text check (dry-run, accept).
	preText *string
}

func (rc ruleCtx) agentCtx(instruction string) agents.RuleCtx {
	return agents.RuleCtx{Profile: rc.pa.ap, StateDir: rc.env.StateDir, Write: rc.write, Dry: rc.dry, UseSnapshot: rc.useSnapshot, Instruction: instruction}
}

// apply returns report lines, notices and a hard error. Lines and notices
// collected before an error are still returned.
func (rc ruleCtx) apply() (lines []string, notices []agents.Notice, err error) {
	pr := rc.p.PostRules
	name := rc.p.Driver.InstructionFile()
	say := func(format string, a ...any) { lines = append(lines, fmt.Sprintf(format, a...)) }
	note := func(kind, subject, format string, a ...any) {
		notices = append(notices, agents.Notice{Kind: kind, Subject: subject, Text: fmt.Sprintf(format, a...)})
	}
	// noteLinked is a notice that is also a step of the report.
	noteLinked := func(subject, format string, a ...any) {
		say(format, a...)
		notices = append(notices, agents.Notice{Kind: agents.NoticeLinked, Subject: subject, Text: lines[len(lines)-1]})
	}
	verb := func(done, plan string) string {
		if rc.write {
			return done
		}
		return plan
	}

	rewrite := !rc.p.Default && pr.RewriteRoot()
	rewrites := 0
	var text string
	if pr.InstructionFile != nil || rewrite || rc.p.Rules.NeedsInstruction() {
		b, err := os.ReadFile(rc.pa.instr)
		if target, linked := fsutil.LinkTarget(rc.pa.instr); err != nil {
			// Only a link whose target is missing reads as empty, and the report
			// says so for every rule that needs the file. Any other error is an
			// error, as for a regular file.
			if !linked || !errors.Is(err, fs.ErrNotExist) {
				return lines, notices, fmt.Errorf("%s: %w", name, err)
			}
			noteLinked(name, "%s is a symlink to %s, which does not exist: it is read as empty", name, target)
		}
		text = string(b)
	}

	// Agent rules that read upstream text see it exactly as gentle-ai wrote it.
	out, err := rc.p.Rules.Before(rc.agentCtx(text))
	lines = append(lines, out.Lines...)
	notices = append(notices, out.Notices...)
	if err != nil {
		return lines, notices, err
	}

	if target, linked := fsutil.LinkTarget(rc.pa.instr); linked && (pr.InstructionFile != nil || rewrite) {
		// Never replace a link with a regular file: the generic rules, which
		// rewrite the file, are skipped for it and the agent's own run on.
		noteLinked(name, "%s is a symlink to %s: post-rules not applied to it (this tool never replaces a link with a regular file)", name, target)
		out, err = rc.p.Rules.After(rc.agentCtx(text))
		lines = append(lines, out.Lines...)
		notices = append(notices, out.Notices...)
		return lines, notices, err
	}

	working := text
	if rewrite {
		out, n, err := postrules.RewriteConfigRoot(working, rc.env.Home, rc.p.Root, rc.p.Driver.ConfigRootRel())
		if err != nil {
			return lines, notices, fmt.Errorf("rewrite_config_root_paths: %w", err)
		}
		working = out
		rewrites = n
	}
	// base is what "unchanged" is measured against: the file as it was before
	// the run when known (a sync), else as it is now (dry-run, accept).
	base := text
	if rc.preText != nil {
		base = *rc.preText
	}
	reportRewrite := func(final string) {
		if !rewrite {
			return
		}
		if rewrites == 0 || final == base {
			say("rewrite_config_root_paths: unchanged")
			return
		}
		say("rewrite_config_root_paths: %s %d occurrence(s) in gentle-ai blocks", verb("rewrote", "would rewrite"), rewrites)
	}

	if cm := pr.InstructionFile; cm != nil {
		if rc.write {
			// An earlier version held text out of the file and recorded it here.
			if err := os.Remove(rc.legacyPendingPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return lines, notices, err
			}
		}
		res, err := postrules.FilterInstructionFile(working, cm.KeepBlocks, cm.DropBlocks, cm.FirstBlock)
		if err != nil {
			return lines, notices, fmt.Errorf("instruction_file: %w", err)
		}
		// What the config does not mention stays in the file and is named.
		unknown, err := postrules.UnknownBlocks(res.Output, cm.KeepBlocks, cm.DropBlocks)
		if err != nil {
			return lines, notices, err
		}
		for _, b := range unknown {
			note(agents.NoticeBlock, b, "instruction_file: block %q is in neither keep_blocks nor drop_blocks; it is kept in %s", b, name)
		}
		if rc.preText != nil {
			known := map[string]bool{}
			for _, l := range strings.Split(*rc.preText, "\n") {
				known[strings.TrimRight(l, "\r")] = true
			}
			for _, l := range cm.AcceptedText {
				known[l] = true
			}
			fresh, err := postrules.NewText(res.Output, known)
			if err != nil {
				return lines, notices, err
			}
			if len(fresh) > 0 {
				note(agents.NoticeText, strings.Join(fresh, "\n"), "instruction_file: new text outside blocks is kept in %s (%d line(s), first: %q)", name, len(fresh), truncate(fresh[0], 80))
			}
		}
		if rc.write && res.Output != text {
			if err := fsutil.WriteFileAtomic(rc.pa.instr, []byte(res.Output), 0o644); err != nil {
				return lines, notices, err
			}
		}
		dropped := res.Dropped
		switch {
		case res.Output == base && rc.preText != nil:
			// Same bytes as before the run: gentle-ai's blocks were re-added
			// and filtered back out.
			if len(dropped) > 0 {
				say("instruction_file: unchanged (gentle-ai re-added %d managed block(s), filtered)", len(dropped))
			} else {
				say("instruction_file: unchanged")
			}
		case res.Output == base:
			say("instruction_file: unchanged; dropped %s", listOrNone(dropped))
		default:
			say("instruction_file: %s; dropped %s", verb("rewrote", "would rewrite"), listOrNone(dropped))
		}
		reportRewrite(res.Output)
		for _, b := range res.MissingKeep {
			note(agents.NoticeMissingBlock, b, "instruction_file: keep_blocks entry %q was not found in %s", b, name)
		}
		if len(res.Duplicates) > 0 {
			say("instruction_file: removed duplicate copies of: %s", strings.Join(res.Duplicates, ", "))
		}
	} else {
		if rc.write && working != text {
			if err := fsutil.WriteFileAtomic(rc.pa.instr, []byte(working), 0o644); err != nil {
				return lines, notices, err
			}
		}
		reportRewrite(working)
	}

	out, err = rc.p.Rules.After(rc.agentCtx(text))
	lines = append(lines, out.Lines...)
	notices = append(notices, out.Notices...)
	return lines, notices, err
}

// legacyPendingPath is the record of held-out blocks an earlier version wrote.
func (rc ruleCtx) legacyPendingPath() string {
	return filepath.Join(rc.env.StateDir, "upstream", rc.p.Name, "pending-blocks.json")
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "..."
	}
	return s
}

func listOrNone(l []string) string {
	if len(l) == 0 {
		return "nothing"
	}
	return strings.Join(l, ", ")
}
