// Package cli implements the kunshi command line. main stays thin;
// everything testable lives here.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/engine"
	"github.com/diegoazh/kunshi/internal/runlock"
	"github.com/diegoazh/kunshi/internal/safetext"
)

// Exit codes.
const (
	ExitOK          = 0
	ExitError       = 1
	ExitNeedsReview = 2
)

const usageBody = `usage:
  kunshi sync [--profile NAME ...] [--dry-run] [--config PATH]
  kunshi status [--profile NAME ...] [--config PATH]
  kunshi restore --profile NAME --backup ID [--config PATH]
  kunshi accept --profile NAME [--config PATH]
  kunshi version
  kunshi help

add -h to a command to list its options.

commands:
  sync     run stock 'gentle-ai sync --agent <agent>' for each profile (default
           profiles first), then its post-rules. Backs up first; a failing profile is
           restored from its backup and the others continue. --dry-run passes
           gentle-ai's --dry-run, writes nothing and reports what post-rules would do.
  status   per profile: last sync, post-rule drift in the current files, backups.
  restore  put back the files of a backup taken by this tool (hashes verified first).
  version  print 'kunshi <version>'; needs no config.
  accept   after reading a needs_review report, record it in the config (undecided
           instruction-file blocks become drop_blocks, plus whatever the agent's own
           rules record) and reapply the profile's post-rules.

exit codes:
  0  ok
  1  error (a profile failed, bad usage, bad config)
  2  needs_review (sync/accept: nothing failed, but something is undecided until you accept;
     status: drift found, or the last sync failed or never finished)

config: --config PATH, default ~/.config/kunshi/config.yaml
state:  $KUNSHI_STATE_DIR, else $XDG_STATE_HOME/kunshi,
        else ~/.local/state/kunshi (backups, per-profile gentle-ai homes)
`

// usage renders the help text; the agent list comes from the registry.
func usage() string {
	return "kunshi: update every gentle-ai agent profile (" + strings.Join(agents.IDs(), ", ") + ") with stock gentle-ai, then apply post-rules.\n\n" + usageBody
}

// Runtime is everything Run takes from the machine.
type Runtime struct{ Env engine.Env }

// DefaultRuntime reads HOME, the state directory and the environment.
func DefaultRuntime() (Runtime, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Runtime{}, err
	}
	state, err := stateDir(home, os.Getenv)
	if err != nil {
		return Runtime{}, err
	}
	return Runtime{Env: engine.Env{Home: home, StateDir: state, Environ: os.Environ()}}, nil
}

