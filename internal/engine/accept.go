package engine

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/postrules"
)

// Accept records the user's review of upstream changes in the config file
// (instruction-file blocks the config did not mention become keep_blocks, the
// new text the last sync named becomes accepted_text, plus whatever the agent's
// own rules record), so their notices stop, and then reapplies the profile's
// post-rules. A failing rerun is restored from a fresh backup. It never runs
// gentle-ai.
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
		acc.KeepBlocks = cur
		if last := readLastSync(env, name); last != nil {
			for _, n := range last.Notices {
				if n.Kind != agents.NoticeText {
					continue
				}
				for _, l := range strings.Split(n.Subject, "\n") {
					if !slices.Contains(cm.AcceptedText, l) && !slices.Contains(acc.AcceptedText, l) {
						acc.AcceptedText = append(acc.AcceptedText, l)
					}
				}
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

	if len(acc.KeepBlocks)+len(acc.AcceptedText)+len(planLines) == 0 {
		say("nothing to accept")
	} else {
		var extra func(*yaml.Node) error
		if len(planLines) > 0 {
			extra = plan.Apply
		}
		if err := config.Accept(cfgPath, env.Home, name, p.Driver.InstructionAlias(), acc, extra); err != nil {
			return res, err
		}
		if len(acc.KeepBlocks) > 0 {
			say("accepted: instruction_file keep_blocks += %s", strings.Join(acc.KeepBlocks, ", "))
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
	for _, l := range pa.leftOut {
		say("%s is left out of this backup: %s", l.name, l.why)
	}
	fail := func(err error) (ProfileResult, error) {
		res.Status, res.Err = StatusFailed, err
		lines, links, restored := s.rollbackResult(p, pa, m)
		for _, l := range append(lines, links...) {
			say("%s", l)
		}
		unmarkIfRestored(env, name, m.ID, restored, say)
		return res, err
	}
	pa = env.pathsOf(p)
	rc = ruleCtx{env: env, p: p, pa: pa, write: true, useSnapshot: true}
	lines, notices, err := rc.apply()
	res.Lines = append(res.Lines, lines...)
	if err != nil {
		return fail(err)
	}
	vout, err := verify(env, m, pa, p)
	res.Lines = append(res.Lines, vout.Lines...)
	if err != nil {
		return fail(fmt.Errorf("verify: %w", err))
	}
	res.Status = StatusOK
	res.Notices = append(notices, vout.Notices...)
	if err := seenRefused(env, pa); err != nil {
		say("warning: the refused entries could not be recorded as seen (%s)", failureReason(err))
	}
	finishNotices(&res)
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
