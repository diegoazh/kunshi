package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/diegoazh/kunshi/internal/engine"
)

// recoverRename undoes a rename that was interrupted, under the run lock and
// before the command's own work, and says so.
func recoverRename(rt Runtime, cfgPath string, stdout io.Writer) error {
	line, err := engine.RecoverRename(rt.Env, cfgPath)
	if line != "" {
		fmt.Fprintln(stdout, line)
	}
	return err
}

// recoverRuns finishes what a run that was cut short left, a rename first and
// then a review. The caller holds the run lock.
func recoverRuns(rt Runtime, cfgPath, restoring, id string, stdout io.Writer) error {
	if err := recoverRename(rt, cfgPath, stdout); err != nil {
		return err
	}
	for _, n := range engine.FinishReview(rt.Env, restoring, id) {
		fmt.Fprintln(stdout, n)
	}
	return nil
}

// lockedChange is locked for a command that changes the profiles: nothing left
// by an earlier run may still be waiting when it does.
func lockedChange(rt Runtime, cfgPath string, stdout io.Writer, fn func() error) error {
	return locked(rt, func() error {
		if err := recoverRuns(rt, cfgPath, "", "", stdout); err != nil {
			return err
		}
		if engine.ReviewInterrupted(rt.Env) {
			return errors.New("an interrupted review has to be finished first; fix what was said above and try again")
		}
		return fn()
	})
}

func runRename(rt Runtime, rest []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("profile rename", flag.ContinueOnError)
	var cfgPath string
	configFlag(fs, rt, &cfgPath)
	pos, code, done := parseFlags(fs, "profile rename", rest, true, stdout, stderr)
	if done {
		return code
	}
	switch {
	case len(pos) < 2:
		fmt.Fprintln(stderr, "profile rename: OLD and NEW are required")
		return ExitError
	case len(pos) > 2:
		fmt.Fprintf(stderr, "profile rename: unexpected argument %q\n", pos[2])
		return ExitError
	}
	var res engine.RenameResult
	if err := lockedChange(rt, cfgPath, stdout, func() (err error) {
		res, err = engine.RenameProfile(rt.Env, cfgPath, pos[0], pos[1])
		return err
	}); err != nil {
		fmt.Fprintf(stderr, "profile rename: %v\n", err)
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(stderr, "run `kunshi init` to create it")
		}
		return ExitError
	}
	fmt.Fprintf(stdout, "renamed profile %s to %s\n", pos[0], pos[1])
	var moved []string
	if n := len(res.Backups) + len(res.Unreadable); n > 0 {
		moved = append(moved, backupsWord(n))
	}
	for _, h := range []struct {
		moved bool
		what  string
	}{
		{res.LastSync, "last sync record"},
		{res.GentleAIHome, "gentle-ai home"},
		{res.Upstream, "upstream records"},
		{res.Remembered, "remembered entries"},
	} {
		if h.moved {
			moved = append(moved, h.what)
		}
	}
	if len(moved) == 0 {
		fmt.Fprintln(stdout, "no history to move")
	} else {
		fmt.Fprintf(stdout, "moved: %s\n", strings.Join(moved, ", "))
	}
	for _, id := range res.Unreadable {
		fmt.Fprintf(stdout, "backup %s has a corrupt or mismatched manifest; it moved unchanged\n", id)
	}
	return ExitOK
}
