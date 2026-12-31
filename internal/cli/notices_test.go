package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/engine"
)

func many(kind string, subjects ...string) (out []agents.Notice) {
	for _, s := range subjects {
		out = append(out, agents.Notice{Kind: kind, Subject: s, Text: "full text about " + s})
	}
	return out
}

func TestNoticesAreOneLinePerKindAndAdaptedSectionsComeFirst(t *testing.T) {
	ns := many(agents.NoticeHeading, "H1", "H2", "H3", "H4")
	ns = append(ns, many(agents.NoticeBlock, "gentle-ai:a", "gentle-ai:b", "gentle-ai:c")...)
	ns = append(ns, many(agents.NoticeMissingBlock, "mine")...)
	ns = append(ns, many(agents.NoticeSection, "Entry rule", "Other rule", "Third rule", "Fourth rule")...)
	ns = append(ns, many(agents.NoticeWarning, "w1", "w2")...)
	var short, verbose bytes.Buffer
	res := []engine.ProfileResult{{Name: "main", Notices: ns}, {Name: "quiet"}}
	printNotices(&short, res, false)
	printNotices(&verbose, res, true)
	want := `
To review (optional):
  main:
    - native_review: 4 sections you adapted need a look, your text is kept: "Entry rule", "Other rule", "Third rule", "Fourth rule"
    - native_review: 4 new sections in gentle-ai's text are not in your template
    - instruction_file: 3 blocks in neither keep_blocks nor drop_blocks are kept: "gentle-ai:a", "gentle-ai:b", "gentle-ai:c"
    - full text about mine
    - full text about w1
    - full text about w2
  (sync --verbose lists every item)
`
	if short.String() != want {
		t.Errorf("short:\n%s", short.String())
	}
	v := verbose.String()
	if strings.Count(v, "    - ") != len(ns) || !strings.Contains(v, "full text about H4") || strings.Contains(v, "lists every item") {
		t.Errorf("verbose:\n%s", v)
	}
	if strings.Index(v, "Entry rule") > strings.Index(v, "H1") {
		t.Errorf("adapted sections come first:\n%s", v)
	}
}

func TestEveryKindOfNoticeHasASummary(t *testing.T) {
	for kind, want := range map[string]string{
		agents.NoticeHeading: "new sections", agents.NoticeBlock: "blocks", agents.NoticeMissingBlock: "keep_blocks entries",
		agents.NoticeOutsideFile: "outside the profile", agents.NoticeTempPath: "temporary paths",
		agents.NoticeLinked: "linked", agents.NoticeSetting: "settings", agents.NoticeText: "instruction_text",
	} {
		var out bytes.Buffer
		printNotices(&out, []engine.ProfileResult{{Name: "p", Notices: many(kind, "1", "2", "3", "4")}}, false)
		if !strings.Contains(out.String(), "4 ") || !strings.Contains(out.String(), want) || strings.Contains(out.String(), "full text") {
			t.Errorf("%s: %s", kind, out.String())
		}
	}
}

func TestNewEntriesSayWhichAreInTheBackupsAndWhichAreNot(t *testing.T) {
	ns := append(many(agents.NoticeNewEntry, "a", "b", "c", "d"), many(agents.NoticeNotBackedUp, "e", "f", "g", "h")...)
	var out bytes.Buffer
	printNotices(&out, []engine.ProfileResult{{Name: "p", Notices: ns}}, false)
	for _, want := range []string{`4 new files or folders are now in the backups: "a", "b", "c", "d"`, `4 files or folders are not in the backups: "e", "f", "g", "h"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("lacks %q:\n%s", want, out.String())
		}
	}
}
