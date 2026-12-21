package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/yamledit"
)

// NewProfile is a profile to add to the config file.
type NewProfile struct {
	Name string
	// Agent defaults to the registry's default agent, as in the YAML.
	Agent string
	// Root may start with "~"; it must be absolute after expansion.
	Root    string
	Default bool
}

// HomeForm spells root with a leading "~" when it is home or lies below it, so
// the config stays valid when the home directory moves. It never changes what
// the path means: the "~/..." spelling is used only when expanding it gives
// root back, otherwise root is returned as is. That covers a home that is a
// filesystem root ("/" or "C:\"), where the separator is already there.
func HomeForm(root, home string) string {
	root, home = filepath.Clean(root), filepath.Clean(home)
	if fsutil.EqualPath(root, home) {
		return "~"
	}
	prefix := homePrefix(home, filepath.Separator)
	if len(root) <= len(prefix) || !fsutil.EqualPath(root[:len(prefix)], prefix) {
		return root
	}
	short := "~/" + filepath.ToSlash(root[len(prefix):])
	if !fsutil.EqualPath(expand(short, home), root) {
		return root
	}
	return short
}

// homePrefix is what a path must start with to lie below home: home followed
// by one separator, unless home already ends with one (a filesystem root).
func homePrefix(home string, sep byte) string {
	if home != "" && home[len(home)-1] == sep {
		return home
	}
	return home + string(sep)
}

// ExpandHome replaces a leading "~" in p with home, like the loader does.
func ExpandHome(p, home string) string { return expand(p, home) }

// resolve fills the agent and expands and cleans the root.
func (np NewProfile) resolve(home string) NewProfile {
	if np.Agent == "" {
		np.Agent = agents.Default()
	}
	if np.Root = expand(np.Root, home); np.Root != "" {
		np.Root = filepath.Clean(np.Root)
	}
	return np
}

// checkNew validates np against the profiles already in c: the loader's own
// rules (name, duplicate name, one default per agent, absolute root), plus
// three that only matter when a profile is added, each mirroring sync's own
// preflight: the root must not be a link, must not be used by another profile,
// and a default profile must use the agent's standard root, where stock
// gentle-ai writes.
func (c *Config) checkNew(home string, np NewProfile) error {
	drv, ok := agents.Lookup(np.Agent)
	if !ok {
		return fmt.Errorf("unknown agent %q (known: %s)", np.Agent, strings.Join(agents.IDs(), ", "))
	}
	next := *c
	next.Profiles = append(slices.Clone(c.Profiles), Profile{Name: np.Name, Agent: np.Agent, Root: np.Root, Default: np.Default, Driver: drv})
	if err := next.validate(); err != nil {
		return err
	}
	if kind := fsutil.LinkKind(np.Root); kind != "" {
		return fsutil.LinkedRootError(np.Root, kind)
	}
	for _, p := range c.Profiles {
		if fsutil.SamePath(p.Root, np.Root) {
			return fmt.Errorf("root %s is already used by profile %q", np.Root, p.Name)
		}
	}
	if want := drv.DefaultRoot(home); np.Default && !fsutil.EqualPath(np.Root, want) {
		return fmt.Errorf("default %s profile root must be %s (stock gentle-ai writes there), got %s", np.Agent, want, np.Root)
	}
	return nil
}

