package claudecode

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
)

func kinds(qs []agents.Question) (out []string) {
	for _, q := range qs {
		out = append(out, q.Kind)
	}
	return out
}

// With no text from gentle-ai and nothing a sync kept, only a backup holding the
// part in the block the settings name shows that gentle-ai sent it.
func TestABackupShowsWhatGentleAIOnceSent(t *testing.T) {
	for doc, asked := range map[string]bool{
		block(oldRule):                true,
		"<!-- gentle-ai:broken -->\n": false,
		oldRule:                       false,
		"<!-- gentle-ai:other -->\n" + oldRule + "<!-- /gentle-ai:other -->\n": false,
	} {
		v := newRv(t, oldRule)
		instr := filepath.Join(v.x.root, "CLAUDE.md")
		v.x.write(instr, doc)
		if _, err := backup.Create(v.x.state, "personal", time.Unix(0, 0), []backup.Target{{Path: instr}}, "v"); err != nil {
			t.Fatal(err)
		}
		v.sync("no block\n")
		got := v.questions("no block\n")
		if len(got) == 0 || (got[0].Kind == agents.NoticeSection) != asked {
			t.Errorf("%q: %v", doc, kinds(got))
		}
	}
}

// A copied part is known to have been sent from the rules file made with it, or
// from a backup of that file; own text ends where the next heading starts.
func TestTheRulesFileShowsWhatWasCopied(t *testing.T) {
	for _, place := range []string{"file", "backup", "neither"} {
		v := newRv(t, oldRule)
		v.x.write(v.template, "# Mine\n\n<!-- upstream-own:Extra -->\n\n<!-- upstream:Lifecycle -->\n")
		v.r.NativeReview.AdaptedSections = nil
		target := v.r.NativeReview.Target
		v.x.write(target, "# Mine\n\n## Extra\n\nwords\n\n## Lifecycle\n\nliving\n")
		if place != "file" {
			if place == "backup" {
				other := filepath.Join(v.x.root, "notes.md")
				v.x.write(other, "nothing\n")
				if _, err := backup.Create(v.x.state, "personal", time.Unix(0, 0), []backup.Target{{Path: target}, {Path: other}}, "v"); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Remove(target); err != nil {
				t.Fatal(err)
			}
		}
		rc := v.ctx(block(lifecycle), false)
		q, err := v.r.Questions(rc)
		if place == "neither" {
			if err != nil || len(q) != 1 || q[0].Kind != agents.NoticeUnknownPart {
				t.Errorf("a part never sent: %v %v", err, kinds(q))
			}
			continue
		}
		if err != nil || len(q) != 1 || q[0].Kind != agents.NoticeRemoved || q[0].No == "" {
			t.Errorf("%s: %v %+v", place, err, q)
		}
	}
}

// A sync that cannot keep the texts says so.
func TestASyncThatCannotKeepTheTextsFails(t *testing.T) {
	for _, blocked := range []string{"sections", "imported.json"} {
		v := newRv(t, oldRule)
		dir := filepath.Join(v.x.state, "upstream", "personal")
		if blocked == "sections" {
			v.x.write(filepath.Join(dir, blocked), "a file where a folder belongs")
		} else {
			v.x.write(filepath.Join(dir, blocked, "inside"), "a folder where a file belongs")
		}
		for _, template := range []string{"<!-- upstream:Lifecycle -->\n", "no copy lines\n"} {
			v.x.write(v.template, template)
			if _, err := v.r.Before(v.ctx(block(oldRule, lifecycle), true)); err == nil {
				t.Errorf("%s %q: no error", blocked, template)
			}
		}
	}
}

// An upgrade finds no history, but gentle-ai's text is there and the settings
// record what the user's wording started from.
func TestARecordedHashShowsAPartWasSent(t *testing.T) {
	v := newRv(t, oldRule)
	q := v.questions(block(lifecycle))
	if len(q) != 1 || q[0].Kind != agents.NoticeSection || q[0].No == "" || !q[0].Removes {
		t.Errorf("%+v", q)
	}
}
