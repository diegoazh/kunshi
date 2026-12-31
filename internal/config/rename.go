package config

import (
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/diegoazh/kunshi/internal/yamledit"
)

// CheckRename reports why RenameProfile would refuse, and writes nothing.
func CheckRename(path, home, from, to string) error {
	_, _, err := prepareEdit(path, home, renameMutation(from, to))
	return err
}

// RenameProfile changes the name of one profile in the config file and nothing
// else: every other key, the comments and the order stay.
func RenameProfile(path, home, from, to string) error {
	return editFile(path, home, renameMutation(from, to))
}

// renameMutation refuses a new name that another profile has, also when it
// differs only in case: on a case-insensitive file system the two would share
// their state.
func renameMutation(from, to string) func(top *yaml.Node) (bool, error) {
	return func(top *yaml.Node) (bool, error) {
		if !ValidName(to) {
			return false, fmt.Errorf("invalid profile name %q: use letters, digits, '.', '_' or '-', starting with a letter or digit", to)
		}
		if from == to {
			return false, errors.New("the new name is the same as the old one")
		}
		var target *yaml.Node
		var taken string
		if seq := yamledit.Child(top, "profiles", false); seq != nil && seq.Kind == yaml.SequenceNode {
			for _, p := range seq.Content {
				switch n := yamledit.Child(p, "name", false); {
				case n == nil:
				case n.Value == from:
					target = n
				case strings.EqualFold(n.Value, to):
					taken = n.Value
				}
			}
		}
		switch {
		case target == nil:
			return false, fmt.Errorf("unknown profile %q", from)
		case taken != "":
			return false, fmt.Errorf("a profile named %q already exists", taken)
		}
		target.Value, target.Tag = to, "!!str"
		return true, nil
	}
}
