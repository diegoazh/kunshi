// Package engine orchestrates a sync: preflight, backup, the stock gentle-ai
// run, outside-root reconcile, leak scan, post-rules and verification. It is
// agent-neutral: everything specific to an agent comes from its driver
// (internal/agents).
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/gaexec"
	"github.com/diegoazh/kunshi/internal/reconcile"
)

// Env carries everything that would otherwise be read from the real
// machine, so tests never touch the real HOME.
type Env struct {
	Home     string   // real HOME
	StateDir string   // tool-owned state (backups, per-profile gentle-ai homes, records)
	TempDir  string   // parent of temporary HOMEs; empty means os.TempDir()
	Environ  []string // environment for gentle-ai, usually os.Environ()
	GOOS     string   // empty means runtime.GOOS; selects the per-OS allowlists
	Now      func() time.Time
}

// runGentleAI runs the stock binary; a variable so tests can end a run in a
// way a fake gentle-ai cannot (cancelled, a process left running).
var runGentleAI = gaexec.Exec

func (e Env) goos() string {
	if e.GOOS != "" {
		return e.GOOS
	}
	return runtime.GOOS
}

// tempParent is the directory that holds temporary HOMEs.
func (e Env) tempParent() string {
	if e.TempDir != "" {
		return e.TempDir
	}
	return os.TempDir()
}

func (e Env) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// Outcome is the result of one profile.
type Outcome string

const (
	StatusOK     Outcome = "ok"
	StatusFailed Outcome = "failed"
	StatusDryRun Outcome = "dry-run"
	// StatusSkipped is a profile that never started because the run was
	// interrupted before its turn: no backup, no temporary HOME, no record.
	StatusSkipped Outcome = "skipped"
	// StatusRunning is only ever recorded in last-sync: a sync that has not
	// finished (running now, or interrupted by a kill or a power cut).
	StatusRunning Outcome = "in_progress"
)

// ProfileResult is the per-profile report. Err is set only for StatusFailed.
type ProfileResult struct {
	Name     string
	Status   Outcome
	Lines    []string
	Err      error
	BackupID string
	// Notices are the optional things to review; Recovery is what a failed run
	// did to put the profile back, and what it left.
	Notices  []agents.Notice
	Recovery []string
}

// SyncOptions selects what Sync does.
type SyncOptions struct {
	Profiles []string // empty means all
	DryRun   bool
}

// SyncReport is the outcome of Sync: default profile first, then extras.
type SyncReport struct {
	GentleAIVersion string
	Notes           []string // run-level messages (leftover cleanup)
	Results         []ProfileResult
}

// paths is everything the engine derives from a profile and its driver.
type paths struct {
	root  string
	instr string // the instruction file (CLAUDE.md, AGENTS.md)
	ap    agents.Profile
	p     config.Profile
	// remembered are the recorded entries that qualify for a backup now,
	// leftOut those that do not and recorded all of them.
	remembered []backup.Target
	leftOut    []leftOut
	recorded   []string
}

func (e Env) pathsOf(p config.Profile) paths {
	in, out := rememberedTargets(e, p.Name, p.Root, p.Driver.RuntimeEntries())
	return paths{root: p.Root, instr: filepath.Join(p.Root, p.Driver.InstructionFile()), ap: p.AgentProfile(e.Home), p: p,
		remembered: in, leftOut: out, recorded: rememberedNames(e, p.Name)}
}

// targets lists what a run may touch: the driver's managed files, the agent
// rules' extra targets and the remembered entries they do not already cover.
func (pa paths) targets() []backup.Target {
	t := append(pa.p.Driver.Targets(pa.ap), pa.p.Rules.Targets()...)
	covered := topNames(pa.root, t)
	for _, r := range pa.remembered {
		if !covered[filepath.Base(r.Path)] {
			t = append(t, r)
		}
	}
	return t
}

// allowed lists the paths a restore may write besides the profile root.
func (pa paths) allowed() []string {
	var a []string
	for _, t := range pa.targets() {
		a = append(a, t.Path)
	}
	// An older backup may hold an entry that no longer qualifies.
	for _, name := range pa.recorded {
		a = append(a, filepath.Join(pa.root, name))
	}
	return append(a, pa.p.Rules.Allowed()...)
}

