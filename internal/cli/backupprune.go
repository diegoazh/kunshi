package cli

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/engine"
	"github.com/diegoazh/kunshi/internal/runlock"
)

// backupDefaults is the default backups block as the notices print it, built
// from the loader's own defaults so it cannot drift from them.
var backupDefaults = fmt.Sprintf("auto_prune: %t, keep: %d", config.DefaultAutoPrune, config.DefaultKeep)

func profilesWord(names []string) string {
	if len(names) == 1 {
		return "profile " + names[0]
	}
	return "profiles " + strings.Join(names, ", ")
}

// missingBackups lists the configured profiles that have no backups block.
func missingBackups(cfg *config.Config) []string {
	var out []string
	for _, p := range cfg.Profiles {
		if !p.HasBackupsBlock() {
			out = append(out, p.Name)
		}
	}
	return out
}

// ensureBackupSettings writes the default backups block into every profile
// that lacks one, before anything is run or pruned, and says so. The caller
// holds the run lock. With dry set it writes nothing and says what it would
// do. A config that cannot be written is a warning: the defaults apply anyway.
func ensureBackupSettings(rt Runtime, cfg *config.Config, path string, dry bool, stdout, stderr io.Writer) {
	missing := missingBackups(cfg)
	if len(missing) == 0 {
		return
	}
	if dry {
		fmt.Fprintf(stdout, "would add backups settings to %s (%s) in %s\n", profilesWord(missing), backupDefaults, path)
		return
	}
	added, err := config.EnsureBackups(path, rt.Env.Home)
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "warning: could not add backups settings to %s in %s (%v); using the defaults (%s)\n", profilesWord(missing), path, err, backupDefaults)
	case len(added) > 0:
		fmt.Fprintf(stdout, "added backups settings to %s (%s); edit %s to change them\n", profilesWord(added), backupDefaults, path)
	}
}

func runBackup(rt Runtime, rest []string, stdout, stderr io.Writer) int {
	const actions = "prune"
	if len(rest) == 0 {
		fmt.Fprintf(stderr, "backup: an action is required (%s); see 'kunshi help'\n", actions)
		return ExitError
	}
	switch action := rest[0]; action {
	case "help", "-h", "--help":
		fmt.Fprintf(stdout, "usage of backup: kunshi backup ACTION [options]\nactions: %s\nadd -h to an action to list its options.\n", actions)
		return ExitOK
	case "prune":
		return runBackupPrune(rt, rest[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "backup: unknown action %q (%s)\n", action, actions)
		return ExitError
	}
}

func runBackupPrune(rt Runtime, rest []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backup prune", flag.ContinueOnError)
	var profiles multi
	var cfgPath string
	var keep int
	var keepSet, dry, yes bool
	fs.Var(&profiles, "profile", "prune only profile `NAME` (repeatable); a name that is not in the config prunes its leftover backups")
	fs.IntVar(&keep, "keep", 0, "keep the newest `N` backups of each profile for this run (N >= 1), instead of its configured keep")
	fs.BoolVar(&dry, "dry-run", false, "print the plan and delete nothing")
	fs.BoolVar(&yes, "yes", false, "delete without asking (needed when there is no terminal)")
	configFlag(fs, rt, &cfgPath)
	pos, code, done := parseFlags(fs, "backup prune", rest, false, stdout, stderr)
	if done {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "backup prune: unexpected argument %q\n", pos[0])
		return ExitError
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "keep" {
			keepSet = true
		}
	})
	if keepSet && keep < 1 {
		fmt.Fprintln(stderr, "backup prune: --keep must be an integer >= 1")
		return ExitError
	}

	// Like sync --dry-run, a dry run writes nothing, so it takes no lock and
	// works while another run holds it.
	if !dry {
		lock, err := runlock.Acquire(rt.Env.StateDir)
		if err != nil {
			fmt.Fprintf(stderr, "backup prune: %v\n", err)
			return ExitError
		}
		defer lock.Release()
		if err := recoverRuns(rt, cfgPath, "", "", stdout); err != nil {
			fmt.Fprintf(stderr, "backup prune: %v\n", err)
			return ExitError
		}
	}
	cfg, err := config.Load(cfgPath, rt.Env.Home)
	if err != nil {
		fmt.Fprintf(stderr, "config: %v\n(see examples/config.yaml in the kunshi repository)\n", err)
		return ExitError
	}
	ensureBackupSettings(rt, cfg, cfgPath, dry, stdout, stderr)
	plan, err := engine.PlanPrune(rt.Env, cfg, engine.PruneOptions{Profiles: profiles, Keep: keep})
	if err != nil {
		fmt.Fprintf(stderr, "backup prune: %v\n", err)
		return ExitError
	}
	printPlan(stdout, plan)
	n, size := plan.DropCount(), plan.DropSize()
	switch {
	case n == 0:
		fmt.Fprintln(stdout, "nothing to delete")
		return ExitOK
	case dry:
		fmt.Fprintln(stdout, "dry-run: nothing was deleted")
		return ExitOK
	case !yes:
		if rt.Stdin == nil || rt.StdinIsTerminal == nil || !rt.StdinIsTerminal() {
			fmt.Fprintln(stderr, "backup prune: not a terminal, so nothing was asked and nothing was deleted; add --yes to delete what the plan lists, or --dry-run to only look")
			return ExitError
		}
		ok, err := askNoDefault(bufio.NewReader(rt.Stdin), stdout, fmt.Sprintf("Delete %s (%s)? [y/N] ", backupsWord(n), formatBytes(size)))
		if err != nil {
			fmt.Fprintf(stderr, "backup prune: %v; nothing was deleted\n", err)
			return ExitError
		}
		if !ok {
			fmt.Fprintln(stdout, "nothing was deleted")
			return ExitOK
		}
	}
	code = ExitOK
	var removed int
	var freed int64
	for _, o := range engine.ExecutePrune(rt.Env, plan) {
		if o.Removed > 0 {
			fmt.Fprintf(stdout, "%s: removed %s (%s)\n", o.Name, backupsWord(o.Removed), formatBytes(o.Freed))
		}
		for _, w := range o.Warnings {
			fmt.Fprintf(stderr, "backup prune: %s\n", w)
			code = ExitError
		}
		removed += o.Removed
		freed += o.Freed
	}
	fmt.Fprintf(stdout, "total: removed %s (%s)\n", backupsWord(removed), formatBytes(freed))
	return code
}