// stateDir resolves the state directory. A relative value would move the
// backups and the run lock with the working directory, so it is an error.
func stateDir(home string, getenv func(string) string) (string, error) {
	if s := getenv("KUNSHI_STATE_DIR"); s != "" {
		if !filepath.IsAbs(s) {
			return "", fmt.Errorf("KUNSHI_STATE_DIR must be an absolute path, got %q", s)
		}
		return s, nil
	}
	if x := getenv("XDG_STATE_HOME"); x != "" {
		if !filepath.IsAbs(x) {
			return "", fmt.Errorf("XDG_STATE_HOME must be an absolute path, got %q", x)
		}
		return filepath.Join(x, "kunshi"), nil
	}
	return filepath.Join(home, ".local", "state", "kunshi"), nil
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

type cmdFlags struct {
	profiles multi
	dryRun   bool
	config   string
	backup   string
}

// Run executes one command and returns the exit code. Everything written to
// stdout and stderr passes through safetext: file names, link targets,
// gentle-ai output and error text come from outside and may carry terminal
// escape sequences, so this is the one place that neutralises them.
func Run(ctx context.Context, args []string, rt Runtime, stdout, stderr io.Writer) int {
	stdout, stderr = safetext.Writer(stdout), safetext.Writer(stderr)
	if len(args) == 0 {
		fmt.Fprint(stderr, usage())
		return ExitError
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage())
		return ExitOK
	case "version", "-v", "--version":
		if len(rest) > 0 {
			fmt.Fprintf(stderr, "%s: unexpected argument %q\n", cmd, rest[0])
			return ExitError
		}
		fmt.Fprintf(stdout, "kunshi %s\n", versionString(Version, readBuildInfo))
		return ExitOK
	case "sync", "status", "restore", "accept":
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", cmd, usage())
		return ExitError
	}

	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard) // the flag package would print its own usage; kunshi prints it once below
	var f cmdFlags
	fs.Var(&f.profiles, "profile", "profile `NAME` (repeatable for sync and status)")
	fs.StringVar(&f.config, "config", filepath.Join(rt.Env.Home, ".config", "kunshi", "config.yaml"), "config file `PATH`")
	if cmd == "sync" {
		fs.BoolVar(&f.dryRun, "dry-run", false, "pass --dry-run to gentle-ai and write nothing")
	}
	if cmd == "restore" {
		fs.StringVar(&f.backup, "backup", "", "backup `ID` to restore")
	}
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(stdout)
			fmt.Fprintf(stdout, "usage of %s:\n", cmd)
			fs.PrintDefaults()
			return ExitOK
		}
		fs.SetOutput(stderr)
		fmt.Fprintf(stderr, "%s: %v\nusage of %s:\n", cmd, err, cmd)
		fs.PrintDefaults()
		return ExitError
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "%s: unexpected argument %q\n", cmd, fs.Arg(0))
		return ExitError
	}
	if (cmd == "restore" || cmd == "accept") && len(f.profiles) != 1 {
		fmt.Fprintf(stderr, "%s: exactly one --profile NAME is required\n", cmd)
		return ExitError
	}
	if cmd == "restore" && f.backup == "" {
		fmt.Fprintln(stderr, "restore: --backup ID is required")
		return ExitError
	}

	cfg, err := config.Load(f.config, rt.Env.Home)
	if err != nil {
		fmt.Fprintf(stderr, "config: %v\n(see examples/config.yaml in the kunshi repository)\n", err)
		return ExitError
	}
	if (cmd == "sync" && !f.dryRun) || cmd == "restore" || cmd == "accept" {
		lock, err := runlock.Acquire(rt.Env.StateDir)
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", cmd, err)
			return ExitError
		}
		defer lock.Release()
	}
	switch cmd {
	case "sync":
		return runSync(ctx, rt, cfg, f, stdout, stderr)
	case "status":
		return runStatus(rt, cfg, f, stdout, stderr)
	case "restore":
		return runRestore(rt, cfg, f, stdout, stderr)
	default:
		return runAccept(rt, f, stdout, stderr)
	}
}

func runSync(ctx context.Context, rt Runtime, cfg *config.Config, f cmdFlags, stdout, stderr io.Writer) int {
	rep, err := engine.Sync(ctx, rt.Env, cfg, engine.SyncOptions{Profiles: f.profiles, DryRun: f.dryRun})
	if err != nil {
		fmt.Fprintf(stderr, "sync: %v\n", err)
		return ExitError
	}
	mode := ""
	if f.dryRun {
		mode = " (dry-run)"
	}
	fmt.Fprintf(stdout, "kunshi sync%s with %s\n", mode, rep.GentleAIVersion)
	for _, n := range rep.Notes {
		fmt.Fprintf(stdout, "%s\n", n)
	}
	var summary []string
	for _, r := range rep.Results {
		printResult(stdout, r)
		summary = append(summary, fmt.Sprintf("%s %s", r.Name, r.Status))
	}
	fmt.Fprintf(stdout, "\nsummary: %s\n", strings.Join(summary, ", "))
	return syncExitCode(rep.Results)
}

// syncExitCode: a failure wins over needs_review, and a skipped profile means
// the run was interrupted, which is never a success.
func syncExitCode(results []engine.ProfileResult) int {
	code := ExitOK
	for _, r := range results {
		switch {
		case r.Status == engine.StatusFailed, r.Status == engine.StatusSkipped:
			code = ExitError
		case len(r.NeedsReview) > 0 && code == ExitOK:
			code = ExitNeedsReview
		}
	}
	return code
}

