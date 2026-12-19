package engine

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/postrules"
)

// Accept records the user's review of upstream changes in the config file
// (undecided instruction-file blocks become drop_blocks, plus whatever the
// agent's own rules record) and then reapplies the profile's post-rules. A
// failing rerun is restored from a fresh backup. Run it only after reading
// what needs_review reported; it never runs gentle-ai.
func Accept(env Env, cfgPath, name string) (ProfileResult, error) {
	res := ProfileResult{Name: name}
	cfg, err := config.Load(cfgPath, env.Home)
	if err != nil {
		return res, err
	}
	p, err := findProfile(cfg, name)
	if err != nil {
		return res, err
	}
	pa := env.pathsOf(p)
	pr := p.PostRules
	say := func(format string, a ...any) { res.Lines = append(res.Lines, fmt.Sprintf(format, a...)) }

	var text string
	if pr.InstructionFile != nil || p.Rules.NeedsInstruction() {
		b, err := os.ReadFile(pa.instr)
		if err != nil {
			return res, fmt.Errorf("%s: %w", p.Driver.InstructionFile(), err)
		}
		text = string(b)
	}
	acc := config.Acceptance{}
	rc := ruleCtx{env: env, p: p, pa: pa, write: true, useSnapshot: true}
	if cm := pr.InstructionFile; cm != nil {
		cur, err := postrules.UnknownBlocks(text, cm.KeepBlocks, cm.DropBlocks)
		if err != nil {
			return res, err
		}
		// Blocks held out by the last sync are no longer in the instruction
		// file; their names come from the pending record.
		pend := rc.loadPending()
		acc.AcceptedText = pend.Text
		for _, b := range append(pend.Blocks, cur...) {
			if !slices.Contains(acc.DropBlocks, b) && !slices.Contains(cm.KeepBlocks, b) && !slices.Contains(cm.DropBlocks, b) {
				acc.DropBlocks = append(acc.DropBlocks, b)
			}
		}
	}
	plan, err := p.Rules.PlanAccept(rc.agentCtx(text))
	if err != nil {
		return res, err
	}
	var planLines []string
	if plan != nil {
		planLines = plan.Describe()
	}

	if len(acc.DropBlocks)+len(acc.AcceptedText)+len(planLines) == 0 {
		say("nothing to accept")
	} else {
		var extra func(*yaml.Node) error
		if len(planLines) > 0 {
			extra = plan.Apply
		}
		if err := config.Accept(cfgPath, env.Home, name, p.Driver.InstructionAlias(), acc, extra); err != nil {
			return res, err
		}
		if len(acc.DropBlocks) > 0 {
			say("accepted: instruction_file drop_blocks += %s", strings.Join(acc.DropBlocks, ", "))
		}
		if len(acc.AcceptedText) > 0 {
			say("accepted: instruction_file accepted_text += %s", quoteAll(acc.AcceptedText))
		}
		for _, l := range planLines {
			say("%s", l)
		}
		if cfg, err = config.Load(cfgPath, env.Home); err != nil {
			return res, err
		}
		p, _ = findProfile(cfg, name)
	}

	s := &syncer{env: env, cfg: cfg, version: "accept"}
	m, err := backup.Create(env.StateDir, name, env.now(), pa.targets(), "accept")
	if err != nil {
		return res, fmt.Errorf("backup: %w", err)
	}
	// Marked before any file changes: if accept is killed, the backup says so and
	// automatic pruning leaves it alone.
	if err := markUnfinished(env.StateDir, name, m.ID); err != nil {
		if rerr := backup.Remove(env.StateDir, name, m.ID); rerr != nil {
			say("warning: could not remove the unusable backup %s: %s", m.ID, failureReason(rerr))
		}
		res.Status = StatusFailed
		res.Err = fmt.Errorf("backup: could not mark it as unfinished: %w", err)
		return res, res.Err
	}
	res.BackupID = m.ID
	say("backup %s", m.ID)
	fail := func(err error) (ProfileResult, error) {
		res.Status, res.Err = StatusFailed, err
		lines, restored := s.rollbackResult(p, pa, m)
		for _, l := range lines {
			say("%s", l)
		}
		if restored {
			unmarkBackup(env, name, m.ID, say)
		} else {
			say("backup %s stays marked as from a run that did not finish: automatic pruning will not delete it", m.ID)
		}
		return res, err
	}
	pa = env.pathsOf(p)
	rc = ruleCtx{env: env, p: p, pa: pa, write: true, useSnapshot: true}
	lines, needs, err := rc.apply()
	res.Lines = append(res.Lines, lines...)
	res.NeedsReview = needs
	if err != nil {
		return fail(err)
	}
	vlines, err := verify(env, m, pa, p)
	res.Lines = append(res.Lines, vlines...)
	if err != nil {
		return fail(fmt.Errorf("verify: %w", err))
	}
	res.Status = StatusOK
	if len(needs) > 0 {
		res.Status = StatusNeedsReview
	}
	updateLastSync(env, name, res)
	unmarkBackup(env, name, m.ID, say)
	return res, nil
}

func quoteAll(l []string) string {
	q := make([]string, len(l))
	for i, s := range l {
		q[i] = fmt.Sprintf("%q", s)
	}
	return strings.Join(q, ", ")
}
