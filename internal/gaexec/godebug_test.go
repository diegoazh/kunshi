package gaexec

import (
	"testing"
)

func TestMergeGodebug(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"", "winsymlink=0"},
		{"http2debug=1", "http2debug=1,winsymlink=0"},
		{"winsymlink=1", "winsymlink=0"},
		{"a=1, winsymlink=1 ,b=2", "a=1,b=2,winsymlink=0"},
		{"winsymlink=0,x=y", "x=y,winsymlink=0"},
		{",,", "winsymlink=0"},
	} {
		if got := mergeGodebug(tt.in); got != tt.want {
			t.Errorf("mergeGodebug(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestRunEnvSetsGodebugOnlyOnWindowsAndKeepsTheUsersValue(t *testing.T) {
	old := hostOS
	t.Cleanup(func() { hostOS = old })
	hostOS = "windows"
	got := envMap(Options{Home: "h", Environ: []string{"GODEBUG=x=1,winsymlink=1"}}.RunEnv())
	if got["GODEBUG"] != "x=1,winsymlink=0" {
		t.Errorf("windows GODEBUG=%q", got["GODEBUG"])
	}
	if got := envMap(Options{Home: "h"}.RunEnv()); got["GODEBUG"] != "winsymlink=0" {
		t.Errorf("windows without a user value: %q", got["GODEBUG"])
	}
	hostOS = "linux"
	if got := envMap(Options{Home: "h", Environ: []string{"GODEBUG=x=1"}}.RunEnv()); got["GODEBUG"] != "x=1" {
		t.Errorf("linux must keep the user's value untouched: %q", got["GODEBUG"])
	}
	if got := envMap(Options{Home: "h"}.RunEnv()); got["GODEBUG"] != "" {
		t.Errorf("linux must not set GODEBUG: %q", got["GODEBUG"])
	}
}
