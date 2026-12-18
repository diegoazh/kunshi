package engine

import (
	"errors"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/config"
)

const noProfilesMsg = "no profiles configured; add one with `kunshi profile discover` or `kunshi profile add NAME --root PATH`"

func emptyCfg(t *testing.T, x *tt) *config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte("gentle_ai: "+x.cfg.GentleAI+"\nprofiles: []\n"), x.home)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestSyncRefusesAConfigWithoutProfiles(t *testing.T) {
	x := newT(t)
	_, err := Sync(t.Context(), x.env, emptyCfg(t, x), SyncOptions{})
	if err == nil || err.Error() != noProfilesMsg || !errors.Is(err, config.ErrNoProfiles) {
		t.Errorf("err=%v", err)
	}
}

func TestStatusRefusesAConfigWithoutProfiles(t *testing.T) {
	x := newT(t)
	_, err := Status(x.env, emptyCfg(t, x), nil)
	if err == nil || !strings.Contains(err.Error(), noProfilesMsg) {
		t.Errorf("err=%v", err)
	}
}