// printPlan shows, per profile, what is kept and what would be deleted.
func printPlan(w io.Writer, pl *engine.PrunePlan) {
	for _, r := range pl.Profiles {
		scope := fmt.Sprintf("keeps %d", r.Keep)
		if !r.InConfig {
			scope = fmt.Sprintf("not in the config; keeps %d", r.Keep)
		}
		fmt.Fprintf(w, "\n%s (%s)\n", r.Name, scope)
		protected := map[string]bool{}
		for _, id := range r.Protected {
			protected[id] = true
		}
		line := func(verb string, b engine.BackupInfo, note string) {
			size := formatBytes(b.Size)
			if b.SizeErr != nil {
				size = "size unknown"
			}
			fmt.Fprintf(w, "  %-6s  %s  %s  %s%s\n", verb, b.ID, formatAge(pl.Now.Sub(b.Created)), size, note)
		}
		for _, b := range r.Kept {
			note := ""
			switch {
			case b.ID == r.LastSync:
				note = "  (last sync: always kept)"
			case protected[b.ID]:
				note = "  (protected: always kept)"
			}
			line("keep", b, note+unfinishedNote(b))
		}
		for _, b := range r.Drop {
			line("delete", b, unfinishedNote(b))
		}
		if len(r.Ignored) > 0 {
			fmt.Fprintf(w, "  left alone (not backups): %s\n", strings.Join(r.Ignored, ", "))
		}
		fmt.Fprintf(w, "  delete %s (%s), keep %d\n", backupsWord(r.DropCount()), formatBytes(r.DropSize()), len(r.Kept))
	}
	if len(pl.Orphans) > 0 {
		fmt.Fprintln(w, "\nnot in the config (never deleted unless named with --profile NAME):")
		for _, o := range pl.Orphans {
			if !o.Valid {
				fmt.Fprintf(w, "  %s: ignored (not a usable profile name)\n", o.Name)
				continue
			}
			fmt.Fprintf(w, "  %s: %s; to prune them run: kunshi backup prune --profile %s\n", o.Name, backupsWord(o.Count), o.Name)
		}
	}
	fmt.Fprintf(w, "\ntotal: delete %s (%s)\n", backupsWord(pl.DropCount()), formatBytes(pl.DropSize()))
}

// unfinishedNote labels a backup taken by a run that did not finish: it may
// be the only copy of the profile before that run.
func unfinishedNote(b engine.BackupInfo) string {
	if b.Unfinished {
		return "  (from a run that did not finish)"
	}
	return ""
}

func backupsWord(n int) string {
	if n == 1 {
		return "1 backup"
	}
	return fmt.Sprintf("%d backups", n)
}

// askNoDefault asks a yes/no question whose default (Enter) is no.
func askNoDefault(in *bufio.Reader, out io.Writer, prompt string) (bool, error) {
	for {
		fmt.Fprint(out, prompt)
		s, err := readLine(in)
		if err != nil {
			return false, fmt.Errorf("input ended before the question was answered")
		}
		switch strings.ToLower(s) {
		case "y", "yes":
			return true, nil
		case "", "n", "no":
			return false, nil
		}
		fmt.Fprintln(out, "please answer y or n")
	}
}

// formatBytes shows a size in the largest binary unit that keeps it >= 1.
func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	v, suffix := float64(n), "KiB"
	for _, s := range []string{"KiB", "MiB", "GiB"} {
		suffix = s
		v /= unit
		if v < unit {
			break
		}
	}
	return fmt.Sprintf("%.1f %s", v, suffix)
}

// formatAge shows how old something is: "48 days old".
func formatAge(d time.Duration) string {
	n, unit := int64(d/(24*time.Hour)), "day"
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		n, unit = int64(d/time.Minute), "minute"
	case d < 24*time.Hour:
		n, unit = int64(d/time.Hour), "hour"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s old", n, unit)
}
