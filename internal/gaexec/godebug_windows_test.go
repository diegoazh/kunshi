//go:build windows

package gaexec

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diegoazh/kunshi/internal/link"
)

// gentle-ai fails on paths below a junction unless its Go runtime keeps the
// pre-1.23 view of junctions. The child must see the junction as a symlink.
func TestRunChildSeesAJunctionAsASymlink(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	d := t.TempDir()
	target := filepath.Join(d, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	j := filepath.Join(d, "j")
	if err := link.Dir(target, j); err != nil {
		t.Fatal(err)
	}
	out, err := Run(context.Background(), Options{Bin: exe, Home: d,
		Environ: helperEnviron("lstatmode", "HELPER_PATH="+j, "GODEBUG=http2debug=0")})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "symlink: true") || !strings.Contains(out, "winsymlink=0") || !strings.Contains(out, "http2debug=0") {
		t.Errorf("the child must run with winsymlink=0 merged into the user's GODEBUG:\n%s", out)
	}
}
