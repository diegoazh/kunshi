package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/discover"
	"github.com/diegoazh/kunshi/internal/runlock"
)

// getenvOf makes a lookup of the Runtime's environment, the same one the
// stock runs get, so discovery sees what a sync would see.
func getenvOf(environ []string) func(string) string {
	m := map[string]string{}
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok {
			m[k] = v
		}
	}
	return func(k string) string { return m[k] }
}

// locked runs a read-modify-write of the config under the run lock that accept
// takes, so two commands (or a sync) never overwrite each other's edit. The
// lock is held only for the write, never while the user is being asked.
func locked(rt Runtime, fn func() error) error {
	lock, err := runlock.Acquire(rt.Env.StateDir)
	if err != nil {
		return err
	}
	defer lock.Release()
	return fn()
}

// lockFree fails with the lock's own message when another run holds the run
// lock. It takes the lock and drops it at once, so nothing is held while the
// user is asked; the write takes the lock again, and still fails if a run
// started in between.
func lockFree(rt Runtime) func() error {
	return func() error { return locked(rt, func() error { return nil }) }
}

// lockedAdd adds the profiles under the run lock and returns them as written.
func lockedAdd(rt Runtime, cfgPath string, nps []config.NewProfile, stdout io.Writer) (added []config.NewProfile, err error) {
	err = lockedChange(rt, cfgPath, stdout, func() (err error) {
		added, err = config.AddProfiles(cfgPath, rt.Env.Home, nps)
		return err
	})
	return added, err
}

// loadForEdit reads the config for a profile command, under the run lock and
// only for as long as the read takes: a read outside it could hold the file
// open while another run renames over it (Windows refuses that rename). A held
// lock is reported instead of the config. A missing file gets a pointer to
// `kunshi init`.
func loadForEdit(rt Runtime, path string, stderr io.Writer, cmd string) (*config.Config, bool) {
	var cfg *config.Config
	var loadErr error
	if err := locked(rt, func() error {
		cfg, loadErr = config.Load(path, rt.Env.Home)
		return nil
	}); err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", cmd, err)
		return nil, false
	}
	if loadErr == nil {
		return cfg, true
	}
	fmt.Fprintf(stderr, "%s: config: %v\n", cmd, loadErr)
	if errors.Is(loadErr, os.ErrNotExist) {
		fmt.Fprintln(stderr, "run `kunshi init` to create it")
	}
	return nil, false
}

func runInit(rt Runtime, rest []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	var cfgPath, ga string
	var yes bool
	configFlag(fs, rt, &cfgPath)
	fs.StringVar(&ga, "gentle-ai", "", "path of the gentle-ai binary `PATH` (default: gentle-ai found in PATH)")
	fs.BoolVar(&yes, "yes", false, "add every install found, with the proposed names, without asking")
	pos, code, done := parseFlags(fs, "init", rest, false, stdout, stderr)
	if done {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "init: unexpected argument %q\n", pos[0])
		return ExitError
	}
	fail := func(err error) int {
		fmt.Fprintf(stderr, "init: %v\n", err)
		return ExitError
	}
	if err := config.CheckAbsent(cfgPath); err != nil {
		return fail(err)
	}
	bin, err := resolveGentleAI(rt, ga)
	if err != nil {
		return fail(err)
	}
	found, notes := discover.Find(rt.Env.Home, getenvOf(rt.Env.Environ), nil)
	chosen, err := choose(rt, found, notes, yes, "use --yes to add them all with the proposed names, or run in a terminal to choose", nil, lockFree(rt), stdout)
	if err != nil {
		return fail(err)
	}
	var added []config.NewProfile
	if err := locked(rt, func() (err error) {
		added, err = config.Create(cfgPath, rt.Env.Home, bin, chosen)
		return err
	}); err != nil {
		return fail(err)
	}
	fmt.Fprintf(stdout, "created %s (gentle_ai: %s)\n", cfgPath, bin)
	report(rt, added, "added", stdout)
	if len(chosen) == 0 {
		fmt.Fprintln(stdout, config.ErrNoProfiles)
		return ExitOK
	}
	fmt.Fprintln(stdout, "next: run `kunshi sync --dry-run` to preview what a sync would change")
	return ExitOK
}

