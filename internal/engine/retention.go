package engine

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/config"
)

// Retention: which backups of a profile are kept and which are deleted. Both
// the automatic pruning after a sync and `kunshi backup prune` plan with
// planRetention and delete with deleteBackup.

var (
	// deleteBackup removes one backup link-safely; a variable so tests can fail it.
	deleteBackup = backup.Delete
	// backupSize measures a backup; a variable so tests can fail it.
	backupSize = backup.Size
	// markUnfinished and clearUnfinished write and remove the marker of a sync
	// that has not finished; variables so tests can fail them.
	markUnfinished  = backup.MarkUnfinished
	clearUnfinished = backup.ClearUnfinished
	// restoreBackup puts a backup back for a rollback; a variable so tests can fail it.
	restoreBackup = backup.Restore
)

// BackupInfo describes one backup for a plan.
type BackupInfo struct {
	ID      string
	Created time.Time // from the ID
	Size    int64     // bytes of regular files; 0 when SizeErr is set or sizes were not measured
	SizeErr error
	// Unfinished is set when the sync that took the backup did not finish.
	Unfinished bool
}

// ProfileRetention is the retention plan of one profile.
type ProfileRetention struct {
	Name     string
	InConfig bool
	Keep     int
	Kept     []BackupInfo // oldest first
	// Protected are the backups kept beyond Keep only because they are
	// protected: the backup the last sync recorded (LastSync) and any extra IDs
	// the plan was asked to protect.
	Protected []string
	// LastSync is the backup the last-sync record names, when that is one of
	// Protected; empty otherwise.
	LastSync string
	Drop     []BackupInfo // oldest first
	Ignored  []string     // entries of the folder that are not backups; never touched
	// Unfinished are the backups of syncs that did not finish. A plan for the
	// automatic pruning leaves them out of Kept and Drop (never deleted, not
	// counted against keep); the manual plan has them in Kept or Drop as well.
	Unfinished []string
}

// DropCount is how many backups the plan deletes.
func (r ProfileRetention) DropCount() int { return len(r.Drop) }

// DropSize is the total size of the backups the plan deletes.
func (r ProfileRetention) DropSize() int64 {
	var n int64
	for _, b := range r.Drop {
		n += b.Size
	}
	return n
}

// planOptions selects how planRetention plans.
type planOptions struct {
	// Sizes measures the size of each backup in the plan.
	Sizes bool
	// Manual plans for the command that asks the owner. Unfinished backups then
	// take part in the keep rule and are labelled. Left false (the automatic
	// pruning) they are left out of the plan entirely.
	Manual bool
}

// planRetention keeps the newest keep backups of a profile, plus the one its
// last-sync record names and the extra IDs, and plans to delete the rest.
// Sizes are measured only when opts.Sizes is set.
//
// A backup of a run that did not finish is the only copy of the profile as it
// was before that run, so it is never planned for deletion on its own. In both
// modes it is listed in Unfinished. In manual mode it takes part in the normal
// keep rule and is labelled, so the confirmation shows it. In automatic mode it
// is left out of Kept and Drop altogether: never deleted, never counted
// against keep.
func planRetention(env Env, name string, keep int, extraProtect []string, opts planOptions) (ProfileRetention, error) {
	pl := ProfileRetention{Name: name, Keep: keep}
	l, err := backup.ListIDs(env.StateDir, name)
	if err != nil {
		return pl, err
	}
	pl.Ignored = l.Ignored
	var ids []string // the backups the keep rule applies to
	for _, id := range l.IDs {
		unfinished := backup.IsUnfinished(env.StateDir, name, id)
		if unfinished {
			pl.Unfinished = append(pl.Unfinished, id)
		}
		if !unfinished || opts.Manual {
			ids = append(ids, id)
		}
	}
	protect := slices.Clone(extraProtect)
	lastSync := ""
	if ls := readLastSync(env, name); ls != nil && ls.BackupID != "" {
		lastSync = ls.BackupID
		protect = append(protect, lastSync)
	}
	sel := backup.Select(ids, keep, protect...)
	pl.Protected = sel.Protected
	if slices.Contains(sel.Protected, lastSync) {
		pl.LastSync = lastSync
	}
	info := func(id string) BackupInfo {
		b := BackupInfo{ID: id}
		b.Created, _ = backup.IDTime(id)
		b.Unfinished = slices.Contains(pl.Unfinished, id)
		if opts.Sizes {
			b.Size, b.SizeErr = backupSize(env.StateDir, name, id)
			if b.SizeErr != nil {
				b.Size = 0
			}
		}
		return b
	}
	for _, id := range sel.Kept {
		pl.Kept = append(pl.Kept, info(id))
	}
	for _, id := range sel.Drop {
		pl.Drop = append(pl.Drop, info(id))
	}
	return pl, nil
}

// oldBackups is "1 old backup" or "3 old backups".
func oldBackups(n int) string {
	if n == 1 {
		return "1 old backup"
	}
	return fmt.Sprintf("%d old backups", n)
}

