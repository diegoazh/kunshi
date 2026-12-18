package gaexec

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The test binary doubles as the program gaexec runs, so these tests work on
// every OS without shell scripts: with GP_GAEXEC_HELPER set it behaves as the
// named helper and exits instead of running the tests.
const helperEnv = "GP_GAEXEC_HELPER"

func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) != "" {
		os.Exit(helperMain())
	}
	os.Exit(m.Run())
}

// helperBin is the program to run and helperEnviron the environment that makes
// it behave as mode, on top of the process environment and extra "K=V" pairs.
func helperBin(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func helperEnviron(mode string, extra ...string) []string {
	return append(append(os.Environ(), helperEnv+"="+mode), extra...)
}

func helperMain() int {
	switch mode := os.Getenv(helperEnv); mode {
	case "lstatmode":
		// Prints how this process sees the path in HELPER_PATH: a junction is
		// a symlink only with GODEBUG=winsymlink=0.
		st, err := os.Lstat(os.Getenv("HELPER_PATH"))
		if err != nil {
			fmt.Println("error:", err)
			return 1
		}
		fmt.Println("symlink:", st.Mode()&os.ModeSymlink != 0)
		fmt.Println("godebug:", os.Getenv("GODEBUG"))
	case "version":
		fmt.Println("gentle-ai 5.1.0")
		fmt.Println("extra")
	case "exit3":
		return 3
	case "record":
		wd, _ := os.Getwd()
		lines := []string{os.Getenv("HOME"), os.Getenv("GENTLE_AI_HOME"), os.Getenv("GENTLE_AI_NO_SELF_UPDATE"), os.Getenv("CLAUDE_CONFIG_DIR"), wd}
		lines = append(lines, os.Args[1:]...)
		if err := os.WriteFile(os.Getenv("HELPER_RECORD"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			return 4
		}
		fmt.Println("hello")
	case "lines":
		for i := 0; i < 40; i++ {
			fmt.Printf("line %d\n", i)
		}
		return 7
	case "sleep":
		time.Sleep(30 * time.Second)
	case "orphan", "orphanwait":
		// Start a grandchild that inherits the output pipe and outlives us.
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), helperEnv+"=sleep")
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		if err := c.Start(); err != nil {
			return 5
		}
		if err := os.WriteFile(os.Getenv("HELPER_PIDFILE"), []byte(strconv.Itoa(c.Process.Pid)), 0o600); err != nil {
			return 6
		}
		fmt.Println("started")
		if mode == "orphanwait" {
			time.Sleep(30 * time.Second)
		}
	default:
		fmt.Fprintln(os.Stderr, "unknown helper", mode)
		return 2
	}
	return 0
}
