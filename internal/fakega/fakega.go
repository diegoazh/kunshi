// Package fakega is test support: a fake gentle-ai that is the test binary
// itself, so unit tests run on every OS without shell scripts.
//
// A package's TestMain calls MaybeRun first; Install copies the test binary to
// a path that tests hand to the engine as the gentle-ai binary, with
// GP_FAKE_GENTLE_AI=1 in the environment it is run with. The fake resolves its
// root exactly as the agent's driver says stock gentle-ai would (StockRoot), so
// a test proves an isolation by observing where the fake wrote.
//
// Behaviour is configured by environment variables, all optional:
//
//	FAKE_RECORD          file that receives HOME, GAI, NOSELF, ARGS lines per run
//	FAKE_RECORD_ENV      file that receives ROOT and the variables named in FAKE_RECORD_VARS, one NAME=value line each
//	FAKE_RECORD_VARS     comma list of environment variable names to record
//	FAKE_INSTR           file copied to <root>/<instruction file>
//	FAKE_SETTINGS        file copied to <root>/settings.json
//	FAKE_OUTSIDE         relpath=srcfile; copies srcfile to $HOME/relpath
//	FAKE_PATHFILES       comma list of root-relative files whose content is "path=<root>/<rel>"
//	FAKE_REFUSE_LINK     fail when the instruction file is a symlink, like gentle-ai 5.3.0
//	FAKE_REFUSE_LINK_FILES  comma list of root-relative files that fail the run when they are symlinks, like a linked settings.json with gentle-ai 5.3.0
//	FAKE_PARTIAL         write a partial result and fail
//	FAKE_FAIL_MSG        print this text to standard error and fail before writing anything
//	FAKE_LEAK            write the temporary HOME path into the root
//	FAKE_LEAKFILE        root-relative file that receives the temporary HOME path
//	FAKE_RAWHOME_FROM, FAKE_RAWHOME_TO  with FAKE_LEAKFILE: the leaked path is spelled with FROM replaced by TO, as the temporary HOME looked before its links were resolved
//	FAKE_UNEXPECTED      relpath of an unknown file to create under $HOME
//	FAKE_NEWTOP          name of a new top-level file to create in the root
//	FAKE_HANG            file that is created once the fake has written into the root; it then sleeps for FAKE_HANG_FOR (a Go duration, default 1m) so a test can interrupt it
//	FAKE_SIBLING         name of a new entry to create next to the root
//	FAKE_NEWTOP2         like FAKE_NEWTOP, for a second entry
//	FAKE_EARLY           root-relative file written before anything else, so a failing run leaves it
//	FAKE_TEMPPATHS       comma list of root-relative files that receive paths under the temporary HOME, or under HOME, as link=, home= and json= lines
//	FAKE_MODULE          root-relpath=srcfile; copies srcfile below the root
//	FAKE_UNREADABLE      root-relative file created with no permissions
//	FAKE_SWAP            old=new: replaces the root folder old with a link to the folder new
//	FAKE_LIST            comma list of root-relative paths reported as changed, in gentle-ai's format
//	FAKE_LIST_HEADER     replaces the header line of that report
package fakega

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/agents"
)

// EnvMarker turns the test binary into the fake gentle-ai.
const EnvMarker = "GP_FAKE_GENTLE_AI"

// MaybeRun runs the fake and exits when the marker is set; otherwise it returns.
// Call it first in TestMain.
func MaybeRun() {
	if os.Getenv(EnvMarker) != "1" {
		return
	}
	os.Exit(run(os.Args[1:]))
}

// Install copies the running test binary to dir/gentle-ai and returns its path.
func Install(t testing.TB, dir string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := "gentle-ai"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dst := filepath.Join(dir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return dst
}

func appendLines(path string, lines ...string) {
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, strings.Join(lines, "\n"))
}

func write(path string, data []byte) {
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(3)
	}
}