// autoPrune is the pruning after a sync that ended OK: it keeps the newest
// keep backups of the profile (the one this sync took counts as the newest)
// and always the one the last-sync record names. A backup of a sync that did
// not finish is never deleted and does not count against keep. One backup that cannot be
// deleted is a warning, never a failed sync. It says nothing when nothing was
// removed and nothing went wrong.
func (s *syncer) autoPrune(p config.Profile, res *ProfileResult) {
	say := func(format string, a ...any) { res.Lines = append(res.Lines, fmt.Sprintf(format, a...)) }
	keep := p.KeepBackups()
	pl, err := planRetention(s.env, p.Name, keep, []string{res.BackupID}, planOptions{})
	if err != nil {
		say("warning: could not list the backups to prune (%s)", failureReason(err))
		return
	}
	removed := 0
	for _, b := range pl.Drop {
		if err := deleteBackup(s.env.StateDir, p.Name, b.ID); err != nil {
			say("warning: could not remove old backup %s: %s", b.ID, failureReason(err))
			continue
		}
		removed++
	}
	if removed > 0 {
		say("removed %s (keeps %d)", oldBackups(removed), keep)
	}
	for _, id := range pl.Unfinished {
		say("kept %s: from a run that did not finish, so it is never pruned automatically (see `kunshi status`; `kunshi backup prune` can delete it)", id)
	}
	if len(pl.Ignored) > 0 {
		say("left alone in the backups folder (not backups): %s", strings.Join(pl.Ignored, ", "))
	}
}

// PruneOptions selects what `kunshi backup prune` plans.
type PruneOptions struct {
	// Profiles are the profiles to prune; empty means every configured one.
	// A name that is not configured is an orphan, pruned only because it was named.
	Profiles []string
	// Keep, when not 0, replaces each profile's keep for this run.
	Keep int
}

// Orphan is a folder of backups whose name is not a configured profile.
type Orphan struct {
	Name  string
	Count int  // backups in it
	Valid bool // a usable profile name, so it can be named with --profile
}

// PrunePlan is what `kunshi backup prune` would do.
type PrunePlan struct {
	Now      time.Time
	Profiles []ProfileRetention
	Orphans  []Orphan // not configured and not named: listed, never deleted
}

// DropCount is how many backups the whole plan deletes.
func (pl *PrunePlan) DropCount() int {
	n := 0
	for _, p := range pl.Profiles {
		n += p.DropCount()
	}
	return n
}

// DropSize is the total size of everything the plan deletes.
func (pl *PrunePlan) DropSize() int64 {
	var n int64
	for _, p := range pl.Profiles {
		n += p.DropSize()
	}
	return n
}

// PlanPrune plans the manual pruning. It ignores auto_prune: running the
// command is the explicit request. It writes nothing.
func PlanPrune(env Env, cfg *config.Config, opts PruneOptions) (*PrunePlan, error) {
	if len(cfg.Profiles) == 0 {
		return nil, config.ErrNoProfiles
	}
	pl := &PrunePlan{Now: env.now()}
	named := map[string]bool{}
	var order []string
	if len(opts.Profiles) == 0 {
		for _, p := range cfg.Profiles {
			order = append(order, p.Name)
		}
	}
	for _, n := range opts.Profiles {
		if !config.ValidName(n) {
			return nil, fmt.Errorf("invalid profile name %q: use letters, digits, '.', '_' or '-', starting with a letter or digit", n)
		}
		if !slices.Contains(order, n) {
			order = append(order, n)
		}
	}
	existing, err := backup.ProfilesWithBackups(env.StateDir)
	if err != nil {
		return nil, err
	}
	for _, n := range order {
		keep := opts.Keep
		p, err := findProfile(cfg, n)
		inConfig := err == nil
		switch {
		case inConfig && keep == 0:
			keep = p.KeepBackups()
		case !inConfig && !slices.Contains(existing, n):
			return nil, fmt.Errorf("unknown profile %q: it is not in the config and has no backups in %s", n, env.StateDir)
		case keep == 0:
			keep = config.DefaultKeep
		}
		named[n] = true
		r, err := planRetention(env, n, keep, nil, planOptions{Sizes: true, Manual: true})
		if err != nil {
			return nil, fmt.Errorf("profile %s: %w", n, err)
		}
		r.InConfig = inConfig
		pl.Profiles = append(pl.Profiles, r)
	}
	for _, n := range existing {
		if _, err := findProfile(cfg, n); err == nil || named[n] {
			continue
		}
		o := Orphan{Name: n, Valid: config.ValidName(n)}
		if o.Valid {
			l, err := backup.ListIDs(env.StateDir, n)
			if err != nil {
				return nil, fmt.Errorf("profile %s: %w", n, err)
			}
			o.Count = len(l.IDs)
		}
		pl.Orphans = append(pl.Orphans, o)
	}
	return pl, nil
}

// PruneOutcome is what ExecutePrune did for one profile.
type PruneOutcome struct {
	Name     string
	Removed  int
	Freed    int64
	Warnings []string
}

// ExecutePrune deletes what the plan says. A backup that cannot be deleted is
// a warning and the rest go on. Each deletion re-checks, link-safely, that it
// is a backup directory directly under the profile's backups folder.
func ExecutePrune(env Env, pl *PrunePlan) []PruneOutcome {
	var out []PruneOutcome
	for _, r := range pl.Profiles {
		o := PruneOutcome{Name: r.Name}
		for _, b := range r.Drop {
			if err := deleteBackup(env.StateDir, r.Name, b.ID); err != nil {
				o.Warnings = append(o.Warnings, fmt.Sprintf("could not remove backup %s of %s: %s", b.ID, r.Name, failureReason(err)))
				continue
			}
			o.Removed++
			o.Freed += b.Size
		}
		out = append(out, o)
	}
	return out
}
