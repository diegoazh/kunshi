package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/fsutil"
)

// What recovery does, for every state the files can be in when it finds a
// journal. Two state files stand for the files written before the config, which
// is written last.
func TestRecoveryStates(t *testing.T) {
	type state struct{ journal, config, files string }
	var states []state
	for _, j := range []string{"none", "apply", "undo", "restore"} {
		for _, c := range []string{"old", "new", "old+comment", "new+comment", "old-profile", "new-profile"} {
			for _, f := range []string{"old", "mixed", "new", "edited"} {
				states = append(states, state{j, c, f})
			}
		}
	}
	for _, s := range states {
		x := newT(t)
		cfg := x.writeConfig()
		oldCfg := rd(t, cfg)
		newData, _, err := config.Prepare(cfg, x.home, []config.Decision{{Profile: "personal", Alias: "claude_md",
			Acceptance: config.Acceptance{KeepBlocks: []string{"gentle-ai:new"}}}})
		if err != nil {
			t.Fatal(err)
		}
		// "profile remove work" after the fact: the other profile is gone.
		without := func(text string) string { return text[:strings.Index(text, "  - name: work")] }
		now := map[string]string{"old": oldCfg, "new": string(newData), "old+comment": oldCfg + "# mine\n",
			"new+comment": string(newData) + "# mine\n", "old-profile": without(oldCfg), "new-profile": without(string(newData))}[s.config]

		first, second := rememberedPath(x.env, "personal"), declinedPath(x.env, "personal")
		before, after, newCfg, oldBytes := []byte("before"), []byte("after"), newData, []byte(oldCfg)
		put := map[string][2]string{"old": {"before", "before"}, "mixed": {"after", "before"}, "new": {"after", "after"}, "edited": {"mine", "before"}}[s.files]
		wr(t, first, put[0])
		wr(t, second, put[1])
		wr(t, cfg, now)
		if s.journal != "none" {
			j := &journal{Config: cfg, Files: []fileChange{
				{Path: first, Before: &before, After: &after, Mode: 0o600},
				{Path: second, Before: &before, After: &after, Mode: 0o600},
				{Path: cfg, Before: &oldBytes, After: &newCfg, Mode: 0o600},
			}}
			if s.journal == "undo" {
				j.undo()
			}
			if s.journal == "restore" {
				j.Backups = []journalBackup{{"personal", "X"}}
			}
			x.store(t, *j)
		}
		restoring := ""
		if s.journal == "restore" {
			restoring = "personal"
		}
		FinishReview(x.env, restoring, "X")

		recorded := s.config == "new" || s.config == "new+comment" || s.config == "new-profile"
		takeBack := s.journal == "undo" || s.journal == "restore" ||
			s.journal == "apply" && !recorded && (s.files == "edited" || s.config != "old")
		wantFiles, wantCfg := put, now
		switch {
		case s.journal == "none":
		case takeBack:
			for i := range wantFiles {
				if wantFiles[i] == "after" {
					wantFiles[i] = "before"
				}
			}
			if now == string(newData) {
				wantCfg = oldCfg
			}
		default:
			for i := range wantFiles {
				if wantFiles[i] == "before" {
					wantFiles[i] = "after"
				}
			}
			if now == oldCfg {
				wantCfg = string(newData)
			}
		}
		got := [2]string{rd(t, first), rd(t, second)}
		if got != wantFiles || rd(t, cfg) != wantCfg || ReviewInterrupted(x.env) {
			t.Errorf("%+v: files %v want %v, config as wanted=%v, journal left=%v", s, got, wantFiles, rd(t, cfg) == wantCfg, ReviewInterrupted(x.env))
		}
		if again := FinishReview(x.env, "", ""); again != nil {
			t.Errorf("%+v: again %v", s, again)
		}
	}
}