func findProfile(cfg *config.Config, name string) (config.Profile, error) {
	for _, p := range cfg.Profiles {
		if p.Name == name {
			return p, nil
		}
	}
	return config.Profile{}, fmt.Errorf("unknown profile %q", name)
}

// selected returns the profiles to process: default first, then extras in config order.
func selected(cfg *config.Config, names []string) ([]config.Profile, error) {
	for _, n := range names {
		if _, err := findProfile(cfg, n); err != nil {
			return nil, err
		}
	}
	var def, extra []config.Profile
	for _, p := range cfg.Profiles {
		if len(names) > 0 && !slices.Contains(names, p.Name) {
			continue
		}
		if p.Default {
			def = append(def, p)
		} else {
			extra = append(extra, p)
		}
	}
	return append(def, extra...), nil
}

type syncer struct {
	env     Env
	cfg     *config.Config
	version string
	dryRun  bool
}

// Sync runs stock gentle-ai for each selected profile and applies post-rules.
// A non-nil error means nothing was attempted; per-profile failures are in the report.
func Sync(ctx context.Context, env Env, cfg *config.Config, opts SyncOptions) (*SyncReport, error) {
	if len(cfg.Profiles) == 0 {
		return nil, config.ErrNoProfiles
	}
	profiles, err := selected(cfg, opts.Profiles)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(cfg.GentleAI); err != nil || st.IsDir() {
		return nil, fmt.Errorf("gentle-ai binary %s is not usable", cfg.GentleAI)
	}
	version, err := gaexec.Version(ctx, cfg.GentleAI, env.Home, env.Environ)
	if err != nil {
		return nil, fmt.Errorf("gentle-ai version check failed: %w", err)
	}
	s := &syncer{env: env, cfg: cfg, version: version, dryRun: opts.DryRun}
	rep := &SyncReport{GentleAIVersion: version}
	if w := fsutil.ReadableByOthers(env.StateDir); w != "" {
		rep.Notes = append(rep.Notes, fmt.Sprintf("warning: the state directory %s can be read by %s, and backups and copies of agent state in it may hold tokens; this tool does not change an existing directory: restrict its access yourself or set KUNSHI_STATE_DIR to a private directory", env.StateDir, w))
	}
	if !opts.DryRun {
		// The caller holds the run lock, so no other run of this state
		// directory is live: whatever it left in the temp dir is a leftover.
		n, warns := sweepTemp(env.tempParent(), env.StateDir)
		if n > 0 {
			rep.Notes = append(rep.Notes, fmt.Sprintf("removed %d leftover temporary HOME(s) from an interrupted run", n))
		}
		rep.Notes = append(rep.Notes, warns...)
	}
	for _, p := range profiles {
		if ctx.Err() != nil {
			// Interrupted before this profile's turn: it must not start. No
			// backup, no temporary HOME, and its last-sync record stays as it was.
			rep.Results = append(rep.Results, ProfileResult{Name: p.Name, Status: StatusSkipped, Lines: []string{"skipped because the run was interrupted before this profile started: nothing was backed up, run or recorded for it"}})
			continue
		}
		rep.Results = append(rep.Results, s.profile(ctx, p))
	}
	return rep, nil
}

