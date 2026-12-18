// Package discover finds the agent installs on this machine that could become
// profiles. It is agent-neutral: each driver declares its candidates and
// markers (agents.Discoverer); the rules here are the same for every agent.
package discover

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/fsutil"
)

// Found is one install that looks like an agent profile.
type Found struct {
	Agent string
	// Root is the install's directory as spelled by the driver's candidates,
	// except that the agent's standard root always has the driver's spelling.
	Root string
	// Path is the candidate as the driver spelled it. It is the link itself
	// when Root is the directory a link resolves to; the proposed name comes
	// from it, and so must any later proposal (ProposeName(Path, ...)).
	Path string
	// Name is the proposed profile name: valid, and free among the configured
	// profiles and the earlier proposals.
	Name string
	// Default is true when this is the agent's standard root and the agent has
	// no default profile yet.
	Default bool
	// ConfiguredAs is the name of the configured profile that already uses
	// Root, or "" when the install is new.
	ConfiguredAs string
}

// Find returns the installs of every registered agent that has discovery, in
// agent id order and, within an agent, in candidate order. existing is the list
// of configured profiles (nil for a new config).
//
// sync accepts only real directories as roots, so a candidate that is a link
// is proposed as the directory it resolves to (named after the link), unless
// that directory is itself a candidate, in which case the real one is listed
// and the link is dropped. A link whose real directory cannot be a profile is
// skipped, and notes says why.
func Find(home string, getenv func(string) string, existing []config.Profile) (found []Found, notes []string) {
	taken := make([]string, 0, len(existing))
	for _, p := range existing {
		taken = append(taken, p.Name)
	}
	for _, drv := range agents.All() {
		dsc, ok := drv.(agents.Discoverer)
		if !ok {
			continue
		}
		spec := dsc.Discovery(home, getenv)
		hasDefault := slices.ContainsFunc(existing, func(p config.Profile) bool { return p.Default && p.Agent == drv.ID() })
		std := drv.DefaultRoot(home)
		paths := candidates(spec)
		// Real directories first: they win over any link to them.
		var reals, done []string
		for _, p := range paths {
			if fsutil.LinkKind(p) == "" && installProblem(p, spec.Markers) == isInstall {
				if c, err := fsutil.Canonical(p); err == nil {
					reals = append(reals, c)
				}
			}
		}
		has := func(l []string, c string) bool {
			return slices.ContainsFunc(l, func(o string) bool { return fsutil.EqualPath(o, c) })
		}
		for _, path := range paths {
			root, isLink := path, fsutil.LinkKind(path) != ""
			if isLink {
				real, note := resolveLink(path, spec.Markers)
				if note != "" {
					notes = append(notes, "skipped "+note)
					continue
				}
				if has(reals, real) {
					continue // the real directory is listed on its own
				}
				root = real
			} else if installProblem(path, spec.Markers) != isInstall {
				continue
			}
			c, err := fsutil.Canonical(root)
			if err != nil || has(done, c) {
				continue
			}
			done = append(done, c)
			isStd := !isLink && fsutil.SamePath(root, std)
			if isStd {
				root = std
			}
			f := Found{Agent: drv.ID(), Root: root, Path: path}
			for _, p := range existing {
				if fsutil.SamePath(p.Root, root) {
					f.ConfiguredAs = p.Name
					break
				}
			}
			if f.ConfiguredAs == "" {
				f.Name = ProposeName(path, drv.ID(), taken)
				taken = append(taken, f.Name)
				f.Default = isStd && !hasDefault
			}
			found = append(found, f)
		}
	}
	return found, notes
}

// candidates expands a spec into directory paths, without duplicates, in the
// order the driver listed them; siblings of one base come sorted by name.
func candidates(spec agents.DiscoverySpec) []string {
	var out []string
	add := func(p string) {
		if p = filepath.Clean(p); !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	for _, p := range spec.Exact {
		add(p)
	}
	for _, base := range spec.Siblings {
		entries, err := os.ReadDir(filepath.Dir(base))
		if err != nil {
			continue
		}
		prefix := filepath.Base(base) + "-"
		for _, e := range entries { // ReadDir sorts by name
			if strings.HasPrefix(e.Name(), prefix) {
				add(filepath.Join(filepath.Dir(base), e.Name()))
			}
		}
	}
	return out
}

// problem is the reason a directory is not an agent install; isInstall means
// there is none.
type problem int

const (
	isInstall problem = iota
	notDirectory
	backupCopy
	noMarker
)

// String is the reason as the notes word it ("which looks like a backup copy").
func (p problem) String() string {
	switch p {
	case notDirectory:
		return "not a directory"
	case backupCopy:
		return "looks like a backup copy"
	case noMarker:
		return "does not look like an agent install"
	}
	return ""
}

// installProblem applies the generic rules: a directory (links followed), not
// named like a backup copy, holding at least one marker. It returns isInstall
// for an install, else the reason it is not one.
func installProblem(root string, markers []string) problem {
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return notDirectory
	}
	if backupLike(filepath.Base(root)) {
		return backupCopy
	}
	for _, m := range markers {
		if _, err := os.Stat(filepath.Join(root, m)); err == nil {
			return isInstall
		}
	}
	return noMarker
}

// resolveLink resolves a candidate that is a link to its real directory. When
// that directory cannot be a profile, note says why: the directory problem is
// worded like sync's preflight ("profile root X is not a directory").
func resolveLink(path string, markers []string) (real, note string) {
	target, ok := fsutil.LinkTarget(path)
	if !ok { // it stopped being a link, or the target text cannot be read
		return "", fmt.Sprintf("%s: it is a symlink whose target cannot be read", path)
	}
	notDir := func(dir string) string {
		return fmt.Sprintf("%s: it is a symlink to %s, and profile root %s is not a directory", path, target, dir)
	}
	real, err := fsutil.Canonical(path)
	if err != nil {
		return "", notDir(target) // nothing to resolve to: name the text of the link
	}
	switch p := installProblem(real, markers); p {
	case isInstall:
		return real, ""
	case notDirectory:
		return "", notDir(real)
	default:
		return "", fmt.Sprintf("%s: it is a symlink to %s, which %s", path, real, p)
	}
}

// backupTokens are the words that make a directory name a backup or leftover
// copy (".claude.bak", ".claude-old", ".claude.LEGACY-merged-2026..."), alone
// or followed by digits.
var backupTokens = regexp.MustCompile(`^(bak|backup|old|orig|legacy)[0-9]*$`)

var nameSplit = regexp.MustCompile(`[.\-_ ]+`)

func backupLike(name string) bool {
	if strings.HasSuffix(name, "~") {
		return true
	}
	for _, tok := range nameSplit.Split(strings.ToLower(name), -1) {
		if backupTokens.MatchString(tok) {
			return true
		}
	}
	return false
}

var (
	notNameChar = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	startTrim   = regexp.MustCompile(`^[^A-Za-z0-9]+`)
)

// ProposeName derives a profile name from a root: its base name without the
// leading dot, reduced to the characters a profile name allows, and suffixed
// -2, -3, ... while it is in taken. A base with nothing usable falls back to
// the agent id.
func ProposeName(root, agent string, taken []string) string {
	n := notNameChar.ReplaceAllString(filepath.Base(root), "-")
	n = strings.TrimRight(startTrim.ReplaceAllString(n, ""), "-")
	if n == "" || !config.ValidName(n) {
		n = agent
	}
	name := n
	for i := 2; slices.Contains(taken, name); i++ {
		name = fmt.Sprintf("%s-%d", n, i)
	}
	return name
}
