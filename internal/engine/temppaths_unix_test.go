//go:build !windows

package engine

import (
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
)

func tempPathsFixture(t *testing.T) (*syncer, *backup.Manifest, paths, *extraHome) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root reads and writes everything")
	}
	x := newT(t)
	pa := paths{p: x.cfg.Profiles[1], root: t.TempDir()}
	m, err := backup.Create(x.state, pa.p.Name, x.env.now(), []backup.Target{{Path: pa.root + "/skills", Dir: true}}, "v")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	return &syncer{env: x.env, cfg: x.cfg}, m, pa, &extraHome{home: home, rawHome: home + "-raw"}
}

func TestFixTempPathsLeavesWhatItMustNotTouch(t *testing.T) {
	s, m, pa, ex := tempPathsFixture(t)
	wr(t, pa.root+"/skills/secret", ex.home)
	if err := os.Symlink(ex.home+"/.claude/x", pa.root+"/skills/into-temp"); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(pa.root+"/skills/pipe", 0o600); err != nil {
		t.Fatal(err)
	}
	wr(t, pa.root+"/extra/locked/a", "x")
	for _, p := range []string{pa.root + "/skills/secret", pa.root + "/extra/locked"} {
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
	}
	_, notices, err := s.fixTempPaths(m, pa, ex, []string{"extra"})
	if err != nil {
		t.Fatal(err)
	}
	r := ProfileResult{Notices: notices}
	for _, want := range []string{"skills/secret could not be read", "into-temp is a link into the temporary HOME", "new top-level entry extra was not checked completely"} {
		if !noticed(r, agents.NoticeTempPath, want) {
			t.Errorf("notices lack %q: %v", want, notices)
		}
	}
}

func TestFixTempPathsFailsWhenAFileCannotBeWritten(t *testing.T) {
	s, m, pa, ex := tempPathsFixture(t)
	wr(t, pa.root+"/skills/ro/a", ex.rawHome+"/x")
	if err := os.Chmod(pa.root+"/skills/ro", 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(pa.root+"/skills/ro", 0o755) })
	_, _, err := s.fixTempPaths(m, pa, ex, nil)
	if err == nil || !strings.Contains(err.Error(), "replace the temporary HOME path") {
		t.Errorf("err=%v", err)
	}
}

// fixAfter backs up what the root holds, lets change alter it, and runs the fix.
func fixAfter(t *testing.T, targets []backup.Target, setup, change func(pa paths, ex *extraHome)) ([]agents.Notice, paths, *extraHome, error) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root reads and writes everything")
	}
	x := newT(t)
	pa := paths{p: x.cfg.Profiles[1], root: t.TempDir()}
	home := t.TempDir()
	ex := &extraHome{home: home, rawHome: home}
	if setup != nil {
		setup(pa, ex)
	}
	for i := range targets {
		targets[i].Path = pa.root + "/" + targets[i].Path
	}
	m, err := backup.Create(x.state, pa.p.Name, x.env.now(), targets, "v")
	if err != nil {
		t.Fatal(err)
	}
	change(pa, ex)
	_, notices, err := (&syncer{env: x.env, cfg: x.cfg}).fixTempPaths(m, pa, ex, nil)
	return notices, pa, ex, err
}

func lock(t *testing.T, p string) {
	t.Helper()
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
}

func TestFixTempPathsFailsWhenTheManagedFilesCannotBeListed(t *testing.T) {
	_, _, _, err := fixAfter(t, []backup.Target{{Path: "skills", Dir: true}}, nil, func(pa paths, _ *extraHome) {
		wr(t, pa.root+"/skills/in/a", "x")
		lock(t, pa.root+"/skills/in")
	})
	if err == nil {
		t.Error("want an error")
	}
}

func TestFixTempPathsPassesOverWhatIsGoneAndNamesWhatItCannotCheck(t *testing.T) {
	notices, _, _, err := fixAfter(t, []backup.Target{{Path: "gone"}, {Path: "kept", Dir: true, Keep: true}},
		func(pa paths, _ *extraHome) {
			wr(t, pa.root+"/gone", "x")
			wr(t, pa.root+"/kept/in/a", "x")
		},
		func(pa paths, _ *extraHome) {
			removeAll(t, pa.root+"/gone")
			lock(t, pa.root+"/kept/in")
		})
	if err != nil || len(notices) != 1 || !strings.Contains(notices[0].Text, "kept/in/a could not be") {
		t.Errorf("notices=%v err=%v", notices, err)
	}
}

func TestFixTempPathsNamesWhatStillNamesTheTemporaryHome(t *testing.T) {
	notices, pa, _, err := fixAfter(t, []backup.Target{{Path: "skills", Dir: true}}, nil, func(pa paths, ex *extraHome) {
		wr(t, pa.root+"/skills/a", ex.home+"-suffix")
		if err := os.Symlink("/elsewhere", pa.root+"/skills/away"); err != nil {
			t.Fatal(err)
		}
	})
	if err != nil || len(notices) != 1 || !strings.Contains(notices[0].Text, pa.root+"/skills/a still names") {
		t.Errorf("notices=%v err=%v", notices, err)
	}
}

func TestFixTempPathsNeverWritesThroughAFolderThatBecameALink(t *testing.T) {
	var mine string
	_, _, ex, err := fixAfter(t, []backup.Target{{Path: "skills", Dir: true}},
		func(pa paths, _ *extraHome) { wr(t, pa.root+"/skills/a", "old") },
		func(pa paths, ex *extraHome) {
			mine = pa.root + "/mine"
			wr(t, mine+"/a", ex.home+"/x")
			removeAll(t, pa.root+"/skills")
			if err := os.Symlink(mine, pa.root+"/skills"); err != nil {
				t.Fatal(err)
			}
		})
	if err != nil || rd(t, mine+"/a") != ex.home+"/x" {
		t.Errorf("err=%v mine=%q", err, rd(t, mine+"/a"))
	}
}

// Linked content is only read: what cannot be read, and a leak for which no
// copy from before the run exists, are both said.
func TestFixTempPathsReportsOnLinkedContent(t *testing.T) {
	for _, partial := range []bool{true, false} {
		shared := t.TempDir()
		notices, _, _, err := fixAfter(t, []backup.Target{{Path: "skills", Dir: true}},
			func(pa paths, _ *extraHome) {
				wr(t, shared+"/a", "x")
				if partial {
					wr(t, shared+"/locked", "x")
					lock(t, shared+"/locked")
				}
				if err := os.Symlink(shared, pa.root+"/skills"); err != nil {
					t.Fatal(err)
				}
			},
			func(_ paths, ex *extraHome) { wr(t, shared+"/a", ex.home+"/x") })
		if err != nil {
			t.Fatal(err)
		}
		all := ""
		for _, n := range notices {
			all += n.Text + "\n"
		}
		if !strings.Contains(all, "names the temporary HOME") || partial != strings.Contains(all, "was not checked completely") {
			t.Errorf("partial=%v: %s", partial, all)
		}
	}
}