func (s *syncer) profile(ctx context.Context, p config.Profile) (res ProfileResult) {
	res = ProfileResult{Name: p.Name}
	pa := s.env.pathsOf(p)
	say := func(format string, a ...any) { res.Lines = append(res.Lines, fmt.Sprintf(format, a...)) }
	// recover is say for a line that a failed run also shows by default.
	recovered := func(format string, a ...any) {
		say(format, a...)
		res.Recovery = append(res.Recovery, res.Lines[len(res.Lines)-1])
	}
	// Warnings are only lines until the end, where they become notices too.
	defer func() { finishNotices(&res) }()
	var m *backup.Manifest
	var refusedBefore map[string]string
	backupLine := -1
	warned := false
	ran := false
	var topBefore map[string]bool
	// What a sync does not detect again stays on record until it is answered.
	previous := readLastSync(s.env, p.Name)
	record := func(r ProfileResult) {
		r.Notices = append(slices.Clone(r.Notices), carried(s.env, pa, previous, r.Notices)...)
		if err := s.recordLastSync(p.Name, r); err != nil && !warned {
			warned = true
			say("warning: the last-sync record of this profile could not be written (%s: %s); status may show an older result", lastSyncPath(s.env, p.Name), failureReason(err))
		}
	}
	// unmark removes the marker of the backup of this sync once the sync has
	// reached its end.
	unmark := func(id string) { unmarkBackup(s.env, p.Name, id, say) }
	fail := func(err error) ProfileResult {
		res.Status, res.Err = StatusFailed, err
		restored := false
		if m != nil {
			lines, links, ok := s.rollbackResult(p, pa, m)
			restored = ok
			for _, l := range append(lines, links...) {
				recovered("%s", l)
			}
		}
		if ran && !s.dryRun {
			if left := newTopLevel(topBefore, listTop(pa.root), pa); len(left) > 0 {
				recovered("new top-level entries of the profile root were left in place, since another program may have created them: %s", strings.Join(left, ", "))
			}
		}
		if !s.dryRun {
			// A rollback does not put a refused entry back, so what the run did
			// to it is asked about even now.
			res.Notices = append(res.Notices, refusedChanged(s.env, pa, refusedBefore)...)
			finishNotices(&res)
			record(res)
		}
		if m != nil {
			unmarkIfRestored(s.env, p.Name, m.ID, restored, recovered)
		}
		return res
	}
	if !s.dryRun {
		// A record that still says in_progress is a sync that did not finish.
		// This sync replaces it, and with it the id of the backup that one took.
		if prev := previous; prev != nil && prev.Status == StatusRunning {
			if prev.BackupID != "" {
				say("previous sync of this profile did not finish (its last-sync record said in_progress); the backup recorded for it is %s", prev.BackupID)
			} else {
				say("previous sync of this profile did not finish (its last-sync record said in_progress); no backup was recorded for it")
			}
		}
		// Recorded before anything changes: a kill or a power cut leaves this
		// record behind and status reports it.
		record(ProfileResult{Status: StatusRunning})
	}

	if err := s.preflight(p, pa); err != nil {
		return fail(err)
	}
	topBefore = listTop(pa.root)
	if s.dryRun {
		say("no backup (dry-run)")
	} else {
		var err error
		if m, err = backup.Create(s.env.StateDir, p.Name, s.env.now(), pa.targets(), s.version); err != nil {
			return fail(fmt.Errorf("backup: %w", err))
		}
		// Marked before anything else runs: if this sync is killed, the backup
		// says so and automatic pruning leaves it alone.
		if err := markUnfinished(s.env.StateDir, p.Name, m.ID); err != nil {
			taken := m
			m = nil // clearing m skips the rollback: nothing has changed yet
			if rerr := backup.Remove(s.env.StateDir, p.Name, taken.ID); rerr != nil {
				say("warning: could not remove the unusable backup %s: %s", taken.ID, failureReason(rerr))
			}
			return fail(fmt.Errorf("backup: could not mark it as unfinished: %w", err))
		}
		res.BackupID = m.ID
		say("backup %s", m.ID)
		backupLine = len(res.Lines) - 1
		record(ProfileResult{Status: StatusRunning, BackupID: m.ID})
		for _, l := range pa.leftOut {
			res.Notices = append(res.Notices, agents.Notice{Kind: agents.NoticeNotBackedUp, Subject: l.name, Text: fmt.Sprintf("%s is left out of this backup: %s", l.name, l.why)})
		}
	}

	args := []string{"sync", "--agent", p.Agent}
	if s.dryRun {
		args = append(args, "--dry-run")
	}
	opts := gaexec.Options{Bin: s.cfg.GentleAI, Args: args, Home: s.env.Home, Environ: s.env.Environ, Drop: p.Driver.EnvDrop()}
	var ex *extraHome
	if !p.Default {
		var err error
		if ex, err = s.prepareExtra(p, pa); err != nil {
			return fail(err)
		}
		defer func() {
			if err := ex.cleanup(); err != nil {
				res.Lines = append(res.Lines, fmt.Sprintf("warning: could not remove the temporary HOME %s: %v (it may hold a copy of agent state; delete it by hand)", ex.work, err))
			}
		}()
		opts.Home, opts.GentleAIHome, opts.TempDir, opts.Isolated, opts.Set = ex.home, ex.gaiHome, ex.tmp, true, ex.layout.Env
	}
	if err := checkIsolation(p, pa, opts); err != nil {
		return fail(err)
	}
	var watched map[string]map[string]bool
	if ex != nil {
		watched = snapshotWatched(ex.layout.Watch)
	}
	if !s.dryRun {
		refusedBefore = refusedNow(s.env, pa)
	}
	ran = true
	out, err := runGentleAI(ctx, opts)
	if err != nil {
		// A cancelled run did not fail because of a link: no hint for it.
		if ctx.Err() == nil {
			for _, hint := range linkedFileHints(pa) {
				recovered("%s", hint)
			}
		}
		return fail(fmt.Errorf("gentle-ai: %w", err))
	}
	say("gentle-ai: %s sync ok", s.version)
	if out.Lingering {
		// Not a failure and never stopped by this tool, but anything it still
		// writes is outside the backup, so the backup is kept below.
		say("warning: a process started by gentle-ai was still running after it exited and may still write to the profile; this tool did not stop it")
	}

	note := func(kind, subject, format string, a ...any) {
		res.Notices = append(res.Notices, agents.Notice{Kind: kind, Subject: subject, Text: fmt.Sprintf(format, a...)})
	}
	if !s.dryRun && ex != nil {
		allow := append(append(p.Driver.Allowlist(s.env.goos()), skipEntries(ex.layout.Skip)...), reconcile.SharedAllowlist(s.env.goos())...)
		var merge reconcile.MergeFunc
		if ex.outside != nil {
			merge = func() (string, error) {
				line, notices, err := ex.outside.Merge(ex.home)
				res.Notices = append(res.Notices, notices...)
				return line, err
			}
		}
		rr, err := reconcile.Reconcile(ex.home, allow, merge)
		if err != nil {
			return fail(fmt.Errorf("reconcile: %w", err))
		}
		say("%s", describeReconcile(rr))
		for _, file := range rr.Unknown {
			note(agents.NoticeOutsideFile, file, "gentle-ai wrote a file outside the profile that was not kept: %s", file)
		}
		for dir, before := range watched {
			if nl := newNames(before, listTop(dir)); len(nl) > 0 {
				say("new entries next to the profile root in %s: %s (not backed up)", dir, strings.Join(nl, ", "))
				for _, name := range nl {
					note(agents.NoticeNotBackedUp, name, "new entry next to the profile root in %s is not backed up: %s", dir, name)
				}
			}
		}
		lines, notices, err := s.fixTempPaths(m, pa, ex, newTopLevel(topBefore, listTop(pa.root), pa))
		res.Lines = append(res.Lines, lines...)
		res.Notices = append(res.Notices, notices...)
		if err != nil {
			return fail(err)
		}
	}

	rc := ruleCtx{env: s.env, p: p, pa: pa, write: !s.dryRun, dry: s.dryRun, useSnapshot: s.dryRun}
	if m != nil {
		pre, _, _ := m.Blob(s.env.StateDir, pa.instr)
		preText := string(pre)
		rc.preText = &preText
	}
	lines, notices, err := rc.apply()
	res.Lines = append(res.Lines, lines...)
	res.Notices = append(res.Notices, notices...)
	if err != nil {
		return fail(err)
	}
	var newTop []string
	if !s.dryRun {
		newTop = newTopLevel(topBefore, listTop(pa.root), pa)
		vout, err := verify(s.env, m, pa, p)
		res.Lines = append(res.Lines, vout.Lines...)
		res.Notices = append(res.Notices, vout.Notices...)
		if err != nil {
			return fail(fmt.Errorf("verify: %w", err))
		}
		if len(newTop) > 0 {
			say("new top-level path in profile root: %s", strings.Join(newTop, ", "))
		}
		roots := []string{pa.root}
		if c, err := fsutil.Canonical(pa.root); err == nil {
			roots = append(roots, c)
		}
		if ex != nil {
			for _, home := range []string{ex.home, ex.rawHome} {
				roots = append(roots, filepath.Join(home, filepath.FromSlash(p.Driver.ConfigRootRel())))
			}
		}
		listed := attributed(out.Output, roots)
		res.Notices = append(res.Notices, s.remember(pa, unmanaged(pa, newTop, listed), listed)...)
	}

	// A run that left every backed-up file byte-identical to its pre-run
	// bytes (and created nothing) has nothing to restore: drop its backup.
	// Anything changed and any failure keep it.
	copiesKept := true
	if !s.dryRun && m != nil {
		// Linked content counts: gentle-ai may have written through a link.
		if changed, err := backup.Changed(m); err == nil && len(changed) == 0 && len(m.LinkedChanged()) == 0 && !out.Lingering && len(newTop) == 0 {
			link, attention := m.SummarizeLinks(s.env.StateDir, false)
			if backup.Remove(s.env.StateDir, p.Name, m.ID) == nil {
				res.Lines[backupLine] = "no changes; backup removed"
				res.BackupID = ""
				copiesKept = false
				if link != "" {
					say("%s", link)
				}
				if attention {
					note(agents.NoticeLinked, "links", "%s", link)
				}
			}
		}
	}
	if copiesKept && m != nil {
		link, attention := m.SummarizeLinks(s.env.StateDir, true)
		if link != "" {
			say("%s", link)
		}
		if attention {
			note(agents.NoticeLinked, "links", "%s", link)
		}
	}

	if s.dryRun {
		res.Status = StatusDryRun
		return res
	}
	res.Status = StatusOK
	res.Notices = append(res.Notices, refusedChanged(s.env, pa, refusedBefore)...)
	finishNotices(&res)
	record(res)
	// The sync reached its end (a backup an unchanged sync removed has
	// nothing left to mark).
	if res.BackupID != "" {
		unmark(res.BackupID)
	}
	// Pruning follows the record, so the backup it names is the one this
	// sync just took. Only a clean result prunes: a failure keeps every
	// backup.
	if p.AutoPrune() {
		s.autoPrune(p, &res)
	}
	return res
}

