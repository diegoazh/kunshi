package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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

// apply returns report lines, needs_review items and a hard error. Lines and
// items collected before an error are still returned.
func (rc ruleCtx) apply() (lines, needs []string, err error) {
	pr := rc.p.PostRules
	name := rc.p.Driver.InstructionFile()
	say := func(format string, a ...any) { lines = append(lines, fmt.Sprintf(format, a...)) }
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
				return lines, needs, fmt.Errorf("%s: %w", name, err)
			}
			say("%s is a symlink to %s, which does not exist: it is read as empty", name, target)
		}
		text = string(b)
	}

	// Agent rules that read upstream text see it exactly as gentle-ai wrote it.
	out, err := rc.p.Rules.Before(rc.agentCtx(text))
	lines = append(lines, out.Lines...)
	needs = append(needs, out.Needs...)
	if err != nil {
		return lines, needs, err
	}

	if target, linked := fsutil.LinkTarget(rc.pa.instr); linked && (pr.InstructionFile != nil || rewrite) {
		// Never replace a link with a regular file: the generic rules, which
		// rewrite the file, are skipped for it and the agent's own run on.
		say("%s is a symlink to %s: post-rules not applied to it (this tool never replaces a link with a regular file)", name, target)
		out, err = rc.p.Rules.After(rc.agentCtx(text))
		lines = append(lines, out.Lines...)
		needs = append(needs, out.Needs...)
		return lines, needs, err
	}

	working := text
	if rewrite {
		out, n, err := postrules.RewriteConfigRoot(working, rc.env.Home, rc.p.Root, rc.p.Driver.ConfigRootRel())
		if err != nil {
			return lines, needs, fmt.Errorf("rewrite_config_root_paths: %w", err)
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
		var heldText []string
		if rc.preText != nil {
			known := map[string]bool{}
			for _, l := range strings.Split(*rc.preText, "\n") {
				known[strings.TrimRight(l, "\r")] = true
			}
			for _, l := range cm.AcceptedText {
				known[l] = true
			}
			var err error
			if working, heldText, err = postrules.HoldOutNewText(working, known); err != nil {
				return lines, needs, err
			}
		}
		unknown, err := postrules.ClassifyUnknownBlocks(working, cm.KeepBlocks, cm.DropBlocks)
		if err != nil {
			return lines, needs, err
		}
		// The file is rewritten with the known lists even when something is
		// undecided: the user's core rules must never be lost. Unlisted top-level
		// blocks and new unmarked text are held out; they are reported and
		// recorded for accept. Unlisted blocks nested in a kept block stay.
		var heldBlocks []string
		for _, u := range unknown {
			if u.KeptParent != "" {
				needs = append(needs, fmt.Sprintf("instruction_file: block %q is in neither keep_blocks nor drop_blocks; it stays in %s inside kept block %q, needs review", u.Name, name, u.KeptParent))
				continue
			}
			heldBlocks = append(heldBlocks, u.Name)
			needs = append(needs, fmt.Sprintf("instruction_file: block %q is in neither keep_blocks nor drop_blocks; held out of %s (still in the backup)", u.Name, name))
		}
		if len(heldText) > 0 {
			needs = append(needs, fmt.Sprintf("instruction_file: new unmarked text outside blocks (first line: %q) was held out of %s (still in the backup)", truncate(heldText[0], 80), name))
		}
		if rc.write && (rc.preText != nil || len(heldBlocks) == 0) {
			if err := rc.savePending(pendingRec{Blocks: heldBlocks, Text: heldText}); err != nil {
				return lines, needs, err
			}
		}
		res, err := postrules.FilterInstructionFile(working, cm.KeepBlocks, cm.FirstBlock)
		if err != nil {
			return lines, needs, fmt.Errorf("instruction_file: %w", err)
		}
		if rc.write && res.Output != text {
			if err := fsutil.WriteFileAtomic(rc.pa.instr, []byte(res.Output), 0o644); err != nil {
				return lines, needs, err
			}
		}
		var dropped []string
		for _, d := range res.Dropped {
			if !slices.Contains(heldBlocks, d) {
				dropped = append(dropped, d)
			}
		}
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
		if len(heldBlocks) > 0 {
			say("instruction_file: held out (needs review): %s", strings.Join(heldBlocks, ", "))
		}
		if len(res.MissingKeep) > 0 {
			say("instruction_file: warning: keep_blocks not found in %s: %s", name, strings.Join(res.MissingKeep, ", "))
		}
		if len(res.Duplicates) > 0 {
			say("instruction_file: removed duplicate copies of: %s", strings.Join(res.Duplicates, ", "))
		}
	} else {
		if rc.write && working != text {
			if err := fsutil.WriteFileAtomic(rc.pa.instr, []byte(working), 0o644); err != nil {
				return lines, needs, err
			}
		}
		reportRewrite(working)
	}

	out, err = rc.p.Rules.After(rc.agentCtx(text))
	lines = append(lines, out.Lines...)
	needs = append(needs, out.Needs...)
	return lines, needs, err
}

func (rc ruleCtx) pendingPath() string {
	return filepath.Join(rc.env.StateDir, "upstream", rc.p.Name, "pending-blocks.json")
}

type pendingRec struct {
	Blocks []string `json:"blocks"`
	Text   []string `json:"text"`
}

// savePending records what was held out of the instruction file (removing the
// record when nothing was), because it is no longer in the file afterwards.
func (rc ruleCtx) savePending(rec pendingRec) error {
	p := rc.pendingPath()
	if len(rec.Blocks)+len(rec.Text) == 0 {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	data, _ := json.Marshal(rec)
	if err := fsutil.MkdirAllPrivate(filepath.Dir(p)); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(p, data, 0o600)
}

func (rc ruleCtx) loadPending() pendingRec {
	var rec pendingRec
	if data, err := os.ReadFile(rc.pendingPath()); err == nil {
		_ = json.Unmarshal(data, &rec)
	}
	return rec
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
