package claudecode

import (
	"reflect"
	"testing"
)

const unreviewedUp = "# Title\n\n## Imported\n\nbody\n\n### Imported child\n\nc\n\n## Own\n\no\n\n### Own child\n\nk\n\n## Adapted\n\na\n\n### Adapted child\n\nc2\n\n## Ignored\n\ni\n\n## Fresh\n\nnew\n"

func TestUnreviewedUpstreamHeadings(t *testing.T) {
	tpl := "<!-- upstream:Imported -->\n<!-- upstream-own:Own -->\n"
	adapted := []AdaptedSection{{Heading: "Adapted"}}
	got := UnreviewedUpstreamHeadings(tpl, unreviewedUp, adapted, []string{"Ignored", "Title"})
	// "Own child" is not covered by an own import; "Fresh" is new.
	if !reflect.DeepEqual(got, []string{"Own child", "Fresh"}) {
		t.Fatalf("got=%v", got)
	}
	got = UnreviewedUpstreamHeadings(tpl, unreviewedUp, adapted, []string{"Ignored", "Title", "Own child", "Fresh"})
	if len(got) != 0 {
		t.Fatalf("got=%v", got)
	}
}

func TestUnreviewedIgnoresPlaceholdersWithMissingHeadings(t *testing.T) {
	// Missing headings are reported by RegenerateNativeReview as failures.
	got := UnreviewedUpstreamHeadings("<!-- upstream:Nope -->\n", "## A\n", nil, nil)
	if !reflect.DeepEqual(got, []string{"A"}) {
		t.Fatalf("got=%v", got)
	}
}

func TestUnreviewedGoldenOrchestratorHasNothingUnreviewed(t *testing.T) {
	nr := goldenNR(t)
	got := UnreviewedUpstreamHeadings(mustRead(t, "testdata/native-review.template.md"), mustRead(t, "testdata/orch.md"), nr.AdaptedSections, nr.IgnoredUpstreamSections)
	if len(got) != 0 {
		t.Fatalf("unreviewed=%v", got)
	}
	// Dropping any ignored entry must surface it.
	got = UnreviewedUpstreamHeadings(mustRead(t, "testdata/native-review.template.md"), mustRead(t, "testdata/orch.md"), nr.AdaptedSections, nr.IgnoredUpstreamSections[1:])
	if len(got) != 1 || got[0] != nr.IgnoredUpstreamSections[0] {
		t.Fatalf("got=%v", got)
	}
}