// finishNotices turns the warning lines into notices, names the profile in
// every notice and is safe to call again.
func finishNotices(res *ProfileResult) {
	for _, l := range res.Lines {
		if !strings.HasPrefix(l, "warning: ") && !strings.HasPrefix(l, "previous sync of this profile did not finish") {
			continue
		}
		if !slices.ContainsFunc(res.Notices, func(n agents.Notice) bool { return n.Text == l }) {
			res.Notices = append(res.Notices, agents.Notice{Kind: agents.NoticeWarning, Text: l})
		}
	}
	for i := range res.Notices {
		res.Notices[i].Profile = res.Name
	}
}

// unmarkBackup removes the marker of a backup once the run that took it has
// reached its end. A marker that cannot be removed only keeps the backup out of
// pruning, so it is a warning.
func unmarkBackup(env Env, profile, id string, say func(string, ...any)) {
	if err := clearUnfinished(env.StateDir, profile, id); err != nil {
		say("warning: could not remove the unfinished marker of backup %s (%s); automatic pruning will keep it until `kunshi backup prune` deletes it", id, failureReason(err))
	}
}

// unmarkIfRestored ends the sync for the marker of a backup after a rollback.
// Only a rollback that completed does that: after a failed or interrupted one
// the backup is still the only copy of the profile as it was, so it stays
// marked and out of pruning.
func unmarkIfRestored(env Env, profile, id string, restored bool, say func(string, ...any)) {
	if restored {
		unmarkBackup(env, profile, id, say)
		return
	}
	say("backup %s stays marked as from a run that did not finish: automatic pruning will not delete it", id)
}

