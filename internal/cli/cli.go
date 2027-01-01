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
	"os/exec"
	"path/filepath"
	"slices"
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
	ExitOK        = 0
	ExitError     = 1
	ExitAttention = 2
)

const usageBody = `usage:
  kunshi init [--gentle-ai PATH] [--yes] [--config PATH]
  kunshi profile discover [--yes] [--config PATH]
  kunshi profile add NAME --root PATH [--agent AGENT] [--default] [--config PATH]
  kunshi profile list [--config PATH]
  kunshi profile remove NAME [--config PATH]
  kunshi profile rename OLD NEW [--config PATH]
  kunshi sync [--profile NAME ...] [--dry-run] [--config PATH]
  kunshi status [--profile NAME ...] [--config PATH]
  kunshi restore --profile NAME --backup ID [--config PATH]
  kunshi backup prune [--profile NAME ...] [--keep N] [--dry-run] [--yes] [--config PATH]
  kunshi review [--profile NAME ...] [--config PATH]
  kunshi accept --profile NAME [--config PATH]
  kunshi version
  kunshi help

add -h to a command to list its options.

commands:
  init     create the config: find gentle-ai and your agent installs, ask before adding
           each one. Never overwrites an existing config. --yes accepts every install.
  profile  manage the profiles in the config; it never touches a profile's folder:
             discover  find installs not configured yet and offer to add them
             add       add one profile by hand
             list      show the configured profiles
             remove    take a profile out of the config; the state directory stays
             rename    rename a profile and carry its history: backups, last sync and
                       other records in the state directory. An interrupted rename is
                       undone, or completed if it had already taken effect, by the
                       next command that changes something
  sync     run stock 'gentle-ai sync --agent <agent>' for each profile (default
           profiles first), then its post-rules. Backs up first; a failing profile is
           restored from its backup and the others continue. Prints one line per
           profile and the things you may want to review; --verbose shows every step.
           --dry-run passes gentle-ai's --dry-run, writes nothing and reports what
           post-rules would do. It never stops to ask: when there is something to
           decide, its last line says so.
  review   answer what sync left to review, one question at a time: arrow keys and
           Enter, q to quit. Nothing changes until the last answer; then a backup is
           taken and the answers are applied together. Without a terminal it only
           lists the questions.
  status   per profile: last sync, post-rule drift in the current files, backups,
           and the optional notices of the last sync.
  restore  put back the files of a backup taken by this tool (hashes verified first).
  backup   prune: delete old backups. A sync already does it for each profile that has
           backups.auto_prune on (the default), keeping the newest backups.keep (default 10);
           the backup of the last sync is always kept, and a backup of a sync that did
           not finish is never auto-pruned (status names it). 'backup prune' does it by hand: it
           prints what it keeps and deletes, asks once (or needs --yes without a terminal),
           and --keep N overrides the config for that run. A folder of backups whose profile
           is not in the config is deleted only when named with --profile NAME.
  version  print 'kunshi <version>'; needs no config.
  accept   record what the last sync asked you to review, so it stops being named
           (blocks the config does not mention become keep_blocks, new text becomes
           accepted_text, plus whatever the agent's own rules record), and reapply
           the profile's post-rules.

exit codes:
  0  ok
  1  error (a profile failed, bad usage, bad config)
  2  status only: drift found, or the last sync failed or never finished

config: --config PATH, default ~/.config/kunshi/config.yaml
state:  $KUNSHI_STATE_DIR, else $XDG_STATE_HOME/kunshi,
        else ~/.local/state/kunshi (backups, per-profile gentle-ai homes)
`

// usage renders the help text; the agent list comes from the registry.
func usage() string {
	return "kunshi: update every gentle-ai agent profile (" + strings.Join(agents.IDs(), ", ") + ") with stock gentle-ai, then apply post-rules.\n\n" + usageBody
}

