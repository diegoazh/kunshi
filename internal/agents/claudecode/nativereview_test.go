package claudecode

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/markers"
)

const upstream = "# Title\n\nintro\n\n## Alpha\n\nalpha body\n\n```\n# not a heading\n```\n\n### Alpha child\n\nchild body\n\n## Beta\n\nbeta body\n\n\n## Gamma\n\ngamma body\n"

const tmpl = "# Local\n\n<!-- upstream:Alpha -->\n\nlocal text\n\n<!-- upstream-own:Beta -->\n"

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func TestRegenerateFillsFullAndOwnSections(t *testing.T) {
	res := RegenerateNativeReview(NativeReviewInput{Template: tmpl, Upstream: upstream})
	if len(res.Problems) != 0 {
		t.Fatalf("res=%+v", res)
	}
	want := "# Local\n\n## Alpha\n\nalpha body\n\n```\n# not a heading\n```\n\n### Alpha child\n\nchild body\n\nlocal text\n\n## Beta\n\nbeta body\n"
	if res.Output != want {
		t.Fatalf("output:\n%q\nwant:\n%q", res.Output, want)
	}
}

func TestRegenerateOwnExcludesChildren(t *testing.T) {
	res := RegenerateNativeReview(NativeReviewInput{Template: "<!-- upstream-own:Alpha -->\n", Upstream: upstream})
	if len(res.Problems) != 0 || strings.Contains(res.Output, "Alpha child") || !strings.HasSuffix(res.Output, "```\n") {
		t.Fatalf("res=%+v", res)
	}
}

func TestRegenerateFailsOnMissingHeadingAndWritesNothing(t *testing.T) {
	res := RegenerateNativeReview(NativeReviewInput{Template: "<!-- upstream:Nope -->\n", Upstream: upstream})
	if len(res.Problems) == 0 || res.Output != "" || len(res.Problems) != 1 || !strings.Contains(res.Problems[0], `"Nope"`) {
		t.Fatalf("res=%+v", res)
	}
}

func TestRegenerateFailsOnAmbiguousHeading(t *testing.T) {
	up := upstream + "\n## Beta\n\nagain\n"
	res := RegenerateNativeReview(NativeReviewInput{Template: tmpl, Upstream: up})
	if len(res.Problems) == 0 || !strings.Contains(strings.Join(res.Problems, "\n"), "more than once") {
		t.Fatalf("res=%+v", res)
	}
}

func TestRegenerateFailsOnForbiddenPhrase(t *testing.T) {
	res := RegenerateNativeReview(NativeReviewInput{Template: tmpl, Upstream: upstream, Forbidden: []string{"child body"}})
	if len(res.Problems) == 0 || res.Output != "" {
		t.Fatalf("res=%+v", res)
	}
	if p := strings.Join(res.Problems, "\n"); !strings.Contains(p, `"child body"`) || !strings.Contains(p, `"Alpha"`) {
		t.Fatalf("problem must name phrase and section: %q", p)
	}
}

func TestRegenerateForbiddenPhraseIgnoredInLocalText(t *testing.T) {
	res := RegenerateNativeReview(NativeReviewInput{Template: tmpl, Upstream: upstream, Forbidden: []string{"local text"}})
	if len(res.Problems) != 0 {
		t.Fatalf("res=%+v", res)
	}
}

func TestRegenerateAdaptedSections(t *testing.T) {
	gamma, err := UpstreamSectionHash(upstream, "Gamma")
	if err != nil || gamma != sum("## Gamma\n\ngamma body\n") {
		t.Fatalf("hash=%q err=%v", gamma, err)
	}
	ok := RegenerateNativeReview(NativeReviewInput{Template: tmpl, Upstream: upstream,
		Adapted: []AdaptedSection{{Heading: "Gamma", UpstreamSHA256: gamma}}})
	if ok.Output == "" || len(ok.Notes) != 0 || len(ok.Hashes) != 1 || ok.Hashes[0] != (AdaptedSection{Heading: "Gamma", UpstreamSHA256: gamma}) {
		t.Fatalf("ok=%+v", ok)
	}

	stale := RegenerateNativeReview(NativeReviewInput{Template: tmpl, Upstream: upstream,
		Adapted: []AdaptedSection{{Heading: "Gamma", UpstreamSHA256: sum("old")}}})
	if stale.Output != ok.Output || len(stale.Problems) != 0 || len(stale.Notes) != 1 || stale.Notes[0].Heading != "Gamma" {
		t.Fatalf("stale=%+v", stale)
	}
	if stale.Hashes[0].UpstreamSHA256 != gamma {
		t.Errorf("a changed section must still expose the current hash: %+v", stale.Hashes)
	}

	gone := RegenerateNativeReview(NativeReviewInput{Template: tmpl, Upstream: upstream,
		Adapted: []AdaptedSection{{Heading: "Removed", UpstreamSHA256: sum("x")}}})
	if gone.Output != ok.Output || len(gone.Notes) != 1 || !strings.Contains(gone.Notes[0].Text, "not found") {
		t.Fatalf("gone=%+v", gone)
	}
}

