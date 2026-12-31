package postrules

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

const preFilter = `user preface line

<!-- gentle-ai:persona -->
persona text
<!-- /gentle-ai:persona -->

<!-- gentle-ai:orchestrator -->
orch text
<!-- orchestrator:start -->
range text
<!-- orchestrator:end -->
<!-- /gentle-ai:orchestrator -->

<!-- gentle-ai:engram-protocol -->
engram text
<!-- /gentle-ai:engram-protocol -->

user note between blocks

<!-- gentle-ai:agent-routing -->
routing text
<!-- gentle-ai:remote-authorization -->
remote text
<!-- /gentle-ai:remote-authorization -->
<!-- /gentle-ai:agent-routing -->

<!-- acme:core -->
core text
<!-- /acme:core -->
`

var keepAll = []string{"acme:core", "gentle-ai:engram-protocol", "gentle-ai:remote-authorization"}

var dropAll = []string{"gentle-ai:persona", "gentle-ai:orchestrator", "gentle-ai:agent-routing"}

func TestFilterInstructionFileKeepsWhatTheConfigDoesNotMention(t *testing.T) {
	in := "<!-- core -->\nc\n<!-- /core -->\n<!-- gone -->\ng\n<!-- new -->\nn\n<!-- /new -->\n<!-- /gone -->\n<!-- wrap -->\nw\n<!-- gone -->\nx\n<!-- inner -->\ni\n<!-- /inner -->\n<!-- /gone -->\n<!-- /wrap -->\nloose\n"
	res, err := FilterInstructionFile(in, []string{"core"}, []string{"gone"}, "")
	want := "<!-- core -->\nc\n<!-- /core -->\n\n<!-- new -->\nn\n<!-- /new -->\n\n<!-- wrap -->\nw\n<!-- inner -->\ni\n<!-- /inner -->\n<!-- /wrap -->\n\nloose\n"
	if err != nil || res.Output != want {
		t.Fatalf("output=%q err=%v", res.Output, err)
	}
	again, err := FilterInstructionFile(res.Output, []string{"core"}, []string{"gone"}, "")
	if err != nil || again.Output != want {
		t.Fatalf("not a fixed point: %q %v", again.Output, err)
	}
}

