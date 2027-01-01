package engine

import (
	"fmt"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/config"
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

// upstreamFor syncs one profile with its own variant of what gentle-ai sends.
func (x *tt) upstreamFor(profile string, edit func()) {
	x.t.Helper()
	was := rd(x.t, x.fix+"/claude.md")
	edit()
	_, _ = x.sync(SyncOptions{Profiles: []string{profile}})
	wr(x.t, x.fix+"/claude.md", was)
}

func sharedPair(t *testing.T) *tt {
	t.Helper()
	x := twoProfiles(t, "TEMPLATE", "gentle-ai:orchestrator")
	x.useConfig(strings.ReplaceAll(x.yamlText, "TEMPLATE", x.sharedTemplate()))
	return x
}

// Two profiles answer about one part of a shared file in ways that cannot both
// be in it: one is applied, the other is reported and not recorded.
func TestAnswersThatCannotBothBeInASharedFile(t *testing.T) {
	for name, c := range map[string]struct {
		part           string
		personal, work agents.Choice
		keeps, applied string
	}{
		"copied: remove and keep":  {"## Capture and correction", agents.ChoiceYes, agents.ChoiceNo, "work words", "work"},
		"copied: keep and remove":  {"## Capture and correction", agents.ChoiceNo, agents.ChoiceYes, "personal words", "personal"},
		"copied: two texts kept":   {"## Capture and correction", agents.ChoiceNo, agents.ChoiceNo, "personal words", "personal"},
		"rewritten: two new texts": {"## Lens selection", agents.ChoiceTheirs, agents.ChoiceTheirs, "personal words", "personal"},
		"rewritten: take and keep": {"## Lens selection", agents.ChoiceTheirs, agents.ChoiceNo, "Choose lenses by consequence", "work"},
	} {
		x := sharedPair(t)
		x.run("personal")
		x.run("work")
		copied := c.part == "## Capture and correction"
		for _, profile := range []string{"personal", "work"} {
			x.upstreamFor(profile, func() { x.orchestratorEdit(c.part, c.part+"\n\n"+profile+" words") })
			if copied {
				x.upstreamFor(profile, func() { x.drop("## Capture and correction", "## Consent and inspection") })
			}
		}
		items := x.pending()
		var answers []Answer
		for _, it := range items {
			if it.Question.Subject != strings.TrimPrefix(c.part, "## ") || len(it.Profiles) != 1 {
				continue
			}
			choice := c.personal
			if it.Profiles[0] == "work" {
				choice = c.work
			}
			answers = append(answers, Answer{it, choice})
		}
		if len(answers) != 2 {
			t.Fatalf("%s: %+v", name, items)
		}
		cfg := x.writeConfig()
		res, err := Apply(x.env, cfg, nil, answers)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := rd(t, x.sharedTemplate()); !strings.Contains(got, c.keeps) {
			t.Errorf("%s: lacks %q:\n%s", name, c.keeps, got)
		}
		if len(res.Skipped) != 1 || res.Skipped[0].Profiles[0] == c.applied {
			t.Errorf("%s: skipped %+v", name, res.Skipped)
		}
		if len(res.Backups) != 1 || !strings.HasPrefix(res.Backups[0], c.applied+" ") {
			t.Errorf("%s: backups %v", name, res.Backups)
		}
	}
}

// A copied part one profile never receives is not a mistake in a file another
// profile gets it from.
func TestACopiedPartOnlyOneProfileGetsIsANote(t *testing.T) {
	x := sharedPair(t)
	x.run("personal")
	x.upstreamFor("work", func() { x.drop("## Capture and correction", "## Consent and inspection") })
	found, err := Look(x.env, x.cfg, nil)
	if err != nil || len(found.Problems) != 0 || !strings.Contains(strings.Join(found.Notes, "\n"), "Capture and correction") {
		t.Errorf("%v %+v", err, found)
	}
	// With nobody getting it, the file asks for something that does not exist.
	x = sharedPair(t)
	x.drop("## Capture and correction", "## Consent and inspection")
	_, _ = x.sync(SyncOptions{})
	found, err = Look(x.env, x.cfg, nil)
	if err != nil || len(found.Problems) != 2 {
		t.Errorf("%v %+v", err, found)
	}
}

func TestAProfileWhoseAgentSharesNoFile(t *testing.T) {
	if r, file := sharedFile(config.Profile{}); r != nil || file != "" {
		t.Errorf("%v %q", r, file)
	}
}
