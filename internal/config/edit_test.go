package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/testutil"
)

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAddProfilesAppendsKeepingCommentsOrderAndMode(t *testing.T) {
	p := write(t, acceptCfg)
	_, err := AddProfiles(p, h, []NewProfile{
		{Name: "extra", Root: filepath.Join(h, ".alpha-extra")},
		{Name: "bee", Agent: "beta", Root: filepath.Join(h, ".beta"), Default: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw := read(t, p)
	for _, want := range []string{"# top comment", "# kept", "name: extra\n    agent: alpha\n    root: ~/.alpha-extra\n", "name: bee\n    agent: beta\n", "default: true"} {
		if !strings.Contains(raw, want) {
			t.Errorf("%q missing:\n%s", want, raw)
		}
	}
	if strings.Index(raw, "name: personal") > strings.Index(raw, "name: extra") || strings.Index(raw, "name: extra") > strings.Index(raw, "name: bee") {
		t.Errorf("order not kept:\n%s", raw)
	}
	c, err := Load(p, h)
	if err != nil || len(c.Profiles) != 5 || c.Profiles[3].Root != filepath.Join(h, ".alpha-extra") || !c.Profiles[4].Default {
		t.Fatalf("err=%v profiles=%+v", err, c)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != testutil.Perm(0o640) {
		t.Errorf("mode=%v", st.Mode())
	}
}

func TestAddProfilesDefaultsTheAgentAndExpandsTilde(t *testing.T) {
	p := write(t, testutil.YAML("gentle_ai: /bin/ga\nprofiles: []\n"))
	if _, err := AddProfiles(p, h, []NewProfile{{Name: "a", Root: "~/x/"}}); err != nil {
		t.Fatal(err)
	}
	c, err := Load(p, h)
	if err != nil || c.Profiles[0].Agent != "alpha" || c.Profiles[0].Root != filepath.Join(h, "x") {
		t.Fatalf("err=%v c=%+v", err, c)
	}
	if !strings.Contains(read(t, p), "root: ~/x\n") || strings.Contains(read(t, p), "[]") {
		t.Errorf("block style and ~ form expected:\n%s", read(t, p))
	}
}

func TestAddProfilesWorksOnEveryShapeOfAnEmptyProfilesKey(t *testing.T) {
	for name, y := range map[string]string{
		"flow list": testutil.YAML("gentle_ai: /bin/ga\nprofiles: []\n"),
		"null":      testutil.YAML("gentle_ai: /bin/ga\nprofiles:\n"),
		"absent":    testutil.YAML("gentle_ai: /bin/ga\n"),
	} {
		p := write(t, y)
		if _, err := AddProfiles(p, h, []NewProfile{{Name: "a", Root: testutil.Abs("/r")}}); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if c, err := Load(p, h); err != nil || len(c.Profiles) != 1 {
			t.Errorf("%s: err=%v", name, err)
		}
	}
}

func TestAddProfilesRefusesAndLeavesTheFileUntouched(t *testing.T) {
	sub := func(old, new string) string { return strings.Replace(acceptCfg, old, new, 1) }
	cfg := sub("default: true", "") // no default yet
	std := filepath.Join(h, ".alpha")
	cases := map[string]struct {
		np   NewProfile
		want string
	}{
		"bad name":          {NewProfile{Name: "bad name", Root: testutil.Abs("/n")}, "invalid profile name"},
		"empty name":        {NewProfile{Name: "", Root: testutil.Abs("/n")}, "profile name is required"},
		"duplicate name":    {NewProfile{Name: "plain", Root: testutil.Abs("/n")}, "duplicate profile name"},
		"relative root":     {NewProfile{Name: "n", Root: "rel/dir"}, "must be absolute"},
		"empty root":        {NewProfile{Name: "n"}, "root is required"},
		"unknown agent":     {NewProfile{Name: "n", Agent: "gamma", Root: testutil.Abs("/n")}, `unknown agent "gamma" (known: alpha, beta)`},
		"root of another":   {NewProfile{Name: "n", Root: testutil.Abs("/w")}, "root " + testutil.Abs("/w") + ` is already used by profile "aliased"`},
		"same root cleaned": {NewProfile{Name: "n", Root: testutil.Abs("/w/./")}, "already used by profile"},
		"default off root":  {NewProfile{Name: "n", Root: testutil.Abs("/n"), Default: true}, "default alpha profile root must be " + std},
	}
	for name, tc := range cases {
		p := write(t, cfg)
		_, err := AddProfiles(p, h, []NewProfile{tc.np})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err=%v want %q", name, err, tc.want)
		}
		if read(t, p) != cfg {
			t.Errorf("%s: the file changed", name)
		}
	}
	p := write(t, acceptCfg) // personal is already the alpha default
	if _, err := AddProfiles(p, h, []NewProfile{{Name: "n", Root: std, Default: true}}); err == nil || !strings.Contains(err.Error(), "more than one default profile for agent alpha") {
		t.Errorf("second default: %v", err)
	}
	if _, err := AddProfiles(p, h, []NewProfile{{Name: "n", Root: testutil.Abs("/n1")}, {Name: "n", Root: testutil.Abs("/n2")}}); err == nil || !strings.Contains(err.Error(), "duplicate profile name") || read(t, p) != acceptCfg {
		t.Errorf("a batch is checked as a whole and applied all or nothing: %v", err)
	}
	if _, err := AddProfiles(p, h, []NewProfile{{Name: "n1", Root: testutil.Abs("/n")}, {Name: "n2", Root: testutil.Abs("/n/")}}); err == nil || !strings.Contains(err.Error(), "already used by profile") {
		t.Errorf("batch roots: %v", err)
	}
	if _, err := AddProfiles(p, h, nil); err != nil || read(t, p) != acceptCfg {
		t.Errorf("nothing to add: %v", err)
	}
}

func TestAddProfilesAcceptsTheStandardRootAsDefault(t *testing.T) {
	p := write(t, testutil.YAML("gentle_ai: /bin/ga\n"))
	std := filepath.Join(h, ".alpha")
	if _, err := AddProfiles(p, h, []NewProfile{{Name: "main", Root: "~/.alpha", Default: true}}); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(p, h); err != nil || !c.Profiles[0].Default || c.Profiles[0].Root != std {
		t.Errorf("err=%v", err)
	}
}

func TestAddProfilesReportsAMissingOrBrokenConfig(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none.yaml")
	if _, err := AddProfiles(missing, h, []NewProfile{{Name: "a", Root: testutil.Abs("/r")}}); !os.IsNotExist(err) {
		t.Errorf("a missing config is reported as such: %v", err)
	}
	if _, err := AddProfiles(write(t, "profiles: []\n"), h, []NewProfile{{Name: "a", Root: testutil.Abs("/r")}}); err == nil || !strings.Contains(err.Error(), "gentle_ai is required") {
		t.Errorf("an invalid config is not edited: %v", err)
	}
}

func TestRemoveProfileEditsOnlyConfig(t *testing.T) {
	p := write(t, acceptCfg)
	if err := RemoveProfile(p, h, "aliased"); err != nil {
		t.Fatal(err)
	}
	raw := read(t, p)
	if strings.Contains(raw, "aliased") || !strings.Contains(raw, "# top comment") || !strings.Contains(raw, "# kept") {
		t.Errorf("only the profile goes:\n%s", raw)
	}
	c, err := Load(p, h)
	if err != nil || len(c.Profiles) != 2 {
		t.Fatalf("err=%v", err)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != testutil.Perm(0o640) {
		t.Errorf("mode=%v", st.Mode())
	}
}

func TestRemoveProfileAllowsTheLastOneAndRejectsUnknown(t *testing.T) {
	p := write(t, testutil.YAML("gentle_ai: /bin/ga\nprofiles:\n  - name: only\n    root: /r\n"))
	if err := RemoveProfile(p, h, "ghost"); err == nil || !strings.Contains(err.Error(), `unknown profile "ghost"`) {
		t.Errorf("err=%v", err)
	}
	if err := RemoveProfile(p, h, "only"); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(p, h); err != nil || len(c.Profiles) != 0 {
		t.Errorf("err=%v", err)
	}
	if _, err := AddProfiles(p, h, []NewProfile{{Name: "again", Root: testutil.Abs("/r")}}); err != nil {
		t.Errorf("a config emptied by remove can be added to: %v", err)
	}
	if err := RemoveProfile(filepath.Join(t.TempDir(), "none"), h, "x"); !os.IsNotExist(err) {
		t.Errorf("err=%v", err)
	}
	noList := write(t, testutil.YAML("gentle_ai: /bin/ga\n"))
	if err := RemoveProfile(noList, h, "x"); err == nil || !strings.Contains(err.Error(), "unknown profile") {
		t.Errorf("err=%v", err)
	}
}

func TestCreateWritesAPrivateConfigWithProfiles(t *testing.T) {
	base := t.TempDir()
	p := filepath.Join(base, "new", "kunshi", "config.yaml")
	ga := testutil.Abs("/opt/gentle ai/bin/gentle-ai")
	_, err := Create(p, h, ga, []NewProfile{{Name: "main", Agent: "alpha", Root: filepath.Join(h, ".alpha"), Default: true}})
	if err != nil {
		t.Fatal(err)
	}
	raw := read(t, p)
	if !strings.HasPrefix(raw, "# ") || !strings.Contains(raw, "https://diegoazh.github.io/kunshi/configuration") {
		t.Errorf("header comment missing:\n%s", raw)
	}
	c, err := Load(p, h)
	if err != nil || c.GentleAI != ga || len(c.Profiles) != 1 || !c.Profiles[0].Default {
		t.Fatalf("err=%v c=%+v", err, c)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != testutil.Perm(0o600) {
		t.Errorf("file mode=%v", st.Mode())
	}
	if runtime.GOOS == "windows" {
		// Privacy is an access list there, not mode bits.
		if got := fsutil.ReadableByOthers(filepath.Dir(p)); got != "" {
			t.Errorf("the config directory is readable by others: %s", got)
		}
	} else if st, _ := os.Stat(filepath.Dir(p)); st.Mode().Perm() != 0o700 {
		t.Errorf("dir mode=%v", st.Mode())
	}
}

func TestCreateAllowsZeroProfiles(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	if _, err := Create(p, h, testutil.Abs("/bin/ga"), nil); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(p, h); err != nil || len(c.Profiles) != 0 {
		t.Errorf("err=%v", err)
	}
}

func TestCreateNeverOverwritesAndSuggestsDiscover(t *testing.T) {
	p := write(t, acceptCfg)
	_, err := Create(p, h, testutil.Abs("/bin/ga"), nil)
	if err == nil || !strings.Contains(err.Error(), "already exists") || !strings.Contains(err.Error(), "kunshi profile discover") {
		t.Errorf("err=%v", err)
	}
	if read(t, p) != acceptCfg {
		t.Error("the existing config was changed")
	}
}

func TestCreateValidatesBeforeTouchingTheDisk(t *testing.T) {
	base := t.TempDir()
	p := filepath.Join(base, "sub", "config.yaml")
	if _, err := Create(p, h, "gentle-ai", nil); err == nil || !strings.Contains(err.Error(), "gentle_ai must be absolute") {
		t.Errorf("err=%v", err)
	}
	if _, err := Create(p, h, testutil.Abs("/bin/ga"), []NewProfile{{Name: "a", Root: "rel"}}); err == nil || !strings.Contains(err.Error(), "must be absolute") {
		t.Errorf("err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(base, "sub")); !os.IsNotExist(err) {
		t.Errorf("nothing may be created when the config is invalid: %v", err)
	}
	if _, err := Create(p, h, testutil.Abs("/bin/ga"), []NewProfile{{Name: "a", Root: testutil.Abs("/r")}, {Name: "a", Root: testutil.Abs("/r2")}}); err == nil {
		t.Error("duplicate names are refused")
	}
}

func TestCreateFailsWhenTheDirectoryCannotBeMade(t *testing.T) {
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(filepath.Join(base, "file", "config.yaml"), h, testutil.Abs("/bin/ga"), nil); err == nil {
		t.Error("expected an error")
	}
}

func TestHomeForm(t *testing.T) {
	for in, want := range map[string]string{
		filepath.Join(h, ".claude"):  "~/.claude",
		filepath.Join(h, "a", "b"):   "~/a/b",
		h:                            "~",
		testutil.Abs("/elsewhere/x"): testutil.Abs("/elsewhere/x"),
		h + "-other":                 h + "-other",
	} {
		if got := HomeForm(in, h); got != want {
			t.Errorf("HomeForm(%q)=%q want %q", in, got, want)
		}
	}
}

func TestExpandHome(t *testing.T) {
	if got := ExpandHome("~/a", h); got != filepath.Join(h, "a") {
		t.Errorf("got %q", got)
	}
	if got := ExpandHome("rel", h); got != "rel" {
		t.Errorf("got %q", got)
	}
}

func TestEncodeReportsAnInvalidDocument(t *testing.T) {
	if _, err := encode(&yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.AliasNode}}}); err == nil {
		t.Error("an alias without a target cannot be encoded")
	}
}

func TestCreateReportsAFileItCannotCreate(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory this user cannot write to")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if _, err := Create(filepath.Join(dir, "config.yaml"), h, testutil.Abs("/bin/ga"), nil); err == nil {
		t.Error("expected an error")
	}
}

func TestAddProfilesRejectsALinkedRootWithSyncsMessage(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	testutil.DirLink(t, filepath.Join(dir, "real"), link)
	p := write(t, acceptCfg)
	_, err := AddProfiles(p, h, []NewProfile{{Name: "n", Root: link}})
	kind := "symlink"
	if runtime.GOOS == "windows" {
		kind = "" // a junction or symlink: only the shared wording is checked below
	}
	if err == nil || !strings.Contains(err.Error(), "profile root "+link+" is a "+kind) || !strings.Contains(err.Error(), "; configure the real directory") {
		t.Errorf("err=%v", err)
	}
	if read(t, p) != acceptCfg {
		t.Error("the file changed")
	}
	if _, err := Create(filepath.Join(t.TempDir(), "c.yaml"), h, testutil.Abs("/bin/ga"), []NewProfile{{Name: "n", Root: link}}); err == nil {
		t.Error("a new config refuses the linked root too")
	}
}

// The callers' slices are theirs: AddProfiles and Create return the resolved
// profiles instead of rewriting the input.
func TestAddProfilesAndCreateReturnTheResolvedProfilesAndLeaveTheInputAlone(t *testing.T) {
	in := func() []NewProfile { return []NewProfile{{Name: "a", Root: "~/x/"}} }
	want := filepath.Join(h, "x")

	p := write(t, testutil.YAML("gentle_ai: /bin/ga\nprofiles: []\n"))
	nps := in()
	got, err := AddProfiles(p, h, nps)
	if err != nil {
		t.Fatal(err)
	}
	if nps[0] != in()[0] {
		t.Errorf("AddProfiles changed the caller's slice: %+v", nps[0])
	}
	if len(got) != 1 || got[0].Agent != "alpha" || got[0].Root != want {
		t.Errorf("AddProfiles returned %+v, want agent alpha and root %s", got, want)
	}

	nps = in()
	got, err = Create(filepath.Join(t.TempDir(), "c.yaml"), h, testutil.Abs("/bin/ga"), nps)
	if err != nil {
		t.Fatal(err)
	}
	if nps[0] != in()[0] {
		t.Errorf("Create changed the caller's slice: %+v", nps[0])
	}
	if len(got) != 1 || got[0].Agent != "alpha" || got[0].Root != want {
		t.Errorf("Create returned %+v, want agent alpha and root %s", got, want)
	}
	if got, err := AddProfiles(p, h, nil); err != nil || len(got) != 0 {
		t.Errorf("no profiles: got %v err %v", got, err)
	}
}

func TestCreateLeavesOnlyTheConfigAndExactlyOneConcurrentCreateWins(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "k")
	p := filepath.Join(dir, "config.yaml")
	const n = 6
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			_, err := Create(p, h, testutil.Abs("/bin/ga"), nil)
			errs <- err
		}()
	}
	won := 0
	for i := 0; i < n; i++ {
		if err := <-errs; err == nil {
			won++
		}
	}
	if won != 1 {
		t.Errorf("%d creates succeeded, want exactly 1", won)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("directory holds %v, want only config.yaml", entries)
	}
	if _, err := Load(p, h); err != nil {
		t.Errorf("the config does not load: %v", err)
	}
}
