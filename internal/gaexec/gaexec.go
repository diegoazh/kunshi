// Package gaexec runs the stock gentle-ai binary with a controlled environment.
package gaexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// waitDelay bounds how long Run waits for the output pipes after gentle-ai has
// exited or been cancelled. A grandchild (a tool gentle-ai started) that keeps
// the pipe open would otherwise hang the exit. A variable so tests can shorten it.
var waitDelay = 5 * time.Second

// hostOS is the OS gentle-ai runs on; a variable so tests can pick the branch.
var hostOS = runtime.GOOS

// mergeGodebug returns the GODEBUG value for the gentle-ai child on Windows:
// the user's own settings, with winsymlink=0 last (the last entry for a key
// wins) and any earlier winsymlink entry dropped.
//
// Why: since Go 1.23 a program sees a junction as an irregular file, not as a
// link, and stock gentle-ai (a Go program) then fails on every path below a
// junction, which is how an extra profile's root is reached. winsymlink=0 is
// the Go runtime's compatibility setting that restores the old view (observed
// with gentle-ai 5.1.0 and 5.3.0). It is read by gentle-ai's own runtime from
// its environment, so it is set for that child only, never for this process,
// and it depends on Go keeping that setting: the Go team may remove a
// compatibility setting after a few releases, and then gentle-ai needs a fix
// of its own.
func mergeGodebug(existing string) string {
	var keep []string
	for _, f := range strings.Split(existing, ",") {
		if f = strings.TrimSpace(f); f != "" && !strings.HasPrefix(f, "winsymlink=") {
			keep = append(keep, f)
		}
	}
	return strings.Join(append(keep, "winsymlink=0"), ",")
}

// Options describes one invocation.
type Options struct {
	Bin          string
	Args         []string
	Home         string // HOME and working directory
	GentleAIHome string // GENTLE_AI_HOME; empty leaves gentle-ai's default
	TempDir      string // temp directory (TMPDIR, TEMP, TMP); empty leaves it unchanged
	// Isolated marks Home as a temporary HOME: the XDG_* variables and, per
	// platform (homeenv_*.go), the user-profile variables point inside it.
	Isolated bool
	// Set overrides variables last (the agent driver's isolation env).
	Set map[string]string
	// Drop removes variables from the base environment.
	Drop    []string
	Environ []string // base environment, usually os.Environ()
}

// Env returns base with every variable named in drop removed and then the
// overrides applied.
func Env(base []string, set map[string]string, drop ...string) []string {
	skip := map[string]bool{}
	for _, d := range drop {
		skip[d] = true
	}
	for k := range set {
		skip[k] = true
	}
	var out []string
	for _, kv := range base {
		if k, _, _ := strings.Cut(kv, "="); !skip[k] {
			out = append(out, kv)
		}
	}
	for k, v := range set {
		out = append(out, k+"="+v)
	}
	return out
}

// Lookup returns the value of key in an environment slice ("" when unset).
// Like a real environment, the last assignment wins.
func Lookup(environ []string, key string) string {
	v := ""
	for _, kv := range environ {
		if k, val, ok := strings.Cut(kv, "="); ok && k == key {
			v = val
		}
	}
	return v
}

// RunEnv returns the environment the binary runs with.
func (o Options) RunEnv() []string {
	set := map[string]string{
		"HOME": o.Home,
		// Self-update would replace the binary mid-run (selfUpdate in
		// gentle-ai internal/app/selfupdate.go honours exactly this variable).
		"GENTLE_AI_NO_SELF_UPDATE": "1",
	}
	drop := append([]string{"GENTLE_AI_HOME"}, o.Drop...)
	if o.GentleAIHome != "" {
		set["GENTLE_AI_HOME"] = o.GentleAIHome
	}
	if o.Isolated {
		set["XDG_CONFIG_HOME"] = filepath.Join(o.Home, ".config")
		set["XDG_DATA_HOME"] = filepath.Join(o.Home, ".local", "share")
		set["XDG_STATE_HOME"] = filepath.Join(o.Home, ".local", "state")
		set["XDG_CACHE_HOME"] = filepath.Join(o.Home, ".cache")
		for k, v := range platformHomeEnv(o.Home) {
			set[k] = v
		}
	}
	if o.TempDir != "" {
		for k, v := range platformTempEnv(o.TempDir) {
			set[k] = v
		}
	}
	if hostOS == "windows" {
		set["GODEBUG"] = mergeGodebug(Lookup(o.Environ, "GODEBUG"))
	}
	for k, v := range o.Set {
		set[k] = v
	}
	return Env(o.Environ, set, drop...)
}

// Result is what a run of the binary reports besides its error.
type Result struct {
	Output string // combined standard output and error
	// Lingering is true when gentle-ai exited successfully but a process it
	// started still held its output open after the wait delay: that process may
	// still be running and writing. It was detached, never killed, and the run is
	// not a failure.
	Lingering bool
}

// Run executes the binary and returns its combined output. On failure the
// error carries the last lines of that output.
func Run(ctx context.Context, o Options) (string, error) {
	r, err := Exec(ctx, o)
	return r.Output, err
}

// Exec is Run with the typed Result.
func Exec(ctx context.Context, o Options) (Result, error) {
	cmd := exec.CommandContext(ctx, o.Bin, o.Args...)
	cmd.Dir, cmd.Env = o.Home, o.RunEnv()
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	cmd.WaitDelay = waitDelay
	var res Result
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		// gentle-ai exited successfully but a child it started still held the
		// output open; the pipes were closed so the exit does not hang.
		buf.WriteString("\n(a child process was still holding gentle-ai's output after it exited; it was detached)\n")
		res.Lingering = true
		err = nil
	}
	res.Output = buf.String()
	if err != nil {
		why := ""
		if ctx.Err() != nil {
			// The run was cancelled (SIGINT, SIGTERM or SIGHUP) and the child was
			// killed; the system's own text ("signal: killed") would hide that.
			why = " (interrupted: the run was cancelled and gentle-ai was stopped)"
		}
		detail := tail(res.Output, 15)
		if detail != "" {
			detail = "\n" + detail // nothing printed: the text ends with the cause
		}
		return res, fmt.Errorf("%s %s%s: %w%s", filepath.Base(o.Bin), strings.Join(o.Args, " "), why, err, detail)
	}
	return res, nil
}

// Version returns the first line of `<bin> version`.
func Version(ctx context.Context, bin, home string, environ []string) (string, error) {
	out, err := Run(ctx, Options{Bin: bin, Args: []string{"version"}, Home: home, Environ: environ})
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	return strings.TrimSpace(first), nil
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
