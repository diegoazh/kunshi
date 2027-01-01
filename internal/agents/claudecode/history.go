package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/markers"
)

// kunshi records only the hash of the text an adapted section started from, so
// the texts are kept in the state directory, named by their hash, to merge a
// later change. A text is only ever used when its hash is the recorded one.

func historyDir(rc agents.RuleCtx) string {
	return filepath.Join(rc.StateDir, "upstream", rc.Profile.Name)
}

func sectionPath(rc agents.RuleCtx, hash string) string {
	return filepath.Join(historyDir(rc), "sections", hash+".md")
}

func importedPath(rc agents.RuleCtx) string { return filepath.Join(historyDir(rc), "imported.json") }

// copyKey names a copy line: the whole section or its own text only.
func copyKey(heading string, own bool) string {
	if own {
		return "own:" + heading
	}
	return "full:" + heading
}

// adaptedKey names an adapted section gentle-ai has sent.
func adaptedKey(heading string) string { return "adapted:" + heading }

// readImported maps each copy line and adapted section gentle-ai has had a part
// for to the hash of its last text.
func readImported(rc agents.RuleCtx) map[string]string {
	out := map[string]string{}
	if data, err := os.ReadFile(importedPath(rc)); err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

// copyLine is one copy line of a template.
type copyLine struct {
	heading string
	own     bool
}

func copyLines(tpl string) (out []copyLine) {
	for _, line := range strings.Split(lf(tpl), "\n") {
		if m := placeholderRe.FindStringSubmatch(line); m != nil {
			out = append(out, copyLine{strings.TrimSpace(m[2]), m[1] == "upstream-own"})
		}
	}
	return out
}

// keepText stores a text under its hash, once, and returns the hash.
func keepText(rc agents.RuleCtx, text string) (string, error) {
	hash := hashText(text)
	path := sectionPath(rc, hash)
	if _, err := os.Stat(path); err == nil {
		return hash, nil
	}
	return hash, writeState(path, []byte(text))
}

func writeState(path string, data []byte) error {
	if err := fsutil.MkdirAllPrivate(filepath.Dir(path)); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, data, 0o600)
}

// remember keeps the current text of the adapted and of the copied sections
// found in docs.
func remember(rc agents.RuleCtx, nr *NativeReview, template string, docs []string) error {
	imported, changed := readImported(rc), false
	for _, a := range nr.AdaptedSections {
		if text, err := findSection(docs, a.Heading, false); err == nil {
			hash, err := keepText(rc, text)
			if err != nil {
				return err
			}
			if key := adaptedKey(a.Heading); imported[key] != hash {
				imported[key], changed = hash, true
			}
		}
	}
	for _, c := range copyLines(template) {
		text, err := findSection(docs, c.heading, c.own)
		if err != nil {
			continue
		}
		hash, err := keepText(rc, text)
		if err != nil {
			return err
		}
		if key := copyKey(c.heading, c.own); imported[key] != hash {
			imported[key], changed = hash, true
		}
	}
	if !changed {
		return nil
	}
	data, err := json.Marshal(imported)
	if err != nil {
		return err
	}
	return writeState(importedPath(rc), data)
}

// keptText is a stored text, only when it still has that hash.
func keptText(rc agents.RuleCtx, hash string) (string, bool) {
	data, err := os.ReadFile(sectionPath(rc, hash))
	return string(data), err == nil && hashText(string(data)) == hash
}

// backupFiles calls found with each Markdown file of the profile's backups,
// the newest backup first, until it returns true.
func backupFiles(rc agents.RuleCtx, found func(path, content string) bool) {
	ids, err := backup.List(rc.StateDir, rc.Profile.Name)
	if err != nil {
		return
	}
	for _, id := range slices.Backward(ids) {
		m, err := backup.Load(rc.StateDir, rc.Profile.Name, id)
		if err != nil {
			continue
		}
		for _, e := range m.Entries {
			if !strings.EqualFold(filepath.Ext(e.Path), ".md") {
				continue
			}
			if data, ok, err := m.Blob(rc.StateDir, e.Path); ok && err == nil && found(e.Path, string(data)) {
				return
			}
		}
	}
}

// inDocument looks for a section in a file gentle-ai wrote: in its block of an
// instruction file, else in the file itself.
func inDocument(doc string, match func(string) bool) bool {
	if nodes, err := markers.Parse(doc); err == nil {
		if block, found := markers.Find(nodes, "gentle-ai:orchestrator"); found && match(block.Inner()) {
			return true
		}
	}
	return match(doc)
}