// resolveGentleAI is the --gentle-ai value, else gentle-ai from PATH, as an
// absolute path. An explicit value must be an executable file (on Windows, an
// existing file): the config would otherwise store a program every sync fails
// to run. The PATH lookup already finds only executables.
func resolveGentleAI(rt Runtime, flagValue string) (string, error) {
	if flagValue != "" {
		abs, err := filepath.Abs(config.ExpandHome(flagValue, rt.Env.Home))
		if err != nil {
			return "", err
		}
		return abs, checkExecutable(abs)
	}
	look := rt.LookPath
	if look == nil {
		look = exec.LookPath
	}
	found, err := look("gentle-ai")
	if err != nil {
		return "", errors.New("gentle-ai was not found in PATH; pass its location with --gentle-ai PATH")
	}
	return filepath.Abs(found)
}

// checkExecutable refuses a --gentle-ai path that cannot be run.
func checkExecutable(path string) error {
	st, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("--gentle-ai %s does not exist", path)
	case err != nil:
		return fmt.Errorf("--gentle-ai %s: %v", path, err)
	case st.IsDir():
		return fmt.Errorf("--gentle-ai %s is a directory, not the gentle-ai binary", path)
	case runtime.GOOS != "windows" && st.Mode().Perm()&0o111 == 0:
		return fmt.Errorf("--gentle-ai %s is not executable", path)
	}
	return nil
}

func runProfile(rt Runtime, rest []string, stdout, stderr io.Writer) int {
	const actions = "discover, add, list, remove, rename"
	if len(rest) == 0 {
		fmt.Fprintf(stderr, "profile: an action is required (%s); see 'kunshi help'\n", actions)
		return ExitError
	}
	action, rest := rest[0], rest[1:]
	switch action {
	case "help", "-h", "--help":
		fmt.Fprintf(stdout, "usage of profile: kunshi profile ACTION [options]\nactions: %s\nadd -h to an action to list its options.\n", actions)
		return ExitOK
	case "discover":
		return runDiscover(rt, rest, stdout, stderr)
	case "add":
		return runAdd(rt, rest, stdout, stderr)
	case "list":
		return runList(rt, rest, stdout, stderr)
	case "remove":
		return runRemove(rt, rest, stdout, stderr)
	case "rename":
		return runRename(rt, rest, stdout, stderr)
	}
	fmt.Fprintf(stderr, "profile: unknown action %q (%s)\n", action, actions)
	return ExitError
}

func runDiscover(rt Runtime, rest []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("profile discover", flag.ContinueOnError)
	var cfgPath string
	var yes bool
	configFlag(fs, rt, &cfgPath)
	fs.BoolVar(&yes, "yes", false, "add every new install found, with the proposed names, without asking")
	pos, code, done := parseFlags(fs, "profile discover", rest, false, stdout, stderr)
	if done {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "profile discover: unexpected argument %q\n", pos[0])
		return ExitError
	}
	cfg, ok := loadForEdit(rt, cfgPath, stderr, "profile discover")
	if !ok {
		return ExitError
	}
	// Recovered, or refused, before anything is asked.
	if err := lockedChange(rt, cfgPath, stdout, func() error { return nil }); err != nil {
		fmt.Fprintf(stderr, "profile discover: %v\n", err)
		return ExitError
	}
	found, notes := discover.Find(rt.Env.Home, getenvOf(rt.Env.Environ), cfg.Profiles)
	chosen, err := choose(rt, found, notes, yes, "use --yes to add them all with the proposed names, add one with `kunshi profile add NAME --root PATH`, or run in a terminal to choose", cfg.Profiles, lockFree(rt), stdout)
	if err != nil {
		fmt.Fprintf(stderr, "profile discover: %v\n", err)
		return ExitError
	}
	if len(chosen) == 0 {
		return ExitOK
	}
	added, err := lockedAdd(rt, cfgPath, chosen, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "profile discover: %v\n", err)
		return ExitError
	}
	report(rt, added, "added", stdout)
	return ExitOK
}

