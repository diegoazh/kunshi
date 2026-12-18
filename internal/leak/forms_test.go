package leak

import (
	"os"
	"path/filepath"
	"testing"
)

// A Windows temporary HOME shows up in files the way each format writes a
// backslash: raw, escaped in JSON and TOML basic strings, doubly escaped in a
// JSON string that holds JSON, or as forward slashes.
func TestScanFindsEveryWayAWindowsPathIsWritten(t *testing.T) {
	needle := `C:\Users\me\AppData\Local\Temp\kunshi-1\home`
	d := t.TempDir()
	for name, content := range map[string]string{
		"raw":      `path = 'C:\Users\me\AppData\Local\Temp\kunshi-1\home\.claude'`,
		"json":     `{"p":"C:\\Users\\me\\AppData\\Local\\Temp\\kunshi-1\\home\\.claude"}`,
		"toml":     `root = "C:\\Users\\me\\AppData\\Local\\Temp\\kunshi-1\\home"`,
		"nested":   `{"s":"{\"p\":\"C:\\\\Users\\\\me\\\\AppData\\\\Local\\\\Temp\\\\kunshi-1\\\\home\"}"}`,
		"forward":  `cwd: C:/Users/me/AppData/Local/Temp/kunshi-1/home/x`,
		"extended": `\\?\C:\Users\me\AppData\Local\Temp\kunshi-1\home`,
	} {
		p := filepath.Join(d, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := Scan([]string{p}, []string{needle})
		if err != nil || len(got) != 1 {
			t.Errorf("%s: leak not found (%v, %v)", name, got, err)
		}
	}
	clean := filepath.Join(d, "clean")
	os.WriteFile(clean, []byte(`C:\\Users\\me\\AppData\\Local\\Temp\\kunshi-2\\home`), 0o600)
	if got, _ := Scan([]string{clean}, []string{needle}); len(got) != 0 {
		t.Errorf("another temporary HOME is not a leak: %v", got)
	}
}

func TestScanIgnoresCaseOnlyWhereThePathsDo(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "f")
	os.WriteFile(p, []byte(`c:\users\ME\appdata\local\temp\KUNSHI-1\Home`), 0o600)
	needle := `C:\Users\me\AppData\Local\Temp\kunshi-1\home`
	for _, tt := range []struct {
		goos string
		want int
	}{{"windows", 1}, {"linux", 0}, {"darwin", 0}} {
		if got, _ := scan([]string{p}, []string{needle}, tt.goos); len(got) != tt.want {
			t.Errorf("%s: got %v, want %d match(es)", tt.goos, got, tt.want)
		}
	}
}

func TestFormsOfAPathWithoutBackslashesAreJustThePath(t *testing.T) {
	if got := forms("/tmp/gp-1/home", false); len(got) != 1 || got[0] != "/tmp/gp-1/home" {
		t.Errorf("%q", got)
	}
}