// Runtime is everything Run takes from the machine.
type Runtime struct {
	Env engine.Env
	// Stdin is where the profile commands read answers from. Nil means there
	// is no input.
	Stdin io.Reader
	// StdinIsTerminal reports whether Stdin is an interactive terminal. Nil
	// means it is not. The profile commands only ask questions on a terminal.
	StdinIsTerminal func() bool
	// LookPath finds a program in PATH; nil means exec.LookPath.
	LookPath func(name string) (string, error)
	// RawMode makes the terminal hand over each key as it is typed and returns
	// what undoes it. Nil means stdout is not such a terminal.
	RawMode func() (restore func(), err error)
	// FlushInput drops what was typed and not read yet; nil does nothing.
	FlushInput func()
	// ScreenSize is the terminal's columns and rows; nil or zeros: unknown.
	ScreenSize func() (cols, rows int)
}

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
	return Runtime{
		Env:             engine.Env{Home: home, StateDir: state, Environ: os.Environ()},
		Stdin:           os.Stdin,
		StdinIsTerminal: func() bool { return isTerminal(os.Stdin) },
		RawMode:         rawMode(os.Stdin, os.Stdout),
		FlushInput:      flushInput(os.Stdin),
		ScreenSize:      screenSize(os.Stdout),
		LookPath:        exec.LookPath,
	}, nil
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

// configFlag registers --config, shared by every command that reads the config.
func configFlag(fs *flag.FlagSet, rt Runtime, dst *string) {
	fs.StringVar(dst, "config", filepath.Join(rt.Env.Home, ".config", "kunshi", "config.yaml"), "config file `PATH`")
}

// parseFlags parses rest with fs and returns the positional arguments. With
// interspersed set, flags may follow the positional arguments (profile add NAME
// --root PATH); otherwise parsing stops at the first one, as the flag package
// does. done reports that the command is finished (-h printed, or a flag
// error) and code is its exit code. A flag set prints nothing itself: its
// usage is printed here, once.
func parseFlags(fs *flag.FlagSet, cmd string, rest []string, interspersed bool, stdout, stderr io.Writer) (pos []string, code int, done bool) {
	fs.SetOutput(io.Discard)
	for {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fs.SetOutput(stdout)
				fmt.Fprintf(stdout, "usage of %s:\n", cmd)
				fs.PrintDefaults()
				return nil, ExitOK, true
			}
			fs.SetOutput(stderr)
			fmt.Fprintf(stderr, "%s: %v\nusage of %s:\n", cmd, err, cmd)
			fs.PrintDefaults()
			return nil, ExitError, true
		}
		if !interspersed || fs.NArg() == 0 || endedByTerminator(fs, rest) {
			return append(pos, fs.Args()...), 0, false
		}
		pos = append(pos, fs.Arg(0))
		rest = fs.Args()[1:]
	}
}

