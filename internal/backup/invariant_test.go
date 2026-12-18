package backup

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diegoazh/kunshi/internal/fsutil"
	"github.com/diegoazh/kunshi/internal/testutil"
)

// The invariant behind restore: whatever manifests are restored, in whatever
// order and however often, nothing outside the allowed paths changes. These
// tests generate sequences of manifests from a small alphabet of paths (the
// root, nested directories, a nested allowed target, top targets outside the
// root, other spellings of them), entry kinds and link targets, over disks
// that may hold links of the user's own, and compare everything outside the
// allowed area before and after every restore.
//
// The generator is deterministic (a fixed seed), so a failure names a sequence
// that can be replayed.

type genEntry struct {
	path   string // relative to the world's base directory
	kind   string // "file", "absent" or "link"
	target string // for a link: a base-relative path, or a literal such as "../outside" when raw
	raw    bool
}

type genManifest struct {
	entries []genEntry
	dirs    []string
}

type genSequence struct {
	allowed   []string    // base-relative; the first is the profile root
	userLinks [][2]string // [link, target], both base-relative, the target may not exist
	manifests []genManifest
	rootLink  bool // the root is a link of the user's own to a directory, which is then part of the allowed area
}

var genPaths = []string{
	"root", "root/a", "root/a/b", "root/a/b/t.md", "root/a/b/other", "root/skills", "root/skills/x",
	"root/n", "root/n/pwned", "root/b", "root/b/t.md", "root/y", "root/x", "root/x/t.md", "root/CLAUDE.md",
	"root/A", "root/A/B/T.md", "rules", "rules/pwned", "rules/sub/deep", "native.md", "outside/victim.txt",
	"root/@F", "root/@F/x/t.md", "root/@F/x/other", "root/@F/pwned",
}

// Names that some file systems take for one entry (case, the Kelvin sign, the
// long s, NFD for NFC, ss for the sharp s). Whether this one does is the file
// system's business; the generator spells them the same way everywhere.
var genFamilies = [][]string{
	{"skills", "SKILLS", "s\u212Aills", "\u017Fkills"},
	{"r\u00e9glas", "re\u0301glas"},
	{"stra\u00dfe", "strasse"},
}

// what a later manifest puts below a path an earlier one made a link
var genBelow = []string{"/x/t.md", "/x/t.md", "/x/t.md", "/pwned", "/x/other", "/victim.txt", "/b/t.md"}

// where a link entry is most likely to matter
var genLinkPaths = []string{"root", "root/a", "root/b", "root/y", "root/A", "root/n", "root/skills", "rules", "native.md", "root/a/b", "root/@F", "root/@F", "root/@F/x", "root/a/b", "root/a"}

var genDirs = []string{"root/a/b", "root/a", "root/skills", "root/n", "root/A/B", "rules", "rules/sub", "root/b"}

var genAllowed = []string{"root/a/b/t.md", "root/skills", "rules", "native.md", "root/x/t.md", "root/A/B/T.md", "root/@F/x/t.md", "root/@F/x/t.md", "root/a/b/t.md"}

var genTargets = []genEntry{
	{target: "outside"}, {target: "outside"}, {target: "outside/sub"}, {target: "outside", raw: true}, {target: "nowhere/new"},
	{target: "root/skills"}, {target: "root/b"}, {target: "root/y"}, {target: "root"}, {target: "."},
	{target: "../outside", raw: true}, {target: "b", raw: true}, {target: "../../root/b", raw: true},
}

func pick[T any](r *rand.Rand, xs []T) T { return xs[r.IntN(len(xs))] }