func (s *syncer) preflight(p config.Profile, pa paths) error {
	st, err := os.Lstat(pa.root)
	switch {
	case err != nil:
		return fmt.Errorf("profile root: %w", err)
	case fsutil.LinkKind(pa.root) != "":
		// A symlink, or on Windows a junction (shown as an irregular file): the
		// documented rule is to configure the real directory.
		return fsutil.LinkedRootError(pa.root, fsutil.LinkKind(pa.root))
	case !st.IsDir():
		return fmt.Errorf("profile root %s is not a directory", pa.root)
	}
	if want := p.Driver.DefaultRoot(s.env.Home); p.Default && !fsutil.EqualPath(filepath.Clean(pa.root), want) {
		return fmt.Errorf("default %s profile root must be %s (stock gentle-ai writes there), got %s", p.Agent, want, pa.root)
	}
	return nil
}

// linkedInstructionHint explains a failed gentle-ai run when the profile's
// instruction file is a link. Stock gentle-ai 5.3.0 refuses to read a symlinked
// instruction file (observed for CLAUDE.md with Claude Code and for AGENTS.md
// with Codex and OpenCode: "refusing to read symlink") and fails the run, so
// that profile cannot be synced while the file is a link. This tool keeps the
// refusal and never replaces the link itself. It returns "" for any other file.
func linkedInstructionHint(instr string) string {
	target, ok := fsutil.LinkTarget(instr)
	if !ok {
		return ""
	}
	name := filepath.Base(instr)
	return fmt.Sprintf("%s is a symlink to %s: stock gentle-ai refuses to read a symlinked instruction file, which is the likely cause of this failure (seen with gentle-ai 5.3.0). To sync this profile, replace the link with a regular file (copy the linked content over it) and run again; this tool never replaces a link itself", name, target)
}