// endedByTerminator reports whether the Parse of rest stopped because it
// consumed a "--": from there on everything is positional. A "--" that is the
// value of a flag (--root --) is not one, so the consumed arguments are
// walked the way the flag package reads them.
func endedByTerminator(fs *flag.FlagSet, rest []string) bool {
	consumed := len(rest) - fs.NArg()
	for i := 0; i < consumed; i++ {
		a := rest[i]
		if a == "--" {
			return i == consumed-1
		}
		name := strings.TrimLeft(a, "-")
		if strings.Contains(name, "=") {
			continue
		}
		if f := fs.Lookup(name); f != nil {
			if b, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !b.IsBoolFlag() {
				i++ // the next argument is this flag's value
			}
		}
	}
	return false
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

type cmdFlags struct {
	profiles multi
	dryRun   bool
	verbose  bool
	config   string
	backup   string
}

// acquireRunLock is runlock.Acquire; a variable so a test can act between the
// first read of the config and the lock.
var acquireRunLock = runlock.Acquire

// Run executes one command and returns the exit code. Everything written to
// stdout and stderr passes through safetext: file names, link targets,
// gentle-ai output and error text come from outside and may carry terminal
// escape sequences, so this is the one place that neutralises them.
func Run(ctx context.Context, args []string, rt Runtime, stdout, stderr io.Writer) int {
	// raw is for the menu of review alone, which cleans its own text.
	raw := stdout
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
	case "init":
		return runInit(rt, rest, stdout, stderr)
	case "profile":
		return runProfile(rt, rest, stdout, stderr)
	case "backup":
		return runBackup(rt, rest, stdout, stderr)
	case "sync", "status", "restore", "accept", "review":
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", cmd, usage())
		return ExitError
	}

	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	var f cmdFlags
	fs.Var(&f.profiles, "profile", "profile `NAME` (repeatable for sync, status and review)")
	configFlag(fs, rt, &f.config)
	if cmd == "sync" {
		fs.BoolVar(&f.verbose, "verbose", false, "show every step of each profile")
		fs.BoolVar(&f.dryRun, "dry-run", false, "pass --dry-run to gentle-ai and write nothing")
	}
	if cmd == "restore" {
		fs.StringVar(&f.backup, "backup", "", "backup `ID` to restore")
	}
	pos, code, done := parseFlags(fs, cmd, rest, false, stdout, stderr)
	if done {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "%s: unexpected argument %q\n", cmd, pos[0])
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

	var cfg *config.Config
	load := func() bool {
		var err error
		if cfg, err = config.Load(f.config, rt.Env.Home); err != nil {
			if cmd == "review" {
				printCannot(stderr, err)
				return false
			}
			fmt.Fprintf(stderr, "config: %v\n(see examples/config.yaml in the kunshi repository)\n", err)
		}
		return err == nil
	}
	// Read before the lock, so a bad config is reported even while another run
	// holds it.
	if !load() {
		return ExitError
	}
	if (cmd == "sync" && !f.dryRun) || cmd == "restore" || cmd == "accept" || cmd == "review" {
		lock, err := acquireRunLock(rt.Env.StateDir)
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", cmd, err)
			return ExitError
		}
		defer lock.Release()
		restoring, id := "", ""
		if cmd == "restore" {
			restoring, id = f.profiles[0], f.backup
		}
		if err := recoverRuns(rt, f.config, restoring, id, stdout); err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", cmd, err)
			return ExitError
		}
		// Read again: a run that held the lock until now, a rename above all,
		// may have changed the profiles.
		if !load() {
			return ExitError
		}
	}
	if cmd == "sync" {
		// Before any gentle-ai run or pruning, and under the lock for a real sync.
		ensureBackupSettings(rt, cfg, f.config, f.dryRun, stdout, stderr)
	}
	switch cmd {
	case "sync":
		return runSync(ctx, rt, cfg, f, stdout, stderr)
	case "status":
		return runStatus(rt, cfg, f, stdout, stderr)
	case "review":
		return runReview(ctx, rt, cfg, f, raw, stdout, stderr)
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
	// A dry run exists to show what would be done, so it shows every step.
	if f.dryRun {
		printReport(stdout, rep, true, true, engine.Found{})
		return syncExitCode(rep.Results)
	}
	found, err := engine.Look(rt.Env, cfg, f.profiles)
	printReport(stdout, rep, false, f.verbose, found)
	if err != nil {
		fmt.Fprintf(stdout, "\nkunshi could not check what there is to review: %v\n", err)
	}
	for _, p := range found.Problems {
		var bad *agents.InputError
		if errors.As(p.Err, &bad) {
			fmt.Fprintf(stdout, "\nkunshi could not check what there is to review for the profile %q. There is a problem in %s:\n  %s\n", p.Profile, bad.File, bad.Problem)
		} else {
			fmt.Fprintf(stdout, "\nkunshi could not check what there is to review for the profile %q: %v\n", p.Profile, p.Err)
		}
	}
	if len(found.Items) > 0 {
		fmt.Fprintf(stdout, "\n%s: kunshi review\n", things(len(found.Items)))
	}
	return syncExitCode(rep.Results)
}

// printReport writes the outcome of a sync: by default one line per profile,
// what failed and what was done about it, and the optional things to review.
// The default output leaves out the notices that pending items ask about.
func printReport(w io.Writer, rep *engine.SyncReport, dryRun, verbose bool, found engine.Found) {
	mode := ""
	if dryRun {
		mode = " (dry-run)"
	}
	fmt.Fprintf(w, "kunshi sync%s with %s\n", mode, rep.GentleAIVersion)
	for _, n := range rep.Notes {
		if verbose || strings.HasPrefix(n, "warning: ") {
			fmt.Fprintf(w, "%s\n", n)
		}
	}
	var summary []string
	for _, r := range rep.Results {
		if verbose {
			printResult(w, r)
		} else {
			printShort(w, r)
		}
		summary = append(summary, fmt.Sprintf("%s %s", r.Name, r.Status))
	}
	if verbose {
		fmt.Fprintf(w, "\nsummary: %s\n", strings.Join(summary, ", "))
	}
	if !verbose {
		rep = &engine.SyncReport{Results: unasked(rep.Results, found)}
	}
	printNotices(w, rep.Results, verbose)
}