func TestFilterInstructionFileMissingFirstBlockOfGentleAIIsNotAnError(t *testing.T) {
	res, err := FilterInstructionFile("<!-- a -->\nx\n<!-- /a -->\n", []string{"gentle-ai:gone", "a"}, nil, "")
	if err != nil || res.Output != "<!-- a -->\nx\n<!-- /a -->\n" || !reflect.DeepEqual(res.MissingKeep, []string{"gentle-ai:gone"}) {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestFilterInstructionFileKeepsOrdersAndHoists(t *testing.T) {
	res, err := FilterInstructionFile(preFilter, keepAll, dropAll, "acme:core")
	if err != nil {
		t.Fatal(err)
	}
	want := `<!-- acme:core -->
core text
<!-- /acme:core -->

user preface line

<!-- gentle-ai:engram-protocol -->
engram text
<!-- /gentle-ai:engram-protocol -->

user note between blocks

<!-- gentle-ai:remote-authorization -->
remote text
<!-- /gentle-ai:remote-authorization -->
`
	if res.Output != want {
		t.Fatalf("output mismatch:\n%s", res.Output)
	}
	if !reflect.DeepEqual(res.Dropped, []string{"gentle-ai:persona", "gentle-ai:orchestrator", "gentle-ai:agent-routing"}) {
		t.Errorf("Dropped=%v", res.Dropped)
	}
	if len(res.Duplicates) != 0 || len(res.MissingKeep) != 0 {
		t.Errorf("unexpected report: %+v", res)
	}
}

func TestFilterInstructionFileIsIdempotent(t *testing.T) {
	once, err := FilterInstructionFile(preFilter, keepAll, dropAll, "acme:core")
	if err != nil {
		t.Fatal(err)
	}
	twice, err := FilterInstructionFile(once.Output, keepAll, dropAll, "acme:core")
	if err != nil {
		t.Fatal(err)
	}
	if once.Output != twice.Output {
		t.Fatalf("not idempotent:\n--- once\n%s--- twice\n%s", once.Output, twice.Output)
	}
	if len(twice.Dropped) != 0 {
		t.Errorf("second pass dropped %v", twice.Dropped)
	}
}

func TestFilterInstructionFileNestedKeptStaysInsideOuter(t *testing.T) {
	in := "<!-- a -->\nA\n<!-- b -->\nB\n<!-- /b -->\n<!-- /a -->\n<!-- b -->\nB2\n<!-- /b -->\n"
	res, err := FilterInstructionFile(in, []string{"a", "b"}, nil, "a")
	if err != nil {
		t.Fatal(err)
	}
	want := "<!-- a -->\nA\n<!-- b -->\nB\n<!-- /b -->\n<!-- /a -->\n"
	if res.Output != want {
		t.Fatalf("output=%q", res.Output)
	}
	if !reflect.DeepEqual(res.Duplicates, []string{"b"}) {
		t.Errorf("Duplicates=%v", res.Duplicates)
	}
}

func TestFilterInstructionFileDuplicateTopLevelKeepsFirst(t *testing.T) {
	in := "<!-- a -->\nfirst\n<!-- /a -->\n<!-- a -->\nsecond\n<!-- /a -->\n"
	res, err := FilterInstructionFile(in, []string{"a"}, nil, "a")
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "<!-- a -->\nfirst\n<!-- /a -->\n" || !reflect.DeepEqual(res.Duplicates, []string{"a"}) {
		t.Fatalf("res=%+v", res)
	}
}

func TestFilterInstructionFileErrors(t *testing.T) {
	if _, err := FilterInstructionFile("<!-- a -->\nx\n<!-- /a -->\n", []string{"a", "b"}, nil, "b"); err == nil || !strings.Contains(err.Error(), `"b"`) {
		t.Errorf("missing first_block: err=%v", err)
	}
	if _, err := FilterInstructionFile("<!-- a -->\nunclosed\n", []string{"a"}, nil, "a"); err == nil {
		t.Error("malformed markers must be an error")
	}
	if _, err := FilterInstructionFile("<!-- a -->\nx\n<!-- /a -->\n", []string{"a"}, nil, "x"); err == nil {
		t.Error("first_block outside keep must be an error")
	}
}

func TestFilterInstructionFileReportsMissingKeep(t *testing.T) {
	res, err := FilterInstructionFile("<!-- a -->\nx\n<!-- /a -->\n", []string{"a", "zzz"}, nil, "a")
	if err != nil || !reflect.DeepEqual(res.MissingKeep, []string{"zzz"}) {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestFilterInstructionFileTextOnlyBetweenBlocksIsNormalized(t *testing.T) {
	in := "\n\n<!-- a -->\nx\n<!-- /a -->\n\n\n\n<!-- drop -->\nd\n<!-- /drop -->\n\n\ntail\n\n\n"
	res, err := FilterInstructionFile(in, []string{"a"}, []string{"drop"}, "a")
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "<!-- a -->\nx\n<!-- /a -->\n\ntail\n" {
		t.Fatalf("output=%q", res.Output)
	}
}

func TestFilterInstructionFileRealUnfilteredSample(t *testing.T) {
	raw, err := os.ReadFile("testdata/CLAUDE.unfiltered.md")
	if err != nil {
		t.Fatal(err)
	}
	keep := []string{"gentle-ai:engram-protocol", "gentle-ai:codegraph-guidance", "gentle-ai:remote-authorization"}
	res, err := FilterInstructionFile(string(raw), keep, dropAll, "gentle-ai:engram-protocol")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"persona", "orchestrator", "agent-routing"} {
		if strings.Contains(res.Output, "<!-- gentle-ai:"+name+" -->") {
			t.Errorf("block %s survived", name)
		}
	}
	if !strings.HasPrefix(res.Output, "<!-- gentle-ai:engram-protocol -->") || strings.Count(res.Output, "<!-- gentle-ai:remote-authorization -->") != 1 {
		t.Error("expected engram first and remote-authorization hoisted exactly once")
	}
	again, err := FilterInstructionFile(res.Output, keep, dropAll, "gentle-ai:engram-protocol")
	if err != nil || again.Output != res.Output {
		t.Fatalf("real sample not idempotent (err=%v)", err)
	}
}

func TestFilterInstructionFileRealFilteredSampleIsStable(t *testing.T) {
	raw, err := os.ReadFile("testdata/CLAUDE.filtered.md")
	if err != nil {
		t.Fatal(err)
	}
	keep := []string{"acme:core", "gentle-ai:engram-protocol", "gentle-ai:codegraph-guidance", "gentle-ai:remote-authorization"}
	res, err := FilterInstructionFile(string(raw), keep, dropAll, "acme:core")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Dropped) != 0 || len(res.Duplicates) != 0 || len(res.MissingKeep) != 0 {
		t.Errorf("filtered sample should be a fixed point: %+v", res)
	}
}

func TestFilterInstructionFileWithoutFirstBlockUsesKeepOrder(t *testing.T) {
	in := "<!-- a -->\nA\n<!-- /a -->\n<!-- b -->\nB\n<!-- /b -->\n"
	res, err := FilterInstructionFile(in, []string{"b", "a"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Output != "<!-- b -->\nB\n<!-- /b -->\n\n<!-- a -->\nA\n<!-- /a -->\n" {
		t.Errorf("output=%q", res.Output)
	}
	if _, err := FilterInstructionFile(in, nil, nil, ""); err == nil || !strings.Contains(err.Error(), "keep_blocks is empty") {
		t.Errorf("empty keep must say so: %v", err)
	}
}