func runAdd(rt Runtime, rest []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("profile add", flag.ContinueOnError)
	var cfgPath, root, agent string
	var def bool
	configFlag(fs, rt, &cfgPath)
	fs.StringVar(&root, "root", "", "the profile's config folder `PATH` (\"~\" is expanded)")
	fs.StringVar(&agent, "agent", "", "agent `ID`: "+strings.Join(agents.IDs(), ", ")+" (default "+agents.Default()+")")
	fs.BoolVar(&def, "default", false, "make it the agent's default profile; its root must be the agent's standard root")
	pos, code, done := parseFlags(fs, "profile add", rest, true, stdout, stderr)
	if done {
		return code
	}
	switch {
	case len(pos) == 0:
		fmt.Fprintln(stderr, "profile add: NAME is required")
		return ExitError
	case len(pos) > 1:
		fmt.Fprintf(stderr, "profile add: unexpected argument %q\n", pos[1])
		return ExitError
	case root == "":
		fmt.Fprintln(stderr, "profile add: --root PATH is required")
		return ExitError
	}
	// The config is read only under the lock (inside AddProfiles): a read
	// before it could hold the file open while another add renames over it.
	np := config.NewProfile{Name: pos[0], Agent: agent, Root: root, Default: def}
	nps := []config.NewProfile{np}
	added, err := lockedAdd(rt, cfgPath, nps, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "profile add: %v\n", err)
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(stderr, "run `kunshi init` to create it")
		}
		return ExitError
	}
	report(rt, added, "added", stdout)
	switch st, err := os.Stat(added[0].Root); {
	case err != nil:
		fmt.Fprintf(stderr, "warning: %s does not exist yet; the profile was added anyway (sync needs the folder)\n", added[0].Root)
	case !st.IsDir():
		fmt.Fprintf(stderr, "warning: %s is not a directory; the profile was added anyway (sync needs a folder)\n", added[0].Root)
	}
	return ExitOK
}

func runList(rt Runtime, rest []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("profile list", flag.ContinueOnError)
	var cfgPath string
	configFlag(fs, rt, &cfgPath)
	pos, code, done := parseFlags(fs, "profile list", rest, false, stdout, stderr)
	if done {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "profile list: unexpected argument %q\n", pos[0])
		return ExitError
	}
	cfg, ok := loadForEdit(rt, cfgPath, stderr, "profile list")
	if !ok {
		return ExitError
	}
	if len(cfg.Profiles) == 0 {
		fmt.Fprintln(stdout, config.ErrNoProfiles)
		return ExitOK
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tAGENT\tROOT\tDEFAULT")
	for _, p := range cfg.Profiles {
		def := "-"
		if p.Default {
			def = "yes"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p.Name, p.Agent, config.HomeForm(p.Root, rt.Env.Home), def)
	}
	tw.Flush()
	return ExitOK
}

func runRemove(rt Runtime, rest []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("profile remove", flag.ContinueOnError)
	var cfgPath string
	configFlag(fs, rt, &cfgPath)
	pos, code, done := parseFlags(fs, "profile remove", rest, true, stdout, stderr)
	if done {
		return code
	}
	switch {
	case len(pos) == 0:
		fmt.Fprintln(stderr, "profile remove: NAME is required")
		return ExitError
	case len(pos) > 1:
		fmt.Fprintf(stderr, "profile remove: unexpected argument %q\n", pos[1])
		return ExitError
	}
	if err := lockedChange(rt, cfgPath, stdout, func() error { return config.RemoveProfile(cfgPath, rt.Env.Home, pos[0]) }); err != nil {
		fmt.Fprintf(stderr, "profile remove: %v\n", err)
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(stderr, "run `kunshi init` to create it")
		}
		return ExitError
	}
	fmt.Fprintf(stdout, "removed profile %s from %s\n", pos[0], cfgPath)
	fmt.Fprintf(stdout, "its folder was not touched, and its backups stay in the state directory (%s)\n", rt.Env.StateDir)
	return ExitOK
}

// report prints one line per profile.
func report(rt Runtime, nps []config.NewProfile, verb string, stdout io.Writer) {
	for _, np := range nps {
		def := ""
		if np.Default {
			def = ", default"
		}
		fmt.Fprintf(stdout, "%s %s (%s%s) %s\n", verb, np.Name, np.Agent, def, config.HomeForm(np.Root, rt.Env.Home))
	}
}

