// Package reconcile handles what stock gentle-ai writes outside the profile
// root when it runs under a temporary HOME (extra profiles).
//
// Every file left in the temporary HOME is classified by an allowlist: the
// shared one (SharedAllowlist: tooling and global gentle-ai output, per OS)
// plus the entries of the agent's driver. The result is skip (a link to the
// profile root), merge (handled by the agent's own merge step), discard
// (global or tooling output) or unknown, which stops the run.
// Errors name paths, never file contents: agent state files hold secrets.
package reconcile

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

// Action says what to do with a path found in the temporary HOME.
type Action int

// The possible actions.
const (
	Unknown Action = iota
	Skip
	Merge
	Discard
)

// AllowEntry is one allowlist rule. A Pattern ending in "/**" matches every
// file below that directory; any other pattern matches one exact path.
type AllowEntry struct {
	Pattern string
	Action  Action
	Reason  string
}

// Classify looks rel (slash-separated, relative to the temporary HOME) up in
// the allowlists, first match wins. The reason is empty for Unknown.
func Classify(allow []AllowEntry, rel string) (Action, string) {
	for _, e := range allow {
		if dir, ok := strings.CutSuffix(e.Pattern, "/**"); ok {
			if strings.HasPrefix(rel, dir+"/") {
				return e.Action, e.Reason
			}
		} else if rel == e.Pattern {
			return e.Action, e.Reason
		}
	}
	return Unknown, ""
}

// Result reports what Reconcile did.
type Result struct {
	Discarded []string
	// Merged is the agent's description of its merge step; empty when the
	// agent keeps nothing outside its root.
	Merged string
}

// MergeFunc is the agent's merge step. It runs only when every path in the
// temporary HOME is known and returns a short description of what it merged.
type MergeFunc func() (string, error)

// Reconcile classifies everything under tempHome and, when all of it is known,
// runs merge (which may be nil). Nothing is merged unless every path is known.
func Reconcile(tempHome string, allow []AllowEntry, merge MergeFunc) (Result, error) {
	var res Result
	var unknown []string
	err := filepath.WalkDir(tempHome, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(tempHome, p)
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		act, _ := Classify(allow, rel)
		if act == Skip && d.IsDir() {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		switch act {
		case Discard:
			res.Discarded = append(res.Discarded, rel)
		case Unknown:
			unknown = append(unknown, rel)
		}
		return nil
	})
	if err != nil {
		return res, err
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return res, fmt.Errorf("stock gentle-ai wrote paths this tool does not know how to handle (add them to the reconcile allowlist deliberately): %s", strings.Join(unknown, ", "))
	}
	sort.Strings(res.Discarded)
	if merge != nil {
		var err error
		res.Merged, err = merge()
		return res, err
	}
	return res, nil
}
