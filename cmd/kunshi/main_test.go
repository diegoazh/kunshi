package main

import (
	"os"
	"testing"

	"github.com/diegoazh/kunshi/internal/fakega"
)

// envRunMain makes the test binary behave as the kunshi command, so
// tests can start it as a real process and signal it. It is checked before the
// fake gentle-ai marker, because the command passes that marker on to the
// gentle-ai it starts (which is this same binary).
const envRunMain = "GP_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(envRunMain) == "1" {
		// The gentle-ai this command starts is the same binary: it must not
		// see the selector, only the fake marker.
		os.Unsetenv(envRunMain)
		os.Exit(run(os.Args[1:]))
	}
	fakega.MaybeRun()
	os.Exit(m.Run())
}

// run only reaches commands that need no configuration here, so the test
// never reads the real HOME config or state.
func TestRunHelpAndUnknown(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if code := run([]string{"help"}); code != 0 {
		t.Errorf("help: %d", code)
	}
	if code := run([]string{"bogus"}); code != 1 {
		t.Errorf("bogus: %d", code)
	}
}

func TestRunWithoutConfigFailsAndWithoutHomeFails(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if code := run([]string{"status"}); code != 1 {
		t.Errorf("missing config: %d", code)
	}
	t.Setenv("HOME", "")
	if code := run([]string{"status"}); code != 1 {
		t.Errorf("no HOME: %d", code)
	}
}

func TestRunRejectsRelativeStateDir(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KUNSHI_STATE_DIR", "relative/state")
	if code := run([]string{"status"}); code != 1 {
		t.Errorf("relative state dir: %d", code)
	}
}