// choose lists what discovery found and decides which new installs become
// profiles: all of them with --yes, the ones the user confirms on a terminal,
// and an error (hint says what to do instead) with neither. existing are the
// configured profiles; their names are taken.
//
// idle is called once, right before the first question, and an error from it
// ends the command: it checks that no other run holds the lock, so the user is
// not asked questions whose answers could not be saved.
func choose(rt Runtime, found []discover.Found, notes []string, yes bool, hint string, existing []config.Profile, idle func() error, stdout io.Writer) ([]config.NewProfile, error) {
	for _, n := range notes {
		fmt.Fprintln(stdout, n)
	}
	if len(found) == 0 {
		fmt.Fprintln(stdout, "no agent installs found")
		return nil, nil
	}
	fmt.Fprintln(stdout, "found:")
	var fresh []discover.Found
	for _, f := range found {
		state := "new"
		if f.ConfiguredAs != "" {
			state = "already configured as " + f.ConfiguredAs
		} else {
			fresh = append(fresh, f)
		}
		fmt.Fprintf(stdout, "  %s (%s): %s\n", config.HomeForm(f.Root, rt.Env.Home), f.Agent, state)
	}
	if len(fresh) == 0 {
		fmt.Fprintln(stdout, "nothing new to add")
		return nil, nil
	}
	taken := make([]string, 0, len(existing)+len(fresh))
	for _, p := range existing {
		taken = append(taken, p.Name)
	}
	var out []config.NewProfile
	if yes {
		for _, f := range fresh {
			out = append(out, config.NewProfile{Name: f.Name, Agent: f.Agent, Root: f.Root, Default: f.Default})
		}
		return out, nil
	}
	if rt.Stdin == nil || rt.StdinIsTerminal == nil || !rt.StdinIsTerminal() {
		return nil, fmt.Errorf("not a terminal, so nothing was asked and nothing was written: %s", hint)
	}
	if err := idle(); err != nil {
		return nil, err
	}
	in := bufio.NewReader(rt.Stdin)
	for _, f := range fresh {
		name := f.Name
		if slices.Contains(taken, name) { // the user took the proposed name for an earlier install
			name = discover.ProposeName(f.Path, f.Agent, taken)
		}
		add, err := askYesNo(in, stdout, fmt.Sprintf("Add %s (%s) as %s? [Y/n] ", config.HomeForm(f.Root, rt.Env.Home), f.Agent, name))
		if err != nil {
			return nil, err
		}
		if !add {
			continue
		}
		if name, err = askName(in, stdout, name, taken); err != nil {
			return nil, err
		}
		taken = append(taken, name)
		out = append(out, config.NewProfile{Name: name, Agent: f.Agent, Root: f.Root, Default: f.Default})
	}
	return out, nil
}

var errInputEnded = errors.New("input ended before every question was answered; nothing was written")

func readLine(in *bufio.Reader) (string, error) {
	s, err := in.ReadString('\n')
	if err != nil && (s == "" || !errors.Is(err, io.EOF)) {
		return "", errInputEnded
	}
	return strings.TrimSpace(s), nil
}

func askYesNo(in *bufio.Reader, out io.Writer, prompt string) (bool, error) {
	for {
		fmt.Fprint(out, prompt)
		s, err := readLine(in)
		if err != nil {
			return false, err
		}
		switch strings.ToLower(s) {
		case "", "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		fmt.Fprintln(out, "please answer y or n")
	}
}

// askName asks for the profile name; Enter keeps def.
func askName(in *bufio.Reader, out io.Writer, def string, taken []string) (string, error) {
	for {
		fmt.Fprintf(out, "Name [%s]: ", def)
		s, err := readLine(in)
		if err != nil {
			return "", err
		}
		switch {
		case s == "":
			return def, nil
		case !config.ValidName(s):
			fmt.Fprintf(out, "invalid name %q: use letters, digits, '.', '_' or '-', starting with a letter or digit\n", s)
		case slices.Contains(taken, s):
			fmt.Fprintf(out, "name %q is already taken\n", s)
		default:
			return s, nil
		}
	}
}
