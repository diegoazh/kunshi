package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"

	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/yamledit"
)

// Acceptance is what `kunshi accept` and `kunshi review` record after the user
// has reviewed upstream changes to the instruction file.
type Acceptance struct {
	KeepBlocks   []string // appended to instruction_file.keep_blocks
	AcceptedText []string // appended to instruction_file.accepted_text
	DropBlocks   []string // appended to instruction_file.drop_blocks
}

// Accept edits the config file in place through the yaml.v3 Node API, so
// comments and key order survive. alias is the driver's alternative key for
// instruction_file ("" for none); the key the user already uses is edited.
// extra, when not nil, edits the profile's post_rules node for agent-specific
// rules. The edited document is validated before it replaces the file; on any
// error the file is untouched. The edited document is checked with the real
// home, as Load does, so a "~/" root stays absolute on every OS.
func Accept(path, home, profile, alias string, a Acceptance, extra func(postRules *yaml.Node) error) error {
	d := Decision{Profile: profile, Alias: alias, Acceptance: a}
	if extra != nil {
		d.Extra = append(d.Extra, extra)
	}
	return Record(path, home, []Decision{d})
}

// Decision is what one profile's config records about upstream changes.
type Decision struct {
	Profile, Alias string
	Acceptance
	// Extra edit the profile's post_rules node for agent-specific rules.
	Extra []func(postRules *yaml.Node) error
}

// Record writes several decisions with one edit of the file, as Accept does:
// all of them are written or none.
func Record(path, home string, decisions []Decision) error {
	return editFile(path, home, recording(path, decisions))
}

// Prepare is Record without the write: it returns the validated new content of
// the config and whether there is anything to change.
func Prepare(path, home string, decisions []Decision) ([]byte, bool, error) {
	return prepareEdit(path, home, recording(path, decisions))
}

func recording(path string, decisions []Decision) func(top *yaml.Node) (bool, error) {
	return func(top *yaml.Node) (bool, error) {
		changed := false
		for _, d := range decisions {
			prof := findProfile(top, d.Profile)
			if prof == nil {
				return false, fmt.Errorf("profile %q not found in %s", d.Profile, path)
			}
			generic := len(d.KeepBlocks) + len(d.DropBlocks) + len(d.AcceptedText)
			if generic == 0 && len(d.Extra) == 0 {
				continue
			}
			changed = true
			rules := yamledit.Child(prof, "post_rules", false)
			if generic > 0 {
				cm := yamledit.Child(rules, "instruction_file", false)
				if cm == nil && d.Alias != "" {
					cm = yamledit.Child(rules, d.Alias, false)
				}
				if cm == nil {
					return false, fmt.Errorf("profile %q has no instruction_file rule", d.Profile)
				}
				for _, l := range []struct {
					key   string
					items []string
				}{{"keep_blocks", d.KeepBlocks}, {"drop_blocks", d.DropBlocks}, {"accepted_text", d.AcceptedText}} {
					if len(l.items) > 0 {
						yamledit.AppendUnique(yamledit.Child(cm, l.key, true), l.items)
					}
				}
			}
			for _, extra := range d.Extra {
				if err := extra(rules); err != nil {
					return false, fmt.Errorf("profile %q: %w", d.Profile, err)
				}
			}
		}
		return changed, nil
	}
}

// editFile is the shared way to change the user's config in place: it reads
// path, parses it into a yaml.v3 Node tree (so comments and key order survive),
// lets mutate edit the top-level mapping and, when mutate reports a change,
// validates the result with the real home before atomically replacing the
// file. The file keeps its mode. On any error the file is untouched.
func editFile(path, home string, mutate func(top *yaml.Node) (changed bool, err error)) error {
	out, changed, err := prepareEdit(path, home, mutate)
	if err != nil || !changed {
		return err
	}
	// The user's own config, edited on request: a symlinked config keeps its
	// link and the real file is updated.
	return fsutil.WriteFileKeepLink(path, out, 0o600)
}

// prepareEdit is editFile without the write: it returns the validated new
// content and whether mutate changed anything.
func prepareEdit(path, home string, mutate func(top *yaml.Node) (changed bool, err error)) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, false, fmt.Errorf("%s: %w", path, err)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, false, fmt.Errorf("%s: top level is not a mapping", path)
	}
	changed, err := mutate(doc.Content[0])
	if err != nil || !changed {
		return nil, false, err
	}
	out, err := encode(&doc)
	if err != nil {
		return nil, false, err
	}
	if _, err := Parse(out, home); err != nil {
		return nil, false, fmt.Errorf("refusing to write an invalid config: %w", err)
	}
	return out, true, nil
}

func encode(doc *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := errors.Join(enc.Encode(doc), enc.Close()); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func findProfile(root *yaml.Node, name string) *yaml.Node {
	profiles := yamledit.Child(root, "profiles", false)
	if profiles == nil || profiles.Kind != yaml.SequenceNode {
		return nil
	}
	for _, p := range profiles.Content {
		if n := yamledit.Child(p, "name", false); n != nil && n.Value == name {
			return p
		}
	}
	return nil
}