// AddProfiles appends the profiles to the config file at path, in order. All
// are checked first, each against the file's profiles and the ones before it;
// nothing is written unless all pass. Comments and key order survive, the
// file keeps its mode, and roots under home are written in "~/..." form.
//
// nps is not modified. The profiles as written (agent defaulted, root
// expanded and cleaned) are returned, in order; use them, not nps, to report
// what was added.
func AddProfiles(path, home string, nps []NewProfile) ([]NewProfile, error) {
	cfg, err := Load(path, home)
	if err != nil {
		return nil, err
	}
	if len(nps) == 0 {
		return nil, nil
	}
	resolved := make([]NewProfile, 0, len(nps))
	for _, np := range nps {
		np = np.resolve(home)
		resolved = append(resolved, np)
		if err := cfg.checkNew(home, np); err != nil {
			return nil, err
		}
		drv, _ := agents.Lookup(np.Agent)
		cfg.Profiles = append(cfg.Profiles, Profile{Name: np.Name, Agent: np.Agent, Root: np.Root, Default: np.Default, Driver: drv})
	}
	err = editFile(path, home, func(top *yaml.Node) (bool, error) {
		seq, err := profilesSeq(top)
		if err != nil {
			return false, err
		}
		for _, np := range resolved {
			seq.Content = append(seq.Content, profileNode(np, home))
		}
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return resolved, nil
}

// RemoveProfile deletes the named profile from the config file. It touches
// nothing else: not the profile's folder, state or backups.
func RemoveProfile(path, home, name string) error {
	return editFile(path, home, func(top *yaml.Node) (bool, error) {
		seq := yamledit.Child(top, "profiles", false)
		if seq == nil || seq.Kind != yaml.SequenceNode {
			return false, fmt.Errorf("unknown profile %q", name)
		}
		i := slices.IndexFunc(seq.Content, func(p *yaml.Node) bool {
			n := yamledit.Child(p, "name", false)
			return n != nil && n.Value == name
		})
		if i < 0 {
			return false, fmt.Errorf("unknown profile %q", name)
		}
		seq.Content = slices.Delete(seq.Content, i, i+1)
		if len(seq.Content) == 0 {
			seq.Style = yaml.FlowStyle // an empty block list would print as [] anyway
		}
		return true, nil
	})
}

// Create writes a new config file with the given gentle-ai binary and
// profiles (possibly none). It never overwrites: an existing path is an error.
// The file appears whole or not at all (see fsutil.WriteFileExclusive), so an
// interrupted init leaves nothing that blocks a retry. The directory is
// created private to the user and so is the file, because it names a program
// that kunshi runs. The content is validated before anything
// is created.
//
// nps is not modified; the profiles as written (agent defaulted, root
// expanded and cleaned) are returned, in order.
func Create(path, home, gentleAI string, nps []NewProfile) ([]NewProfile, error) {
	top := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	top.Content = append(top.Content, scalar("gentle_ai"), scalar(gentleAI))
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	resolved := make([]NewProfile, 0, len(nps))
	for _, np := range nps {
		np = np.resolve(home)
		resolved = append(resolved, np)
		seq.Content = append(seq.Content, profileNode(np, home))
	}
	if len(nps) == 0 {
		seq.Style = yaml.FlowStyle
	}
	top.Content = append(top.Content, scalar("profiles"), seq)
	doc := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{top}, HeadComment: "kunshi configuration. Every key is explained at\nhttps://diegoazh.github.io/kunshi/configuration"}
	out, err := encode(doc)
	if err != nil {
		return nil, err
	}
	cfg, err := Parse(out, home)
	if err != nil {
		return nil, fmt.Errorf("refusing to write an invalid config: %w", err)
	}
	// Parse checks each profile alone; the cross-profile rules of adding apply
	// to a new config too.
	check := &Config{GentleAI: cfg.GentleAI}
	for _, p := range cfg.Profiles {
		if err := check.checkNew(home, NewProfile{Name: p.Name, Agent: p.Agent, Root: p.Root, Default: p.Default}); err != nil {
			return nil, err
		}
		check.Profiles = append(check.Profiles, p)
	}
	if err := CheckAbsent(path); err != nil {
		return nil, err
	}
	if err := fsutil.MkdirAllPrivate(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if err := fsutil.WriteFileExclusive(path, out, 0o600); err != nil {
		return nil, err
	}
	return resolved, nil
}

// CheckAbsent returns an error when something already exists at path, even a
// broken link: init never overwrites.
func CheckAbsent(path string) error {
	_, err := os.Lstat(path)
	switch {
	case err == nil:
		return fmt.Errorf("%s already exists; kunshi init never overwrites it (to add installs to it, run `kunshi profile discover`)", path)
	case errors.Is(err, os.ErrNotExist):
		return nil
	}
	return err
}

// profilesSeq returns the profiles list of the top-level mapping, creating it
// when the key is missing or empty, and turning an empty flow list ("[]")
// into a block list so appended profiles print as block entries.
func profilesSeq(top *yaml.Node) (*yaml.Node, error) {
	seq := yamledit.Child(top, "profiles", true)
	if seq.Kind == yaml.ScalarNode && seq.Tag == "!!null" {
		*seq = yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", HeadComment: seq.HeadComment, LineComment: seq.LineComment}
	}
	if seq.Kind != yaml.SequenceNode {
		return nil, errors.New("profiles is not a list")
	}
	if len(seq.Content) == 0 {
		seq.Style &^= yaml.FlowStyle
	}
	return seq, nil
}

func scalar(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
}

func profileNode(np NewProfile, home string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	n.Content = append(n.Content, scalar("name"), scalar(np.Name), scalar("agent"), scalar(np.Agent), scalar("root"), scalar(HomeForm(np.Root, home)))
	if np.Default {
		n.Content = append(n.Content, scalar("default"), &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
	}
	n.Content = append(n.Content, scalar("backups"), defaultBackupsNode())
	return n
}

// defaultBackupsNode is the backups block with the defaults.
func defaultBackupsNode() *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{
		scalar("auto_prune"), {Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(DefaultAutoPrune)},
		scalar("keep"), {Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(DefaultKeep)},
	}}
}

// EnsureBackups writes the backups block with the defaults into every profile
// of the config file that has none, and returns those profile names in order.
// Existing blocks and values are never touched; comments and key order
// survive. When no profile lacks the block the file is not written.
func EnsureBackups(path, home string) (added []string, err error) {
	err = editFile(path, home, func(top *yaml.Node) (bool, error) {
		seq := yamledit.Child(top, "profiles", false)
		if seq == nil || seq.Kind != yaml.SequenceNode {
			return false, nil
		}
		for _, p := range seq.Content {
			if p.Kind != yaml.MappingNode {
				continue
			}
			name := yamledit.Child(p, "name", false)
			if cur := yamledit.Child(p, "backups", false); cur != nil {
				if cur.Kind != yaml.ScalarNode || cur.Tag != "!!null" {
					continue
				}
				*cur = *defaultBackupsNode() // an empty "backups:" counts as missing
			} else {
				p.Content = append(p.Content, scalar("backups"), defaultBackupsNode())
			}
			if name != nil {
				added = append(added, name.Value)
			}
		}
		return len(added) > 0, nil
	})
	if err != nil {
		return nil, err
	}
	return added, nil
}
