package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	_ "github.com/diegoazh/kunshi/internal/agents/all"
	"github.com/diegoazh/kunshi/internal/config"
	"github.com/diegoazh/kunshi/internal/fakega"
)

func TestMain(m *testing.M) {
	fakega.MaybeRun()
	os.Exit(m.Run())
}

const (
	oldSettings = `{"enabledPlugins":{"engram@engram":true},"hooks":{"x":1},"permissions":{"allow":["a"]}}`
	mcpJSON     = `{"mcpServers":{"context7":{"command":"npx"},"engram":{"command":"engram"}}}`
)

type tt struct {
	t                                *testing.T
	dir, home, state, tmp, fix, bin  string
	record                           string
	env                              Env
	cfg                              *config.Config
	yamlText                         string
	environ                          map[string]string
	personalRoot, workRoot, nrTarget string
}

func wr(t *testing.T, p, c string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
		t.Fatal(err)
	}
}

func rd(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// configYAML is the two-profile Claude Code configuration the sync tests use:
// "personal" is the default profile with every Claude post-rule, "work" an
// extra one. The hashes belong to the fixture orchestrator block in
// testdata/CLAUDE.unfiltered.md.
const configYAML = `
gentle_ai: %[1]s
mcp_plugin_map:
  engram: engram@engram
profiles:
  - name: personal
    root: %[2]s
    default: true
    post_rules:
      claude_md:
        keep_blocks: [acme:core, gentle-ai:engram-protocol, gentle-ai:codegraph-guidance, gentle-ai:remote-authorization]
        drop_blocks: [gentle-ai:persona, gentle-ai:orchestrator, gentle-ai:agent-routing]
        first_block: acme:core
      output_style: Concise
      drop_mcp_duplicated_by_plugins: true
%[4]s
  - name: work
    root: %[3]s
    post_rules:
      claude_md:
        keep_blocks: [acme:core, gentle-ai:engram-protocol, gentle-ai:codegraph-guidance, gentle-ai:remote-authorization]
        drop_blocks: [gentle-ai:persona, gentle-ai:orchestrator, gentle-ai:agent-routing]
        first_block: acme:core
      output_style: Neutral
`

const nativeReviewYAML = `      native_review:
        target: %[1]s
        template: %[2]s
        source_block: gentle-ai:orchestrator
        adapted_sections:
          - {heading: Check Contract, upstream_sha256: 794dd3c5d79adfe54330bde57fb9db115375905cfdc72e3b2da1cb04ff33f052}
          - {heading: Entry rule, upstream_sha256: 1615c2e10419f631cfb9190069c1b6ad8c8e784a31406fa6f062d67511a67494}
          - {heading: Lens selection, upstream_sha256: 2b4426ba9986ff6ac98bd7b0bea2e5ef23caf61d162b972ae44d0c6f24fe2e54}
          - {heading: Atomic lifecycle, upstream_sha256: b51b3b9562aff0e97f77c1534132b2ecb900f2838ac06bbf9cbca8b3b6a7b3af}
        ignored_upstream_sections: [Fixture Orchestrator Guide, Fixture Orchestrator, Identity Notes, Working Style, Routing Rules, Review Flow, Cost Balance, Work Routing Ladder, Safety]
        forbidden_phrases: [inline routing, skip review]`

// yamlFor builds the configuration text; native adds the native_review rule.
func (x *tt) yamlFor(native bool) string {
	nr := ""
	if native {
		nr = fmt.Sprintf(nativeReviewYAML, x.nrTarget, x.dir+"/templates/native-review.md")
	}
	return fmt.Sprintf(configYAML, x.bin, x.personalRoot, x.workRoot, nr)
}

// useConfig parses text as the test configuration.
func (x *tt) useConfig(text string) {
	x.t.Helper()
	cfg, err := config.Parse([]byte(text), x.home)
	if err != nil {
		x.t.Fatal(err)
	}
	x.yamlText, x.cfg = text, cfg
}

func newT(t *testing.T) *tt {
	t.Helper()
	d := t.TempDir()
	x := &tt{t: t, dir: d, home: filepath.Join(d, "home"), state: filepath.Join(d, "state"), tmp: filepath.Join(d, "tmp"), fix: filepath.Join(d, "fix"), record: filepath.Join(d, "record"), environ: map[string]string{}}
	for _, p := range []string{x.home, x.tmp, x.fix} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	x.bin = fakega.Install(t, d+"/bin")
	unfiltered := rd(t, "testdata/CLAUDE.unfiltered.md")
	wr(t, x.fix+"/claude.md", "<!-- acme:core -->\ncore text\n<!-- /acme:core -->\n\n"+unfiltered)
	wr(t, x.fix+"/mcp.json", mcpJSON)
	wr(t, x.home+"/.gentle-ai/state.json", `{"seed":true}`)
	x.personalRoot, x.workRoot = x.home+"/.claude", x.home+"/.claude-alt"
	for _, r := range []string{x.personalRoot, x.workRoot} {
		wr(t, r+"/CLAUDE.md", "old "+filepath.Base(r)+"\n")
		wr(t, r+"/settings.json", oldSettings)
		wr(t, r+"/skills/old/SKILL.md", "old skill\n")
	}
	wr(t, d+"/templates/native-review.md", rd(t, "testdata/native-review.template.md"))
	wr(t, x.personalRoot+"/rules/native-review.md", "old native review\n")
	x.nrTarget = x.personalRoot + "/rules/native-review.md"
	x.useConfig(x.yamlFor(true))

	x.set(fakega.EnvMarker, "1")
	x.set("FAKE_RECORD", x.record)
	x.set("FAKE_RECORD_ENV", x.record+".env")
	x.set("FAKE_RECORD_VARS", "CODEX_HOME,XDG_CONFIG_HOME,OPENCODE_CONFIG_DIR,TMPDIR")
	x.set("FAKE_INSTR", x.fix+"/claude.md")
	x.set("PATH", os.Getenv("PATH"))
	x.env = Env{Home: x.home, StateDir: x.state, TempDir: x.tmp, Now: func() time.Time { return time.Date(2026, 12, 3, 19, 0, 0, 0, time.UTC) }}
	return x
}

func (x *tt) set(k, v string) { x.environ[k] = v }

func (x *tt) sync(opts SyncOptions) (*SyncReport, error) {
	x.t.Helper()
	x.env.Environ = nil
	for k, v := range x.environ {
		x.env.Environ = append(x.env.Environ, k+"="+v)
	}
	return Sync(context.Background(), x.env, x.cfg, opts)
}

func (x *tt) result(rep *SyncReport, name string) ProfileResult {
	x.t.Helper()
	for _, r := range rep.Results {
		if r.Name == name {
			return r
		}
	}
	x.t.Fatalf("no result for %s: %+v", name, rep.Results)
	return ProfileResult{}
}

func (x *tt) records() []string {
	b, _ := os.ReadFile(x.record)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func (x *tt) writeConfig() string {
	x.t.Helper()
	p := x.dir + "/config.yaml"
	wr(x.t, p, x.yamlText)
	return p
}

func joined(r ProfileResult) string {
	out := strings.Join(r.Lines, "\n")
	for _, n := range r.Notices {
		out += "\n" + n.Text
	}
	return out
}

func removeAll(t *testing.T, p string) {
	t.Helper()
	if err := os.RemoveAll(p); err != nil {
		t.Fatal(err)
	}
}

// nativeView reads the native_review lists of profile 0 straight from a
// config file, so tests do not depend on the agent package's types.
type nativeView struct {
	Ignored []string
	Adapted map[string]string // heading -> upstream_sha256
}

func (x *tt) nativeView(path string) nativeView {
	x.t.Helper()
	var doc struct {
		Profiles []struct {
			PostRules struct {
				NativeReview struct {
					Ignored []string `yaml:"ignored_upstream_sections"`
					Adapted []struct {
						Heading string `yaml:"heading"`
						Hash    string `yaml:"upstream_sha256"`
					} `yaml:"adapted_sections"`
				} `yaml:"native_review"`
			} `yaml:"post_rules"`
		} `yaml:"profiles"`
	}
	if err := yaml.Unmarshal([]byte(rd(x.t, path)), &doc); err != nil {
		x.t.Fatal(err)
	}
	v := nativeView{Ignored: doc.Profiles[0].PostRules.NativeReview.Ignored, Adapted: map[string]string{}}
	for _, a := range doc.Profiles[0].PostRules.NativeReview.Adapted {
		v.Adapted[a.Heading] = a.Hash
	}
	return v
}
