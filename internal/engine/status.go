package engine

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/markers"
)

// ProfileStatus is the read-only state of a profile.
type ProfileStatus struct {
	Name     string
	Root     string
	LastSync *LastSync
	Drift    []string // post-rule drift found in the current files
	Backups  []string
	// Unfinished are the backups taken by a sync that did not finish.
	Unfinished []string
}

// Status reports, per profile, the last sync, drift from the configured
// post-rules and the available backups. It never writes.
func Status(env Env, cfg *config.Config, names []string) ([]ProfileStatus, error) {
	if len(cfg.Profiles) == 0 {
		return nil, config.ErrNoProfiles
	}
	profiles, err := selected(cfg, names)
	if err != nil {
		return nil, err
	}
	var out []ProfileStatus
	for _, p := range profiles {
		st := ProfileStatus{Name: p.Name, Root: p.Root}
		st.LastSync = readLastSync(env, p.Name)
		if st.Backups, err = backup.List(env.StateDir, p.Name); err != nil {
			return nil, err
		}
		for _, id := range st.Backups {
			if backup.IsUnfinished(env.StateDir, p.Name, id) {
				st.Unfinished = append(st.Unfinished, id)
			}
		}
		st.Drift = drift(env, cfg, p, st.LastSync)
		out = append(out, st)
	}
	return out, nil
}

func drift(env Env, cfg *config.Config, p config.Profile, last *LastSync) []string {
	pa := env.pathsOf(p)
	pr := p.PostRules
	name := p.Driver.InstructionFile()
	var d []string
	add := func(format string, a ...any) { d = append(d, fmt.Sprintf(format, a...)) }

	// Held-out blocks and text are no longer in the instruction file, so the
	// file alone cannot show them: the pending record and the last sync do.
	pend := ruleCtx{env: env, p: p}.loadPending()
	for _, b := range pend.Blocks {
		add("pending: block %s was held out of %s by the last sync (run accept)", b, name)
	}
	if len(pend.Text) > 0 {
		add("pending: new unmarked text was held out of %s by the last sync (first line: %q); run accept", name, truncate(pend.Text[0], 80))
	}
	if last != nil {
		switch last.Status {
		case StatusRunning:
			add("last sync is recorded as in progress since %s (backup %s): it is running now or was interrupted (killed, power loss); if nothing is running the profile may be half-written: check it, restore that backup if needed, then sync again", last.Time.Format("2006-01-02T15:04:05Z07:00"), orNone(last.BackupID))
		case StatusFailed:
			add("last sync failed (%s): %s", last.Time.Format("2006-01-02T15:04:05Z07:00"), last.Error)
		}
	}
	if last != nil && last.Status == StatusNeedsReview {
		add("last sync ended needs_review: %s", strings.Join(last.NeedsReview, "; "))
	}
	if cm := pr.InstructionFile; cm != nil {
		data, err := os.ReadFile(pa.instr)
		if err != nil {
			add("%s does not exist", name)
		} else if nodes, err := markers.Parse(string(data)); err != nil {
			add("%s: %v", name, err)
		} else {
			var walk func([]markers.Node)
			walk = func(ns []markers.Node) {
				for _, n := range ns {
					switch {
					case n.Name == "":
					case slices.Contains(cm.DropBlocks, n.Name):
						add("%s: block %s is present but listed in drop_blocks", name, n.Name)
					case !slices.Contains(cm.KeepBlocks, n.Name):
						add("%s: block %s is in neither keep_blocks nor drop_blocks", name, n.Name)
					}
					walk(n.Children)
				}
			}
			walk(nodes)
		}
	}
	return append(d, p.Rules.Drift(ruleCtx{env: env, p: p, pa: pa}.agentCtx(""))...)
}

func orNone(id string) string {
	if id == "" {
		return "none"
	}
	return id
}
