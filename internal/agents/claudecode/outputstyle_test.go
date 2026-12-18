package claudecode

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/diegoazh/kunshi/internal/testutil"
)

func write(t *testing.T, dir, name, content string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil { // explicit: the umask may have removed bits
		t.Fatal(err)
	}
	return p
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSetOutputStyleReplacesPreservingEverythingElse(t *testing.T) {
	in := "{\n  \"permissions\": {\"allow\": [\"Bash(ls:*)\"]},\n  \"outputStyle\": \"Old\",\n  \"enabledPlugins\": {\"engram@engram\": true}\n}\n"
	p := write(t, t.TempDir(), "settings.json", in, 0o640)
	changed, err := SetOutputStyle(p, "Concise")
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	want := "{\n  \"permissions\": {\"allow\": [\"Bash(ls:*)\"]},\n  \"outputStyle\": \"Concise\",\n  \"enabledPlugins\": {\"engram@engram\": true}\n}\n"
	if got := read(t, p); got != want {
		t.Fatalf("got:\n%s", got)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != testutil.Perm(0o640) {
		t.Errorf("mode changed to %v", st.Mode())
	}
}

func TestSetOutputStyleAddsMissingKey(t *testing.T) {
	p := write(t, t.TempDir(), "settings.json", "{\n  \"a\": 1\n}\n", 0o600)
	if changed, err := SetOutputStyle(p, "Neutral"); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if got := read(t, p); got != "{\n  \"a\": 1,\n  \"outputStyle\": \"Neutral\"\n}\n" {
		t.Fatalf("got:\n%s", got)
	}
}

func TestSetOutputStyleNoopWhenAlreadySet(t *testing.T) {
	in := "{\"outputStyle\": \"Neutral\"}"
	p := write(t, t.TempDir(), "settings.json", in, 0o600)
	changed, err := SetOutputStyle(p, "Neutral")
	if err != nil || changed || read(t, p) != in {
		t.Fatalf("changed=%v err=%v content=%q", changed, err, read(t, p))
	}
}

func TestSetOutputStyleCreatesMissingFileAndEscapesLiterally(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	if changed, err := SetOutputStyle(p, "A <b> & \"c\""); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if got := read(t, p); got != "{\n  \"outputStyle\": \"A <b> & \\\"c\\\"\"\n}\n" {
		t.Fatalf("got %q", got)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != testutil.Perm(0o600) {
		t.Errorf("new file mode %v", st.Mode())
	}
}

func TestSetOutputStyleRejectsInvalidJSONWithoutWriting(t *testing.T) {
	in := "{\"a\": "
	p := write(t, t.TempDir(), "settings.json", in, 0o600)
	if _, err := SetOutputStyle(p, "X"); err == nil {
		t.Fatal("expected error")
	}
	if read(t, p) != in {
		t.Fatal("invalid file was modified")
	}
}

func TestPlanOutputStyleDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	p := write(t, dir, "settings.json", `{"outputStyle": "Old"}`, 0o600)
	out, changed, err := PlanOutputStyle(p, "New")
	if err != nil || !changed || string(out) != `{"outputStyle": "New"}` {
		t.Fatalf("out=%s changed=%v err=%v", out, changed, err)
	}
	if read(t, p) != `{"outputStyle": "Old"}` {
		t.Error("PlanOutputStyle must not write")
	}
	if _, changed, _ := PlanOutputStyle(p, "Old"); changed {
		t.Error("same value is not a change")
	}
	if out, changed, err := PlanOutputStyle(filepath.Join(dir, "missing.json"), "X"); err != nil || !changed || out == nil {
		t.Errorf("missing file: %s %v %v", out, changed, err)
	}
}
