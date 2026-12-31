package config

import (
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/testutil"
)

func renameCfg() string {
	return testutil.YAML(`# top comment
gentle_ai: /bin/ga
profiles:
  # about work
  - name: work # inline
    root: /w
    default: true
    backups:
      keep: 3
  - name: other
    root: /o
`)
}

func TestRenameProfileChangesOnlyTheName(t *testing.T) {
	p := write(t, renameCfg())
	before := read(t, p)
	if err := CheckRename(p, h, "work", "job"); err != nil {
		t.Fatal(err)
	}
	if read(t, p) != before {
		t.Fatal("CheckRename wrote the config")
	}
	if err := RenameProfile(p, h, "work", "job"); err != nil {
		t.Fatal(err)
	}
	if got, want := read(t, p), strings.Replace(before, "name: work", "name: job", 1); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// A name that YAML would read as another type stays a string.
func TestRenameProfileKeepsTheNameAString(t *testing.T) {
	for _, name := range []string{"true", "null", "123"} {
		p := write(t, renameCfg())
		if err := RenameProfile(p, h, "work", name); err != nil {
			t.Fatal(err)
		}
		if c, err := Load(p, h); err != nil || c.Profiles[0].Name != name {
			t.Errorf("%s: err=%v\n%s", name, err, read(t, p))
		}
		if err := RenameProfile(p, h, name, "work"); err != nil {
			t.Errorf("%s back: %v", name, err)
		}
	}
}

func TestRenameProfileRefusals(t *testing.T) {
	for _, c := range []struct{ from, to, want string }{
		{"nope", "job", `unknown profile "nope"`},
		{"work", "bad name", "invalid profile name"},
		{"work", "", "invalid profile name"},
		{"work", "work", "same"},
		{"work", "other", `"other" already exists`},
		{"work", "Other", `"other" already exists`},
	} {
		p := write(t, renameCfg())
		before := read(t, p)
		for _, f := range []func(string, string, string, string) error{CheckRename, RenameProfile} {
			if err := f(p, h, c.from, c.to); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s->%s: err=%v, want %q", c.from, c.to, err, c.want)
			}
		}
		if read(t, p) != before {
			t.Errorf("%s->%s changed the config", c.from, c.to)
		}
	}
}

func TestRenameProfileRefusesAConfigWithoutAList(t *testing.T) {
	p := write(t, testutil.YAML("gentle_ai: /bin/ga\n"))
	if err := RenameProfile(p, h, "work", "job"); err == nil || !strings.Contains(err.Error(), "unknown profile") {
		t.Errorf("err=%v", err)
	}
	if err := CheckRename(p+".missing", h, "work", "job"); err == nil {
		t.Error("a missing file must be an error")
	}
}

func TestRenameProfileRefusesAConfigWithANamelessProfile(t *testing.T) {
	p := write(t, renameCfg()+testutil.YAML("  - root: /n\n"))
	before := read(t, p)
	if err := RenameProfile(p, h, "work", "job"); err == nil || !strings.Contains(err.Error(), "profile name is required") {
		t.Errorf("err=%v", err)
	}
	if read(t, p) != before {
		t.Error("changed")
	}
}