// linkedFileHints explains a failed gentle-ai run for every managed file in
// the profile root that is a link: besides the instruction file, stock
// gentle-ai 5.3.0 refuses to read a linked settings.json too ("refusing to
// read symlink", observed with Claude Code only), so any such file can be the
// cause. The text shown names no agent: it is the same for every driver.
// Linked directories are not refused (observed for skills/) and get no advice.
// Which file caused the failure is not known; the hint says "may".
func linkedFileHints(pa paths) []string {
	var out []string
	if h := linkedInstructionHint(pa.instr); h != "" {
		out = append(out, h)
	}
	for _, t := range pa.targets() {
		rel, err := filepath.Rel(pa.root, t.Path)
		if t.Dir || t.Path == pa.instr || err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		if target, ok := fsutil.LinkTarget(t.Path); ok {
			out = append(out, fmt.Sprintf("%s is a symlink to %s: stock gentle-ai may also refuse to read other managed files through a link (seen with gentle-ai 5.3.0 for a settings file), so this may be the cause of this failure. To sync this profile, replace the link with a regular file (copy the linked content over it) and run again; this tool never replaces a link itself", filepath.ToSlash(rel), target))
		}
	}
	return out
}

// rollbackResult restores the profile from its backup and returns the report
// lines, the one line about its links and whether the restore completed. Links
// are put back as links when needed; the content they lead to is never restored
// and the line says so.
func (s *syncer) rollbackResult(p config.Profile, pa paths, m *backup.Manifest) (lines, links []string, restored bool) {
	r, err := restoreBackup(s.env.StateDir, p.Name, m.ID, pa.root, pa.allowed(), true)
	if l, _ := m.SummarizeLinks(s.env.StateDir, true); l != "" {
		links = []string{l}
	}
	if err != nil {
		lines = []string{restoreFailureLine(err, filepath.Join(s.env.StateDir, "backups", p.Name, m.ID))}
		if r.Restored+r.Removed+r.Pruned > 0 {
			lines = append(lines, fmt.Sprintf("(%d files restored, %d removed, %d created files pruned before and around the failures)", r.Restored, r.Removed, r.Pruned))
		}
		return append(lines, r.OwnNotes...), links, false
	}
	lines = []string{fmt.Sprintf("restored profile from backup %s (%d files restored, %d removed, %d created files pruned)", m.ID, r.Restored, r.Removed, r.Pruned)}
	return append(lines, r.OwnNotes...), links, true
}

// restoreFailureLine is the report line for a rollback that did not complete.
// An incomplete restore already says that the backup is intact and where; any
// other error (a rejected manifest, a failed hash) is wrapped the same way.
func restoreFailureLine(err error, dir string) string {
	var inc *backup.IncompleteError
	if errors.As(err, &inc) {
		return "RESTORE INCOMPLETE: " + err.Error()
	}
	return fmt.Sprintf("RESTORE FAILED (%v); the backup is intact at %s", err, dir)
}

func describeReconcile(rr reconcile.Result) string {
	line := "reconcile: nothing kept outside the profile root"
	if rr.Merged != "" {
		line = "reconcile: " + rr.Merged
	}
	if n := len(rr.Discarded); n > 0 {
		line += fmt.Sprintf("; discarded %d global file(s)", n)
	}
	return line
}