// Restoring takes the answers back, and a restore that is killed while doing it
// must not let the next run save them again.
func TestTakingAnswersBackForARestoreSurvivesAKill(t *testing.T) {
	plain, plainCfg := everything(t)
	before := plain.asked(t, plainCfg)
	for n := 1; ; n++ {
		x, cfg := interrupted(t)
		id := x.journal(t).Backups[0].ID
		if !cutAtWrite(n, func() { FinishReview(x.env, "personal", id) }) {
			break
		}
		if !ReviewInterrupted(x.env) {
			continue
		}
		FinishReview(x.env, "", "")
		// Killed before anything was recorded or written, the review is simply
		// still unfinished.
		if got := x.asked(t, cfg); n > 1 && !slices.Equal(got, before) {
			t.Errorf("write %d: %v want %v", n, got, before)
		}
	}
}

// A kill while a failed apply takes its writes back leaves the generated file
// and the last-sync record changed; recovery puts them right.
func TestRecoveryFinishesARollback(t *testing.T) {
	plain, plainCfg := everything(t)
	before := plain.asked(t, plainCfg)
	x, cfg := everything(t)
	generated := rd(t, x.nrTarget)
	record := rd(t, lastSyncPath(x.env, "personal"))
	answers := all(x.pending("personal"), agents.ChoiceYes)
	fsutil.BeforeWrite = func(path string) {
		if path == lastSyncPath(x.env, "personal") {
			panic(killed{})
		}
	}
	func() {
		defer func() { recover(); fsutil.BeforeWrite = nil }()
		_, _ = Apply(x.env, cfg, []string{"personal"}, answers)
	}()
	if rd(t, x.nrTarget) == generated {
		t.Fatal("setup: the generated file did not change")
	}
	j := x.journal(t)
	j.undo()
	x.store(t, j)
	// The record had already lost the answered notices.
	wr(t, lastSyncPath(x.env, "personal"), "{}")
	FinishReview(x.env, "", "")
	if rd(t, x.nrTarget) != generated {
		t.Error("the generated file keeps the new content")
	}
	if rd(t, lastSyncPath(x.env, "personal")) != record {
		t.Error("the record was not put back")
	}
	if got := x.asked(t, cfg); !slices.Equal(got, before) {
		t.Errorf("%v want %v", got, before)
	}
}

// A journal that cannot be used is dealt with once, and nothing is deleted.
func TestAnUnusableJournalIsResolvedOnce(t *testing.T) {
	for name, prepare := range map[string]func(x *tt, path string){
		"truncated": func(x *tt, p string) { wr(x.t, p, `{"config":`) },
		"empty":     func(x *tt, p string) { wr(x.t, p, "") },
		"object":    func(x *tt, p string) { wr(x.t, p, "{}") },
		"null":      func(x *tt, p string) { wr(x.t, p, "null") },
		"directory": func(x *tt, p string) { wr(x.t, p+"/inside", "x") },
		"empty dir": func(x *tt, p string) { _ = os.MkdirAll(p, 0o700) },
		"link": func(x *tt, p string) {
			if runtime.GOOS == "windows" {
				wr(x.t, p, "{}")
				return
			}
			wr(x.t, x.dir+"/elsewhere", `{"config":"x"}`)
			_ = os.MkdirAll(filepath.Dir(p), 0o700)
			if err := os.Symlink(x.dir+"/elsewhere", p); err != nil {
				x.t.Fatal(err)
			}
		},
		"settings gone": func(x *tt, p string) {
			x.store(x.t, journal{Config: x.dir + "/gone.yaml"})
		},
	} {
		x := newT(t)
		path := journalPath(x.env)
		prepare(x, path)
		notes := FinishReview(x.env, "", "")
		if len(notes) != 1 {
			t.Errorf("%s: %q", name, notes)
		}
		if again := FinishReview(x.env, "", ""); again != nil || ReviewInterrupted(x.env) {
			t.Errorf("%s: again %q", name, again)
		}
		if kept, _ := filepath.Glob(path + ".*"); len(kept) != 1 {
			t.Errorf("%s: what was there is gone", name)
		}
	}
}
