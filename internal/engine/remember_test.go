package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
)

func TestNotRememberableByName(t *testing.T) {
	agentRuntime := []string{"statsig", "node_modules"}
	for name, want := range map[string]string{
		"themes": "", "gentle-ai": "", "keybindings.json": "", "remote-settings.json": "", "monkey": "",
		"": "not a name", ".": "not a name", "..": "not a name", "a/b": "not a name",
		"StatSig": "agent keeps", "node_modules": "agent keeps",
		"state_9.sqlite": "database", "state_9.sqlite-wal": "database", "state_9.sqlite-shm": "database",
		"a.db-journal": "database", "x.WAL": "database", "a.sqlite3": "database",
		".env": "credentials", ".env.local": "credentials", "prod.env": "credentials", "credentials.json": "credentials",
		"api_token": "credentials",
		".netrc":    "credentials", ".npmrc": "credentials", "release.jks": "credentials", "store.p12": "credentials", "store.pfx": "credentials",
		"id_dsa": "credentials", "id_custom": "credentials", "id_ecdsa_sk": "credentials", "id_mapping.json": "", "my-secrets": "credentials", "auth.json": "credentials", "server.pem": "credentials", "id_ed25519": "credentials",
		".git": "git repository",
	} {
		got := notRememberable(name, agentRuntime)
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("notRememberable(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestNotRememberableByAnythingInside(t *testing.T) {
	files, size := maxRememberedFiles, maxRememberedBytes
	maxRememberedFiles, maxRememberedBytes = 2, 40
	t.Cleanup(func() { maxRememberedFiles, maxRememberedBytes = files, size })
	d := t.TempDir()
	wr(t, d+"/ok/a", "1")
	wr(t, d+"/file", "1")
	wr(t, d+"/repo/.git/HEAD", "x")
	wr(t, d+"/channels/discord/.env", "x")
	wr(t, d+"/state/credentials.json", "x")
	wr(t, d+"/data/state_9.sqlite-wal", "x")
	wr(t, d+"/renamed/store", "SQLite format 3\x00rest")
	wr(t, d+"/many/a", "")
	wr(t, d+"/many/b", "")
	wr(t, d+"/many/c", "")
	wr(t, d+"/large", strings.Repeat("x", 41))
	cases := map[string]string{"ok": "", "file": "", "repo": "repo/.git", "channels": "channels/discord/.env", "state": "credentials.json",
		"data": "database", "renamed": "database", "many": "larger than", "large": "larger than", "missing": "could not be inspected"}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(d+"/ok", d+"/link"); err != nil {
			t.Fatal(err)
		}
		cases["link"] = "link"
		wr(t, d+"/linkinside/a", "1")
		if err := os.Symlink(d+"/file", d+"/linkinside/to"); err != nil {
			t.Fatal(err)
		}
		cases["linkinside"] = "link"
		if os.Getuid() != 0 {
			wr(t, d+"/lockeddir/in/a", "1")
			wr(t, d+"/lockedfile/a", "1")
			for _, p := range []string{d + "/lockeddir/in", d + "/lockedfile/a"} {
				if err := os.Chmod(p, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
			}
			cases["lockeddir"], cases["lockedfile"] = "could not be read", "could not be read"
		}
	}
	for name, want := range cases {
		got := notRememberableContent(filepath.Join(d, name))
		if (want == "") != (got == "") || !strings.Contains(filepath.ToSlash(got), want) {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

// The record is data on disk, and an entry changes: both are checked each time.
func TestRememberedTargetsCheckEveryNameAndItsContentEveryTime(t *testing.T) {
	env := Env{StateDir: t.TempDir()}
	root := t.TempDir()
	wr(t, rememberedPath(env, "work"), `["themes","..","../x","projects",".git","gone","data"]`)
	wr(t, root+"/themes/a", "1")
	wr(t, root+"/data/a", "1")
	targets := func() (in []string, out []string) {
		got, left := rememberedTargets(env, "work", root, []string{"projects"})
		for _, g := range got {
			if !g.Dir || !g.Keep {
				t.Errorf("target=%+v", g)
			}
			in = append(in, filepath.Base(g.Path))
		}
		for _, l := range left {
			out = append(out, l.name)
		}
		return in, out
	}
	if in, out := targets(); !slices.Equal(in, []string{"themes", "data"}) || !slices.Equal(out, []string{"projects", ".git"}) {
		t.Errorf("in=%v out=%v", in, out)
	}
	wr(t, root+"/data/a.db", "1")
	if in, out := targets(); !slices.Equal(in, []string{"themes"}) || !slices.Contains(out, "data") {
		t.Errorf("an entry that stops qualifying is left out: in=%v out=%v", in, out)
	}
	if got := rememberedNames(env, "work"); !slices.Equal(got, []string{"themes", "projects", ".git", "gone", "data"}) {
		t.Errorf("a restore may still write any recorded entry: %v", got)
	}
	wr(t, rememberedPath(env, "work"), `not json`)
	if got := rememberedNames(env, "work"); len(got) != 0 {
		t.Errorf("a broken record holds nothing: %v", got)
	}
}

func TestRememberTakesOnlyListedEntries(t *testing.T) {
	x := newT(t)
	s := &syncer{env: x.env, cfg: x.cfg}
	pa := paths{p: x.cfg.Profiles[1], root: t.TempDir()}
	wr(t, pa.root+"/themes/a", "1")
	wr(t, pa.root+"/other/a", "1")
	wr(t, pa.root+"/repo/.git/HEAD", "1")
	notices := s.remember(pa, []string{"other", "repo"}, map[string]bool{"repo": true})
	if len(notices) != 2 || notices[0].Kind != agents.NoticeNotBackedUp || !strings.Contains(notices[0].Text, "did not list") || !strings.Contains(notices[1].Text, "git repository") {
		t.Fatalf("notices=%v", notices)
	}
	if exists(rememberedPath(x.env, pa.p.Name)) {
		t.Error("nothing to remember writes no record")
	}
	for range 2 {
		s.remember(pa, []string{"themes"}, map[string]bool{"themes": true})
	}
	if got := rememberedNames(x.env, pa.p.Name); !slices.Equal(got, []string{"themes"}) {
		t.Errorf("recorded once: %v", got)
	}
}

func TestRememberThatCannotBeWrittenIsAWarning(t *testing.T) {
	x := newT(t)
	wr(t, x.state+"/remembered", "a file where the directory should be")
	s := &syncer{env: x.env, cfg: x.cfg}
	pa := paths{p: x.cfg.Profiles[1], root: t.TempDir()}
	wr(t, pa.root+"/themes/a", "1")
	notices := s.remember(pa, []string{"themes"}, map[string]bool{"themes": true})
	if len(notices) != 2 || notices[1].Kind != agents.NoticeWarning {
		t.Errorf("notices=%v", notices)
	}
}
