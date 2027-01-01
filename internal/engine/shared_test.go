package engine

import (
	"fmt"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
)

// twoProfiles gives "work" the same review rules as "personal", from the same
// template, looking for gentle-ai's text under block.
func twoProfiles(t *testing.T, template, block string) *tt {
	t.Helper()
	x := newT(t)
	work := fmt.Sprintf(nativeReviewYAML, x.workRoot+"/rules/native-review.md", template)
	x.useConfig(x.yamlFor(true) + strings.Replace(work, "source_block: gentle-ai:orchestrator", "source_block: "+block, 1) + "\n")
	return x
}

func (x *tt) sharedTemplate() string { return x.dir + "/templates/native-review.md" }

// drop takes the text from one heading to the next out of what gentle-ai sends.
func (x *tt) drop(from, to string) {
	x.t.Helper()
	md := rd(x.t, x.fix+"/claude.md")
	i, j := strings.Index(md, from), strings.Index(md, to)
	if i < 0 || j < i {
		x.t.Fatalf("fixture lacks %q before %q", from, to)
	}
	wr(x.t, x.fix+"/claude.md", md[:i]+md[j:])
}

func removals(items []Item, profile string) (out []Item) {
	for _, it := range items {
		if (it.Question.Kind == agents.NoticeRemoved || strings.Contains(it.Question.Text, "removed")) &&
			strings.Contains(strings.Join(it.Profiles, " "), profile) {
			out = append(out, it)
		}
	}
	return out
}

func TestAProfileThatNeverHadTheRulesIsNotAskedToRemoveThem(t *testing.T) {
	for _, mine := range []string{"", "# R\n\n## Lens selection\n\nmine\n\n## Entry rule\n\nmine too\n"} {
		x := twoProfiles(t, "TEMPLATE", "gentle-ai:orchestratr")
		x.useConfig(strings.ReplaceAll(x.yamlText, "TEMPLATE", x.sharedTemplate()))
		if mine != "" {
			wr(t, x.sharedTemplate(), mine)
		}
		_, _ = x.sync(SyncOptions{})
		items, err := Pending(x.env, x.cfg, nil)
		if err != nil {
			t.Error(err)
			continue
		}
		if got := removals(items, "work"); len(got) != 0 {
			t.Errorf("work is asked to remove what it never had: %+v", got)
		}
		template := rd(t, x.sharedTemplate())
		if _, err := Apply(x.env, x.writeConfig(), nil, all(removals(items, "work"), agents.ChoiceYes)); err != nil {
			t.Fatal(err)
		}
		if rd(t, x.sharedTemplate()) != template {
			t.Error("the shared template lost text")
		}
	}
}

func TestASharedTemplateKeepsWhatAnotherProfileStillGets(t *testing.T) {
	for _, part := range []struct{ name, from, to string }{
		{"Capture and correction", "## Capture and correction", "## Consent and inspection"},
		{"Lens selection", "## Lens selection", "## Atomic lifecycle"},
	} {
		x := twoProfiles(t, "TEMPLATE", "gentle-ai:orchestrator")
		x.useConfig(strings.ReplaceAll(x.yamlText, "TEMPLATE", x.sharedTemplate()))
		x.run("personal")
		x.run("work")
		x.drop(part.from, part.to)
		_, _ = x.sync(SyncOptions{Profiles: []string{"personal"}})
		items := x.pending()
		got := removals(items, "personal")
		if len(got) != 1 {
			t.Fatalf("%s: %+v", part.name, items)
		}
		q := got[0].Question
		if q.Yes != "" || !strings.Contains(q.Text, `"work"`) {
			t.Errorf("%s: yes=%q text=%q", part.name, q.Yes, q.Text)
		}
		template := rd(t, x.sharedTemplate())
		if _, err := Apply(x.env, x.writeConfig(), nil, []Answer{{Item: got[0], Choice: agents.ChoiceYes}}); err != nil {
			t.Fatal(err)
		}
		if rd(t, x.sharedTemplate()) != template {
			t.Errorf("%s: the shared template lost it", part.name)
		}
		// Once both lost it, one question says it is for both.
		_, _ = x.sync(SyncOptions{Profiles: []string{"work"}})
		got = removals(x.pending("personal"), "personal")
		if len(got) != 1 || got[0].Question.Yes == "" || !strings.Contains(got[0].Question.Text, `"work"`) {
			t.Errorf("%s: %+v", part.name, got)
		}
	}
}

func TestOneProfilesProblemDoesNotStopTheOthers(t *testing.T) {
	x := twoProfiles(t, "TEMPLATE", "gentle-ai:orchestrator")
	x.useConfig(strings.ReplaceAll(x.yamlText, "TEMPLATE", x.dir+"/templates/missing.md"))
	x.run("personal")
	x.drop("## Lens selection", "## Atomic lifecycle")
	_, _ = x.sync(SyncOptions{Profiles: []string{"personal"}})
	items, err := Pending(x.env, x.cfg, nil)
	if err != nil || len(removals(items, "personal")) != 1 {
		t.Errorf("err=%v items=%+v", err, items)
	}
}