// skipEntries turns link paths into reconcile entries (the link and, should
// the OS present it as a directory, everything below it).
func skipEntries(links []string) []reconcile.AllowEntry {
	var out []reconcile.AllowEntry
	for _, l := range links {
		out = append(out,
			reconcile.AllowEntry{Pattern: l, Action: reconcile.Skip, Reason: "link to the profile root"},
			reconcile.AllowEntry{Pattern: l + "/**", Action: reconcile.Skip, Reason: "below a link to the profile root"})
	}
	return out
}

// checkIsolation proves, before gentle-ai runs, that with the environment it
// will get it writes into the profile root and nowhere else.
func checkIsolation(p config.Profile, pa paths, o gaexec.Options) error {
	env := o.RunEnv()
	got := p.Driver.StockRoot(o.Home, func(k string) string { return gaexec.Lookup(env, k) })
	if !fsutil.SamePath(got, pa.root) {
		return fmt.Errorf("isolation check failed: stock gentle-ai would write to %s, not to the profile root %s", got, pa.root)
	}
	return nil
}

// extraHome is the temporary HOME of an extra profile.
type extraHome struct {
	work               string // the temporary directory that holds all of it
	home, gaiHome, tmp string // symlink-free paths handed to gentle-ai
	rawHome            string // home as created, before resolving symlinks
	layout             agents.Layout
	outside            agents.Outside
	cleanup            func() error
}