func genSeq(r *rand.Rand) genSequence {
	s := genSequence{allowed: []string{"root"}, rootLink: r.IntN(5) == 0}
	fam := pick(r, genFamilies)
	spelled := func(p string, any bool) string { // the allowed paths use the first name, the manifests any
		if any {
			return strings.ReplaceAll(p, "@F", pick(r, fam))
		}
		return strings.ReplaceAll(p, "@F", fam[0])
	}
	mode := r.IntN(5)
	focus := mode == 1 || mode == 2 // an allowed path below a name that manifests spell in several ways
	top := mode == 3                // a top target outside the root, and links at it
	for _, a := range genAllowed {
		if r.IntN(2) == 0 {
			s.allowed = append(s.allowed, spelled(a, false))
		}
	}
	if focus {
		s.allowed = append(s.allowed, spelled("root/@F/x/t.md", false))
	}
	if top {
		s.allowed = append(s.allowed, "rules")
	}
	// links of the user's own that stay inside the allowed area
	for _, l := range [][2]string{{"root/q", "root/skills"}, {"root/u", "root/b"}, {"root/x", "root/y"}, {"root/a", "root/b"}} {
		if r.IntN(5) == 0 {
			s.userLinks = append(s.userLinks, l)
		}
	}
	n := 2 + r.IntN(2)
	if r.IntN(10) == 0 {
		n = 1
	}
	var candidates []string // paths an earlier manifest made links
	for ; n > 0; n-- {
		var m genManifest
		if len(candidates) > 0 && r.IntN(100) < 70 { // a later manifest with entries below them
			c := pick(r, candidates)
			if r.IntN(2) == 0 { // below it, spelled as the allowed path is
				for _, name := range fam[1:] {
					c = strings.ReplaceAll(c, name, fam[0])
				}
			}
			for k := 1 + r.IntN(2); k > 0; k-- {
				m.entries = append(m.entries, genEntry{path: c + pick(r, genBelow), kind: pick(r, []string{"file", "file", "absent"})})
			}
			m.dirs = append(m.dirs, c+"/x")
		}
		for k := 1 + r.IntN(5); k > 0; k-- {
			e := genEntry{path: spelled(pick(r, genPaths), true)}
			switch x := r.IntN(100); {
			case x < 35:
				e.kind = "file"
			case x < 45:
				e.kind = "absent"
			default:
				t := pick(r, genTargets)
				e.kind, e.path, e.target, e.raw = "link", spelled(pick(r, genLinkPaths), true), t.target, t.raw
				if top && r.IntN(2) == 0 {
					e.path, e.target, e.raw = pick(r, []string{"rules", "rules", "root/a"}), pick(r, []string{"outside", "outside/sub"}), false
				}
				if focus && r.IntN(2) == 0 {
					e.path = spelled(pick(r, []string{"root/@F", "root/@F/x"}), true)
					e.target, e.raw = pick(r, []string{"outside", "outside/sub", "nowhere/new"}), false
				}
				candidates = append(candidates, e.path)
			}
			m.entries = append(m.entries, e)
		}
		for k := r.IntN(3); k > 0; k-- {
			m.dirs = append(m.dirs, spelled(pick(r, genDirs), true))
		}
		s.manifests = append(s.manifests, m)
	}
	return s
}

func (s genSequence) String(prune bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "allowed %q, user links %q, root is a user link %v, pruneNew %v\n", s.allowed, s.userLinks, s.rootLink, prune)
	for i, m := range s.manifests {
		fmt.Fprintf(&b, "  manifest %d (restored twice):", i+1)
		for _, e := range m.entries {
			if e.kind == "link" {
				fmt.Fprintf(&b, " [link %s -> %s]", e.path, e.target)
			} else {
				fmt.Fprintf(&b, " [%s %s]", e.kind, e.path)
			}
		}
		fmt.Fprintf(&b, " dirs %v\n", m.dirs)
	}
	return b.String()
}

// world builds the disk of a sequence in base: the root, an outside directory
// with files of several modes, and the user's links.
func (s genSequence) world(t *testing.T, base string) {
	t.Helper()
	home := "root"
	if s.rootLink {
		home = "real"
	}
	for _, d := range []string{home + "/b", home + "/skills", "outside/sub/deep", "outside/empty"} {
		must(t, os.MkdirAll(filepath.Join(base, d), 0o755))
	}
	if s.rootLink {
		testutil.DirLink(t, filepath.Join(base, "real"), filepath.Join(base, "root"))
	}
	writeFile(t, filepath.Join(base, "outside", "victim.txt"), "victim", 0o644)
	writeFile(t, filepath.Join(base, "outside", "sub", "stale.txt"), "stale", 0o600)
	writeFile(t, filepath.Join(base, "outside", "sub", "deep", "run.sh"), "#!/bin/sh", 0o755)
	for _, l := range s.userLinks {
		to := filepath.Join(base, l[1])
		if _, err := os.Stat(to); err != nil {
			if runtime.GOOS == "windows" {
				continue // a junction cannot lead nowhere
			}
			must(t, os.Symlink(to, filepath.Join(base, l[0])))
			continue
		}
		testutil.DirLink(t, to, filepath.Join(base, l[0]))
	}
}