// hangDuration is how long FAKE_HANG sleeps: the given Go duration, else a minute.
func hangDuration(s string) time.Duration {
	if d, err := time.ParseDuration(s); err == nil {
		return d
	}
	return time.Minute
}

func copyFile(src, dst string) {
	data, err := os.ReadFile(src)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(3)
	}
	write(dst, data)
}

func run(args []string) int {
	if len(args) > 0 && args[0] == "version" {
		fmt.Println("gentle-ai 9.9.9")
		return 0
	}
	agent, dry := "", false
	for i, a := range args {
		switch {
		case a == "--agent" && i+1 < len(args):
			agent = args[i+1]
		case a == "--dry-run":
			dry = true
		}
	}
	home := os.Getenv("HOME")
	appendLines(os.Getenv("FAKE_RECORD"), "HOME="+home, "GAI="+os.Getenv("GENTLE_AI_HOME"), "NOSELF="+os.Getenv("GENTLE_AI_NO_SELF_UPDATE"), "ARGS="+strings.Join(args, " "))
	drv, ok := agents.Lookup(agent)
	if !ok {
		fmt.Fprintf(os.Stderr, "fake gentle-ai: unknown agent %q\n", agent)
		return 2
	}
	root := drv.StockRoot(home, os.Getenv)
	recorded := []string{"ROOT=" + root}
	for _, name := range strings.Split(os.Getenv("FAKE_RECORD_VARS"), ",") {
		if name != "" {
			recorded = append(recorded, name+"="+os.Getenv(name))
		}
	}
	appendLines(os.Getenv("FAKE_RECORD_ENV"), recorded...)
	if dry {
		return 0
	}
	instr := filepath.Join(root, drv.InstructionFile())
	if st, err := os.Lstat(instr); err == nil && st.Mode()&os.ModeSymlink != 0 && os.Getenv("FAKE_REFUSE_LINK") != "" {
		// Upstream 5.3.0 fails a real run with this text for every agent and
		// leaves a dry run alone (observed).
		fmt.Fprintf(os.Stderr, "Error: execute sync pipeline: sync persona for %q: read existing file %q: refusing to read symlink %q\n", agent, instr, instr)
		return 1
	}
	for _, rel := range strings.Split(os.Getenv("FAKE_REFUSE_LINK_FILES"), ",") {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if st, err := os.Lstat(p); rel != "" && err == nil && st.Mode()&os.ModeSymlink != 0 {
			fmt.Fprintf(os.Stderr, "Error: execute sync pipeline: read existing file %q: refusing to read symlink %q\n", p, p)
			return 1
		}
	}
	if msg := os.Getenv("FAKE_FAIL_MSG"); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		return 1
	}
	if rel := os.Getenv("FAKE_EARLY"); rel != "" {
		write(filepath.Join(root, filepath.FromSlash(rel)), []byte("early\n"))
	}
	if from, to, ok := strings.Cut(os.Getenv("FAKE_SWAP"), "="); ok {
		_ = os.RemoveAll(filepath.Join(root, from))
		_ = os.Symlink(filepath.Join(root, to), filepath.Join(root, from))
	}
	_ = os.MkdirAll(filepath.Join(root, "skills", "gentle-skill"), 0o755)
	if os.Getenv("FAKE_PARTIAL") != "" {
		write(instr, []byte("partial\n"))
		write(filepath.Join(root, "skills", "gentle-skill", "new.md"), []byte("new\n"))
		fmt.Fprintln(os.Stderr, "boom")
		return 1
	}
	if f := os.Getenv("FAKE_INSTR"); f != "" {
		copyFile(f, instr)
	}
	write(filepath.Join(root, "skills", "gentle-skill", "SKILL.md"), []byte("skill\n"))
	if h := os.Getenv("FAKE_HANG"); h != "" {
		write(h, []byte("ready\n"))
		time.Sleep(hangDuration(os.Getenv("FAKE_HANG_FOR")))
	}
	if f := os.Getenv("FAKE_SETTINGS"); f != "" {
		copyFile(f, filepath.Join(root, "settings.json"))
	}
	if os.Getenv("FAKE_LEAK") != "" {
		write(filepath.Join(root, "skills", "gentle-skill", "leak.md"), []byte(filepath.Join(home, "x")+"\n"))
	}
	if rel := os.Getenv("FAKE_LEAKFILE"); rel != "" {
		leaked := filepath.Join(home, "x")
		if from := os.Getenv("FAKE_RAWHOME_FROM"); from != "" {
			leaked = strings.Replace(leaked, from, os.Getenv("FAKE_RAWHOME_TO"), 1)
		}
		write(filepath.Join(root, filepath.FromSlash(rel)), []byte("path="+leaked+"\n"))
	}
	for _, rel := range strings.Split(os.Getenv("FAKE_PATHFILES"), ",") {
		if rel != "" {
			write(filepath.Join(root, filepath.FromSlash(rel)), []byte("path="+filepath.Join(root, filepath.FromSlash(rel))+"\n"))
		}
	}
	write(filepath.Join(home, ".config", "gga", "config"), []byte("cfg\n"))
	if rel := os.Getenv("FAKE_UNEXPECTED"); rel != "" {
		write(filepath.Join(home, filepath.FromSlash(rel)), []byte("x\n"))
	}
	if spec := os.Getenv("FAKE_OUTSIDE"); spec != "" {
		rel, src, _ := strings.Cut(spec, "=")
		copyFile(src, filepath.Join(home, filepath.FromSlash(rel)))
	}
	if n := os.Getenv("FAKE_NEWTOP"); n != "" {
		write(filepath.Join(root, n), []byte("x\n"))
	}
	if n := os.Getenv("FAKE_NEWTOP2"); n != "" {
		write(filepath.Join(root, n), []byte("x\n"))
	}
	if spec := os.Getenv("FAKE_MODULE"); spec != "" {
		rel, src, _ := strings.Cut(spec, "=")
		copyFile(src, filepath.Join(root, filepath.FromSlash(rel)))
	}
	// As gentle-ai does, the paths are those below HOME: the link to the profile
	// root for the agent's folder, plain HOME for the rest.
	for _, rel := range strings.Split(os.Getenv("FAKE_TEMPPATHS"), ",") {
		if rel == "" {
			continue
		}
		linked := filepath.Join(home, filepath.FromSlash(drv.ConfigRootRel()))
		p := filepath.Join(root, filepath.FromSlash(rel))
		lines := "link=" + linked + "/x.md\nhome=" + home + "/other\njson=" + linked + ".json\n"
		// Appended after the text the file had, so the instruction file keeps what
		// FAKE_INSTR put there and a second run writes the same bytes.
		old, _ := os.ReadFile(p)
		base, _, _ := strings.Cut(string(old), "link=")
		write(p, []byte(base+lines))
	}
	if rel := os.Getenv("FAKE_UNREADABLE"); rel != "" {
		p := filepath.Join(root, filepath.FromSlash(rel))
		write(p, []byte("x\n"))
		_ = os.Chmod(p, 0)
	}
	if n := os.Getenv("FAKE_SIBLING"); n != "" {
		write(filepath.Join(filepath.Dir(root), n), []byte("x\n"))
	}
	if list := os.Getenv("FAKE_LIST"); list != "" {
		// gentle-ai names what it changed by the paths below HOME.
		rels := strings.Split(list, ",")
		header := os.Getenv("FAKE_LIST_HEADER")
		if header == "" {
			header = fmt.Sprintf("Sync actions executed: %d files changed", len(rels))
		}
		fmt.Println(header)
		for _, rel := range rels {
			fmt.Printf("  - %s\n", filepath.Join(home, filepath.FromSlash(drv.ConfigRootRel()), filepath.FromSlash(rel)))
		}
	}
	return 0
}