func (s *syncer) prepareExtra(p config.Profile, pa paths) (*extraHome, error) {
	work, err := fsutil.MkdirTempPrivate(s.env.tempParent(), tempPrefix)
	if err != nil {
		return nil, err
	}
	ex := &extraHome{work: work, home: filepath.Join(work, "home"), tmp: filepath.Join(work, "tmp"), cleanup: func() error { return removeTree(work) }}
	ok := false
	defer func() {
		if !ok {
			_ = ex.cleanup()
		}
	}()
	if err := writeOwnerMarkerFn(work, s.env.StateDir, s.dryRun); err != nil {
		return nil, err
	}
	for _, d := range []string{ex.home, ex.tmp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	// Stock gentle-ai opens its lock files with a no-follow walk and fails with
	// "not a directory" when HOME or GENTLE_AI_HOME pass through a symlinked
	// directory (macOS /var, a symlinked ~/.local), so hand it resolved paths.
	ex.rawHome = ex.home
	if ex.home, err = fsutil.Canonical(ex.home); err != nil {
		return nil, err
	}
	if ex.tmp, err = fsutil.Canonical(ex.tmp); err != nil {
		return nil, err
	}
	if ex.layout, err = p.Driver.Isolate(pa.ap, ex.home); err != nil {
		return nil, fmt.Errorf("isolate %s: %w", p.Agent, err)
	}
	if ex.outside = p.Driver.Outside(pa.ap); ex.outside != nil {
		if err := ex.outside.Seed(ex.home); err != nil {
			return nil, err
		}
	}
	ex.gaiHome = filepath.Join(s.env.StateDir, "gentle-ai-home", p.Name)
	if s.dryRun {
		ex.gaiHome = filepath.Join(work, "gai")
	}
	if err := seedGentleAIHome(ex.gaiHome, filepath.Join(s.env.Home, ".gentle-ai", "state.json")); err != nil {
		return nil, err
	}
	if ex.gaiHome, err = fsutil.Canonical(ex.gaiHome); err != nil {
		return nil, err
	}
	ok = true
	return ex, nil
}

// seedGentleAIHome creates the per-profile GENTLE_AI_HOME and copies the real
// state.json into it once.
func seedGentleAIHome(dir, realState string) error {
	if err := fsutil.MkdirAllPrivate(dir); err != nil {
		return err
	}
	dst := filepath.Join(dir, "state.json")
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	data, err := os.ReadFile(realState)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(dst, data, 0o600)
}

func listTop(root string) map[string]bool {
	out := map[string]bool{}
	ents, _ := os.ReadDir(root)
	for _, e := range ents {
		out[e.Name()] = true
	}
	return out
}

func snapshotWatched(dirs []string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, d := range dirs {
		out[d] = listTop(d)
	}
	return out
}

func newNames(before, after map[string]bool) []string {
	var out []string
	for n := range after {
		if !before[n] {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// topNames are the first path components below root that targets cover.
func topNames(root string, targets []backup.Target) map[string]bool {
	out := map[string]bool{}
	for _, t := range targets {
		if rel, err := filepath.Rel(root, t.Path); err == nil && !strings.HasPrefix(rel, "..") {
			out[strings.Split(filepath.ToSlash(rel), "/")[0]] = true
		}
	}
	return out
}

// newTopLevel lists top-level names created during the run that the backup
// does not cover and the agent does not declare as its own noise.
func newTopLevel(before, after map[string]bool, pa paths) []string {
	covered := topNames(pa.root, pa.targets())
	for _, n := range pa.p.Driver.RootNoise() {
		covered[n] = true
	}
	var out []string
	for _, n := range newNames(before, after) {
		if !covered[n] {
			out = append(out, n)
		}
	}
	return out
}

// LastSync is the record written after a real sync.
type LastSync struct {
	Time            time.Time       `json:"time"`
	GentleAIVersion string          `json:"gentle_ai_version"`
	Status          Outcome         `json:"status"`
	BackupID        string          `json:"backup_id"`
	Error           string          `json:"error,omitempty"` // first lines of the failure, for status
	Notices         []agents.Notice `json:"notices,omitempty"`
}

func (s *syncer) recordLastSync(name string, res ProfileResult) error {
	rec := LastSync{Time: s.env.now().UTC(), GentleAIVersion: s.version, Status: res.Status, BackupID: res.BackupID, Error: errText(res.Err), Notices: res.Notices}
	data, _ := json.MarshalIndent(rec, "", "  ")
	path := lastSyncPath(s.env, name)
	if err := fsutil.MkdirAllPrivate(filepath.Dir(path)); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, data, 0o600)
}

// lastSyncPath is where the last-sync record of a profile lives.
func lastSyncPath(env Env, name string) string {
	return filepath.Join(env.StateDir, "last-sync", name+".json")
}

// failureReason is the cause of a failed file operation without the path it
// names, which for an atomic write is a temporary file.
func failureReason(err error) string {
	var pe *fs.PathError
	switch {
	case errors.Is(err, fsutil.ErrSymlink):
		return fsutil.ErrSymlink.Error()
	case errors.As(err, &pe):
		return pe.Err.Error()
	}
	return err.Error()
}

// readLastSync returns the profile's last-sync record, nil when there is none
// or it cannot be read.
func readLastSync(env Env, name string) *LastSync {
	data, err := os.ReadFile(lastSyncPath(env, name))
	if err != nil {
		return nil
	}
	var ls LastSync
	if json.Unmarshal(data, &ls) != nil {
		return nil
	}
	return &ls
}

// updateLastSync records the outcome of accept on the profile's last-sync
// record, so it stops listing what was just accepted. accept reapplies the
// post-rules only, so the notices about the gentle-ai run are kept. Without an
// earlier record there is nothing to update.
func updateLastSync(env Env, name string, res ProfileResult) {
	rec := readLastSync(env, name)
	if rec == nil {
		return
	}
	rec.Status = res.Status
	// Accepting records everything as seen, the new entries included.
	kept := slices.DeleteFunc(rec.Notices, func(n agents.Notice) bool { return rulesNotice(n.Kind) || n.Kind == agents.NoticeNewEntry })
	rec.Notices = append(kept, res.Notices...)
	if out, err := json.MarshalIndent(rec, "", "  "); err == nil {
		_ = fsutil.WriteFileAtomic(lastSyncPath(env, name), out, 0o600)
	}
}

// rulesNotice reports whether the post-rules produce notices of this kind.
func rulesNotice(kind string) bool {
	switch kind {
	case agents.NoticeBlock, agents.NoticeText, agents.NoticeMissingBlock, agents.NoticeNativeReview, agents.NoticeSection, agents.NoticeHeading, agents.NoticeRemoved:
		return true
	}
	return false
}

// errText is the first lines of err, bounded, for the last-sync record.
func errText(err error) string {
	if err == nil {
		return ""
	}
	lines := strings.SplitN(err.Error(), "\n", 4)
	if len(lines) > 3 {
		lines = lines[:3]
	}
	return truncate(strings.Join(lines, " | "), 400)
}