func TestRegenerateProblemsGiveNoOutput(t *testing.T) {
	res := RegenerateNativeReview(NativeReviewInput{Template: "<!-- upstream:Nope -->\n", Upstream: upstream,
		Adapted: []AdaptedSection{{Heading: "Gamma", UpstreamSHA256: sum("old")}}})
	if res.Output != "" || len(res.Problems) != 1 || len(res.Notes) != 1 {
		t.Fatalf("res=%+v", res)
	}
}

func TestUpstreamSectionHashErrors(t *testing.T) {
	if _, err := UpstreamSectionHash(upstream, "Nope"); err == nil {
		t.Fatal("expected error")
	}
}

// Golden: the installed native-review.md must be reproducible
// byte-for-byte from the template and the upstream orchestrator block, using
// the adapted sections and forbidden phrases of testdata/rules.test.yaml.
func TestRegenerateReproducesInstalledNativeReview(t *testing.T) {
	nr := goldenNR(t)
	res := RegenerateNativeReview(NativeReviewInput{
		Template:  mustRead(t, "testdata/native-review.template.md"),
		Upstream:  mustRead(t, "testdata/orch.md"),
		Adapted:   nr.AdaptedSections,
		Forbidden: nr.ForbiddenPhrases,
	})
	if len(res.Problems) != 0 || len(res.Notes) != 0 {
		t.Fatalf("problems=%v notes=%v", res.Problems, res.Notes)
	}
	if res.Output != mustRead(t, "testdata/native-review.installed.md") {
		t.Fatal("regenerated output differs from installed native-review.md")
	}
	if len(res.Hashes) != len(nr.AdaptedSections) {
		t.Fatalf("hashes=%v", res.Hashes)
	}
}

func TestRegenerateGoldenDetectsUpstreamDrift(t *testing.T) {
	nr := goldenNR(t)
	up := strings.Replace(mustRead(t, "testdata/orch.md"), "Pick lenses by consequence, never by file count.", "Pick lenses by consequence, never by file count. NEW.", 1)
	res := RegenerateNativeReview(NativeReviewInput{Template: mustRead(t, "testdata/native-review.template.md"),
		Upstream: up, Adapted: nr.AdaptedSections, Forbidden: nr.ForbiddenPhrases})
	if len(res.Notes) != 1 || res.Notes[0].Heading != "Lens selection" || res.Output != mustRead(t, "testdata/native-review.installed.md") {
		t.Fatalf("res=%v %v", res.Notes, res.Problems)
	}
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The production path extracts the source block from a pre-filter CLAUDE.md.
func TestRegenerateFromExtractedBlockOfUnfilteredClaudeMD(t *testing.T) {
	nodes, err := markers.Parse(mustRead(t, "testdata/CLAUDE.unfiltered.md"))
	if err != nil {
		t.Fatal(err)
	}
	block, ok := markers.Find(nodes, "gentle-ai:orchestrator")
	if !ok {
		t.Fatal("orchestrator block not found")
	}
	nr := goldenNR(t)
	res := RegenerateNativeReview(NativeReviewInput{Template: mustRead(t, "testdata/native-review.template.md"),
		Upstream: block.Inner(), Adapted: nr.AdaptedSections, Forbidden: nr.ForbiddenPhrases})
	t.Logf("notes=%v problems=%v", res.Notes, res.Problems)
	if len(res.Problems) != 0 {
		t.Fatalf("extracted block does not fit the template: %v", res.Problems)
	}
}

func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

func TestCRLFUpstreamAndTemplateGiveTheSameHashesAndOutputAsLF(t *testing.T) {
	lfHash, err := UpstreamSectionHash(upstream, "Alpha")
	if err != nil {
		t.Fatal(err)
	}
	crHash, err := UpstreamSectionHash(crlf(upstream), "Alpha")
	if err != nil || crHash != lfHash {
		t.Fatalf("CRLF hash %s (%v), LF hash %s", crHash, err, lfHash)
	}
	if lfHash != sum("## Alpha\n\nalpha body\n\n```\n# not a heading\n```\n\n### Alpha child\n\nchild body\n") {
		t.Errorf("the LF hash must not change: %s", lfHash)
	}
	adapted := []AdaptedSection{{Heading: "Alpha", UpstreamSHA256: lfHash}}
	want := RegenerateNativeReview(NativeReviewInput{Template: tmpl, Upstream: upstream, Adapted: adapted})
	got := RegenerateNativeReview(NativeReviewInput{Template: crlf(tmpl), Upstream: crlf(upstream), Adapted: adapted})
	if len(got.Problems) != 0 || got.Output != want.Output || strings.Contains(got.Output, "\r") {
		t.Fatalf("CRLF run %+v, LF run %+v", got, want)
	}
	if got.Hashes[0].UpstreamSHA256 != lfHash {
		t.Errorf("hash %s", got.Hashes[0].UpstreamSHA256)
	}
}

func TestCRLFInputsReportTheSameUnreviewedHeadingsAsLF(t *testing.T) {
	lf := UnreviewedUpstreamHeadings(tmpl, upstream, nil, nil)
	cr := UnreviewedUpstreamHeadings(crlf(tmpl), crlf(upstream), nil, nil)
	if len(lf) == 0 || strings.Join(lf, "|") != strings.Join(cr, "|") {
		t.Errorf("LF %v, CRLF %v", lf, cr)
	}
}
