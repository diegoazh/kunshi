package backup

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSummarizeLinksIsOneLineAndFlagsWhatNeedsALook(t *testing.T) {
	state := t.TempDir()
	linked := filepath.Join(t.TempDir(), "skills")
	writeFile(t, linked, "x", 0o644)
	full := LinkRecord{Path: linked, Status: StatusCopied, Digest: digestLinked(linked, state)}
	changed := LinkRecord{Path: linked, Status: StatusCopied, Digest: "something else"}
	partial := LinkRecord{Path: linked, Status: StatusCopied, Digest: full.Digest, Skipped: []string{"a: too big"}}
	special := Entry{Path: "/root/pipe", Kind: kindSpecial}
	for _, c := range []struct {
		name      string
		links     []LinkRecord
		entries   []Entry
		copies    bool
		attention bool
		want, not []string
	}{
		{name: "nothing", not: []string{"symlinked"}},
		{name: "copied", links: []LinkRecord{full}, copies: true, want: []string{"1 symlinked path(s): copies in ", "never restored automatically"}, not: []string{"CHANGED"}},
		{name: "changed", links: []LinkRecord{changed}, copies: true, attention: true, want: []string{"CHANGED during this run", linked}},
		{name: "unchanged", links: []LinkRecord{full}, want: []string{"linked content unchanged, no copy kept"}},
		{name: "partly copied", links: []LinkRecord{partial}, copies: true, attention: true, want: []string{"could not be fully backed up: " + linked}},
		{name: "partly read", links: []LinkRecord{partial}, attention: true, want: []string{"no copy kept", "whether it changed is not known"}, not: []string{"unchanged"}},
		{name: "special", entries: []Entry{special}, want: []string{"special files, never read or backed up: /root/pipe"}},
	} {
		m := &Manifest{Profile: "work", ID: "id", Links: c.links, Entries: c.entries, state: state}
		line, attention := m.SummarizeLinks(state, c.copies)
		if attention != c.attention || strings.Contains(line, "\n") || (len(c.want) == 0 && line != "") {
			t.Errorf("%s: line=%q attention=%v", c.name, line, attention)
		}
		for _, w := range c.want {
			if !strings.Contains(line, w) {
				t.Errorf("%s: %q lacks %q", c.name, line, w)
			}
		}
		for _, w := range c.not {
			if strings.Contains(line, w) {
				t.Errorf("%s: %q must not say %q", c.name, line, w)
			}
		}
	}
}