// unasked returns the results without the notices review will ask about, and
// without those asking for a look at a part it has nothing to ask about.
func unasked(results []engine.ProfileResult, found engine.Found) []engine.ProfileResult {
	out := slices.Clone(results)
	for i, r := range out {
		checked := !slices.ContainsFunc(found.Problems, func(p engine.Problem) bool { return p.Profile == r.Name })
		out[i].Notices = slices.DeleteFunc(slices.Clone(r.Notices), func(n agents.Notice) bool {
			return n.Kind == agents.NoticeSection && checked || slices.ContainsFunc(found.Items, func(it engine.Item) bool {
				q := it.Question
				return slices.Contains(it.Profiles, r.Name) && q.Kind == n.Kind && (q.Subject == n.Subject || n.Kind == agents.NoticeText)
			})
		})
	}
	return out
}

// syncExitCode: a skipped profile means the run was interrupted, which is never
// a success. Notices never change the exit code.
func syncExitCode(results []engine.ProfileResult) int {
	for _, r := range results {
		if r.Status == engine.StatusFailed || r.Status == engine.StatusSkipped {
			return ExitError
		}
	}
	return ExitOK
}

// printFailure writes what failed.
func printFailure(w io.Writer, err error) {
	fmt.Fprintf(w, "  FAILED: %s\n", strings.ReplaceAll(err.Error(), "\n", "\n    "))
}

func printShort(w io.Writer, r engine.ProfileResult) {
	line := fmt.Sprintf("%s: %s", r.Name, r.Status)
	if r.Status == engine.StatusOK && r.BackupID == "" {
		line += " (no changes)"
	}
	fmt.Fprintln(w, line)
	if r.Status == engine.StatusSkipped {
		for _, l := range r.Lines {
			fmt.Fprintf(w, "  %s\n", l)
		}
	}
	if r.Err == nil {
		return
	}
	printFailure(w, r.Err)
	for _, l := range r.Recovery {
		fmt.Fprintf(w, "  %s\n", l)
	}
	if r.BackupID == "" {
		fmt.Fprintln(w, "  no backup was taken: nothing in the profile was changed")
	} else {
		fmt.Fprintf(w, "  backup: %s\n", r.BackupID)
	}
}

func printResult(w io.Writer, r engine.ProfileResult) {
	fmt.Fprintf(w, "\n== %s ==\n", r.Name)
	for _, l := range r.Lines {
		fmt.Fprintf(w, "  %s\n", l)
	}
	if r.Err != nil {
		printFailure(w, r.Err)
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
			code = ExitAttention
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
		printStatusNotes(stdout, rt, cfg, s)
		fmt.Fprintf(stdout, "  backups: %s\n", orNone(s.Backups))
		for _, id := range s.Unfinished {
			fmt.Fprintf(stdout, "  backup %s is from a run that did not finish; restore it with kunshi restore --profile %s --backup %s if the profile looks wrong\n", id, s.Name, id)
		}
	}
	return code
}

// printStatusNotes says what there is to decide for the profile and lists the
// messages of its last sync that ask nothing.
func printStatusNotes(w io.Writer, rt Runtime, cfg *config.Config, s engine.ProfileStatus) {
	if engine.ReviewInterrupted(rt.Env) {
		fmt.Fprintln(w, "  a review was interrupted while saving your answers; run kunshi review or kunshi sync to finish it")
	}
	found, err := engine.Look(rt.Env, cfg, []string{s.Name})
	if err != nil {
		fmt.Fprintf(w, "  kunshi could not check what there is to review: %v\n", err)
	}
	for _, p := range found.Problems {
		var bad *agents.InputError
		if errors.As(p.Err, &bad) {
			fmt.Fprintf(w, "  kunshi could not check what there is to review. There is a problem in %s: %s\n", bad.File, bad.Problem)
		} else {
			fmt.Fprintf(w, "  kunshi could not check what there is to review: %v\n", p.Err)
		}
	}
	items := found.Items
	if len(items) > 0 {
		fmt.Fprintf(w, "  %s: kunshi review\n", things(len(items)))
	}
	if s.LastSync == nil {
		return
	}
	rest := unasked([]engine.ProfileResult{{Name: s.Name, Notices: s.LastSync.Notices}}, found)
	lines, omitted := groupNotices(rest[0].Notices)
	for _, l := range lines {
		fmt.Fprintf(w, "  note: %s\n", l)
	}
	if omitted {
		fmt.Fprintln(w, "  (sync --verbose lists every item)")
	}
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
	fmt.Fprintf(stdout, "  status: %s\n", res.Status)
	printNotices(stdout, []engine.ProfileResult{res}, false)
	return ExitOK
}
