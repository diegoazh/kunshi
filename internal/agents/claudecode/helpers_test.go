package claudecode

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/diegoazh/kunshi/internal/agents"
)

// parseRules compiles post_rules YAML with the driver, as the config loader does.
func parseRules(t *testing.T, home, post string) *rules {
	t.Helper()
	var m map[string]yaml.Node
	if err := yaml.Unmarshal([]byte(post), &m); err != nil {
		t.Fatal(err)
	}
	r, err := driver{}.ParseRules(agents.RulesInput{Home: home, Post: m})
	if err != nil {
		t.Fatal(err)
	}
	return r.(*rules)
}

// goldenNR is the native_review config paired with the golden fixtures.
func goldenNR(t *testing.T) *NativeReview {
	t.Helper()
	b, err := os.ReadFile("testdata/rules.test.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return parseRules(t, t.TempDir(), string(b)).NativeReview
}

// parse compiles post_rules YAML with the driver and a global mcp_plugin_map-less input.
func parse(post string) (agents.Rules, error) {
	var m map[string]yaml.Node
	if err := yaml.Unmarshal([]byte(post), &m); err != nil {
		return nil, err
	}
	return driver{}.ParseRules(agents.RulesInput{Home: "/h", Post: m})
}

// yamlDoc is a parsed YAML mapping for plan.Apply tests.
type yamlDoc struct {
	doc  yaml.Node
	root *yaml.Node
}

func (d *yamlDoc) parse(t *testing.T, text string) {
	t.Helper()
	d.doc = yaml.Node{}
	if err := yaml.Unmarshal([]byte(text), &d.doc); err != nil {
		t.Fatal(err)
	}
	d.root = d.doc.Content[0]
}

func (d *yamlDoc) String(t *testing.T) string {
	t.Helper()
	out, err := yaml.Marshal(&d.doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}