func printResult(w io.Writer, r engine.ProfileResult) {
	fmt.Fprintf(w, "\n== %s ==\n", r.Name)
	for _, l := range r.Lines {
		fmt.Fprintf(w, "  %s\n", l)
	}
	if r.Err != nil {
		fmt.Fprintf(w, "  FAILED: %s\n", strings.ReplaceAll(r.Err.Error(), "\n", "\n    "))
	}
	if len(r.NeedsReview) > 0 {
		fmt.Fprintln(w, "  NEEDS REVIEW:")
		for _, n := range r.NeedsReview {
			fmt.Fprintf(w, "    - %s\n", n)
		}
		fmt.Fprintf(w, "  after reviewing, run: kunshi accept --profile %s\n", r.Name)
	}
	fmt.Fprintf(w, "  status: %s\n", r.Status)
}

func runStatus(rt Runtime, cfg *config.Config, f cmdFlags, stdout, stderr io.Writer) int {
	sts, err := engine.Status(rt.Env, cfg, f.profiles)
	if err != nil {
		fmt.Fprintf(stderr, "status: %v\n", err)
		return ExitError
	}
	code := ExitOK
	for _, s := range sts {
		if len(s.Drift) > 0 {
			code = ExitNeedsReview
		}
		fmt.Fprintf(stdout, "== %s (%s) ==\n", s.Name, s.Root)
		if s.LastSync == nil {
			fmt.Fprintln(stdout, "  last sync: never")
		} else {
			backupID := "no backup kept (nothing changed)"
			if s.LastSync.BackupID != "" {
				backupID = "backup " + s.LastSync.BackupID
			} else if s.LastSync.Status == engine.StatusFailed || s.LastSync.Status == engine.StatusRunning {
				backupID = "no backup recorded"
			}
			fmt.Fprintf(stdout, "  last sync: %s, %s, %s, %s\n", s.LastSync.Time.Format("2006-01-02 15:04:05Z07:00"), s.LastSync.Status, s.LastSync.GentleAIVersion, backupID)
		}
		if len(s.Drift) == 0 {
			fmt.Fprintln(stdout, "  no drift")
		}
		for _, d := range s.Drift {
			fmt.Fprintf(stdout, "  drift: %s\n", d)
		}
		fmt.Fprintf(stdout, "  backups: %s\n", orNone(s.Backups))
	}
	return code
}

func orNone(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ", ")
}

func runRestore(rt Runtime, cfg *config.Config, f cmdFlags, stdout, stderr io.Writer) int {
	res, err := engine.Restore(rt.Env, cfg, f.profiles[0], f.backup)
	var inc *backup.IncompleteError
	incomplete := errors.As(err, &inc)
	if err != nil && !incomplete {
		fmt.Fprintf(stderr, "restore: %v\n", err)
		return ExitError
	}
	// An incomplete restore did write what it could: its counts and notes (the
	// links it created, with their targets) are still the user's record of what
	// changed, so they are printed before the error.
	lead := "restored"
	if incomplete {
		lead = "restore incomplete; so far restored"
	}
	fmt.Fprintf(stdout, "%s %d file(s), removed %d that did not exist in the backup; files not in the backup were left untouched\n", lead, res.Restored, res.Removed)
	if res.LinksKept > 0 {
		fmt.Fprintf(stdout, "%d symlink(s) already had the right target and were left alone\n", res.LinksKept)
	}
	for _, n := range res.Notes {
		fmt.Fprintf(stdout, "  %s\n", n)
	}
	if incomplete {
		fmt.Fprintf(stderr, "restore: %v\n", err)
		return ExitError
	}
	return ExitOK
}

func runAccept(rt Runtime, f cmdFlags, stdout, stderr io.Writer) int {
	res, err := engine.Accept(rt.Env, f.config, f.profiles[0])
	for _, l := range res.Lines {
		fmt.Fprintf(stdout, "  %s\n", l)
	}
	if err != nil {
		fmt.Fprintf(stderr, "accept: %v\n", err)
		return ExitError
	}
	if len(res.NeedsReview) > 0 {
		for _, n := range res.NeedsReview {
			fmt.Fprintf(stdout, "  NEEDS REVIEW: %s\n", n)
		}
		return ExitNeedsReview
	}
	fmt.Fprintf(stdout, "  status: %s\n", res.Status)
	return ExitOK
}