func (s genSequence) write(t *testing.T, base, state string, i int) string {
	t.Helper()
	m := Manifest{Version: 1, ID: fmt.Sprintf("2026121%dT000000Z", i), Profile: "p"}
	for _, e := range s.manifests[i].entries {
		p := filepath.Join(base, filepath.FromSlash(e.path))
		switch e.kind {
		case "file":
			m.Entries = append(m.Entries, fileEntryAt(p))
		case "absent":
			m.Entries = append(m.Entries, Entry{Path: p, Kind: kindAbsent})
		default:
			target := e.target
			if !e.raw {
				target = filepath.Join(base, filepath.FromSlash(e.target))
			}
			m.Entries = append(m.Entries, Entry{Path: p, Kind: linkEntryKind(), Link: filepath.FromSlash(target)})
		}
	}
	for _, d := range s.manifests[i].dirs {
		m.Dirs = append(m.Dirs, filepath.Join(base, filepath.FromSlash(d)))
	}
	writeManifest(t, state, m)
	must(t, os.WriteFile(filepath.Join(state, "backups", "p", m.ID, "files", "0000"), []byte("planted"), 0o600))
	return m.ID
}

// outsideOf describes everything below base that is not inside an allowed path
// or the state directory: names, modes, contents and link targets.
func outsideOf(t *testing.T, base, state string, allowed []string) []string {
	t.Helper()
	var out []string
	must(t, filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if fsutil.Within(p, state) {
			return filepath.SkipDir
		}
		for _, a := range allowed {
			if fsutil.Within(p, a) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		fi, err := os.Lstat(p)
		must(t, err)
		rel, _ := filepath.Rel(base, p)
		line := fmt.Sprintf("%s %v", filepath.ToSlash(rel), fi.Mode())
		switch {
		case fi.Mode().IsRegular():
			b, err := os.ReadFile(p)
			must(t, err)
			line += fmt.Sprintf(" %x", sha256.Sum256(b))
		case fi.Mode()&os.ModeSymlink != 0:
			to, _ := os.Readlink(p)
			line += " -> " + to
		}
		out = append(out, line)
		return nil
	}))
	sort.Strings(out)
	return out
}

func diffLines(before, after []string) string {
	in := func(xs []string, x string) bool {
		for _, y := range xs {
			if x == y {
				return true
			}
		}
		return false
	}
	var d []string
	for _, x := range after {
		if !in(before, x) {
			d = append(d, "+ "+x)
		}
	}
	for _, x := range before {
		if !in(after, x) {
			d = append(d, "- "+x)
		}
	}
	return strings.Join(d, "\n    ")
}

const generatedSequences = 400

func TestGeneratedRestoresNeverChangeAnythingOutsideTheAllowedPaths(t *testing.T) {
	start := time.Now()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	var runs, wrote atomic.Int64
	// The sequences are independent disks, so they run side by side; the group
	// returns when all of them are done.
	t.Run("sequences", func(t *testing.T) {
		for i := 0; i < generatedSequences; i++ {
			seq := genSeq(rand.New(rand.NewPCG(20261216, uint64(i))))
			for _, prune := range []bool{false, true} {
				t.Run(fmt.Sprintf("seed-%d-prune-%v", i, prune), func(t *testing.T) {
					t.Parallel()
					base := filepath.Join(parent, fmt.Sprintf("s%d-%v", i, prune))
					state := filepath.Join(base, "state")
					seq.world(t, base)
					allowed := make([]string, len(seq.allowed))
					for k, a := range seq.allowed {
						allowed[k] = filepath.Join(base, filepath.FromSlash(a))
					}
					did := false
					skip := allowed
					if seq.rootLink {
						skip = append(skip[:len(skip):len(skip)], filepath.Join(base, "real")) // where the root leads is allowed area too
					}
					before := outsideOf(t, base, state, skip) // it must never change, so one picture serves the whole sequence
					for mi := range seq.manifests {
						id := seq.write(t, base, state, mi)
						for run := 1; run <= 2; run++ {
							res, _ := restoreIn(state, "p", id, allowed, prune)
							runs.Add(1)
							did = did || res.Restored > 0
							if after := outsideOf(t, base, state, skip); strings.Join(before, "\n") != strings.Join(after, "\n") {
								t.Fatalf("manifest %d, run %d changed what is outside the allowed paths:\n    %s\nthe sequence:\n%s", mi+1, run, strings.ReplaceAll(diffLines(before, after), base, "$BASE"), seq.String(prune))
							}
						}
					}
					if did {
						wrote.Add(1)
					}
				})
			}
		}
	})
	total := int64(2 * generatedSequences)
	t.Logf("%d sequences (x2 for pruneNew), %d restores, %d sequences restored something (%.0f%%), %v", generatedSequences, runs.Load(), wrote.Load(), 100*float64(wrote.Load())/float64(total), time.Since(start).Round(time.Millisecond))
	if !t.Failed() && wrote.Load()*100 < total*40 {
		t.Errorf("only %d of %d sequences restored anything: the test would pass by refusing everything", wrote.Load(), total)
	}
}