// recoverSection finds the text of a section with the given hash: among those
// kept, in the last stored block, or in the profile's backups.
func recoverSection(rc agents.RuleCtx, heading, hash string) (out string, ok bool) {
	if text, ok := keptText(rc, hash); ok {
		return text, true
	}
	match := func(doc string) bool {
		text, err := findSection([]string{doc}, heading, false)
		if err != nil || hashText(text) != hash {
			return false
		}
		out, ok = text, true
		return true
	}
	if data, err := os.ReadFile(snapshotPath(rc)); err == nil && match(string(data)) {
		return out, true
	}
	backupFiles(rc, func(_, doc string) bool { return inDocument(doc, match) })
	return out, ok
}

// copiedText is the section of the given heading in a file made from template:
// it ends at the next section, or where the template's own next line begins.
// ok is false when that cannot be told for sure.
func copiedText(template, file, heading string) (string, bool) {
	lines := splitLines(file)
	var found []section
	for _, s := range parseSections(lines) {
		if s.heading == heading {
			found = append(found, s)
		}
	}
	tpl := strings.Split(lf(template), "\n")
	at := slices.IndexFunc(tpl, func(l string) bool {
		m := placeholderRe.FindStringSubmatch(l)
		return m != nil && strings.TrimSpace(m[2]) == heading
	})
	if len(found) != 1 || at < 0 {
		return "", false
	}
	start, end := found[0].start, found[0].endFull
	if strings.Contains(tpl[at], "upstream-own:") {
		end = found[0].endOwn
	}
	if next := slices.IndexFunc(tpl[at+1:], func(l string) bool { return strings.TrimSpace(l) != "" }); next >= 0 {
		anchor := tpl[at+1+next]
		isAnchor := func(l string) bool { return l == anchor }
		if m := placeholderRe.FindStringSubmatch(anchor); m != nil {
			want := strings.TrimSpace(m[2])
			isAnchor = func(l string) bool {
				h := headingRe.FindStringSubmatch(l)
				return h != nil && h[2] == want
			}
		}
		i := slices.IndexFunc(lines[start+1:], isAnchor)
		if i < 0 {
			return "", false
		}
		end = min(end, start+1+i)
	}
	for end > start+1 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return strings.Join(lines[start:end], "\n") + "\n", true
}

// recoverCopied finds the last text of a copied part gentle-ai no longer has:
// among the kept texts, in the rules file it was copied into, or in backups.
func recoverCopied(rc agents.RuleCtx, nr *NativeReview, template string, c copyLine) (out string, ok bool) {
	if text, ok := keptText(rc, readImported(rc)[copyKey(c.heading, c.own)]); ok {
		return text, true
	}
	if data, err := os.ReadFile(nr.Target); err == nil {
		if text, ok := copiedText(template, string(data), c.heading); ok {
			return text, true
		}
	}
	backupFiles(rc, func(path, doc string) bool {
		if path == nr.Target {
			out, ok = copiedText(template, doc, c.heading)
			return ok
		}
		return inDocument(doc, func(d string) bool {
			text, err := findSection([]string{d}, c.heading, c.own)
			if err != nil {
				return false
			}
			out, ok = text, true
			return true
		})
	})
	return out, ok
}

// received reports evidence that gentle-ai once sent this profile the part: what
// a sync kept of it, or a backup that holds it in the block the settings name.
// A file with the user's wording of an adapted part is no evidence: kunshi
// writes it with or without gentle-ai's text.
func received(rc agents.RuleCtx, nr *NativeReview, heading, recorded string) (ok bool) {
	imported := readImported(rc)
	for _, key := range []string{adaptedKey(heading), copyKey(heading, false), copyKey(heading, true)} {
		if _, had := imported[key]; had {
			return true
		}
	}
	if _, kept := keptText(rc, recorded); kept && recorded != goneHash {
		return true
	}
	backupFiles(rc, func(_, doc string) bool {
		nodes, err := markers.Parse(doc)
		if err != nil {
			return false
		}
		block, found := markers.Find(nodes, nr.SourceBlock)
		if found {
			_, err := findSection([]string{block.Inner()}, heading, false)
			ok = err == nil
		}
		return ok
	})
	return ok
}
