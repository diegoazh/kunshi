package cli

import (
	"context"
	"runtime/debug"
	"strings"
	"testing"
)

func info(version string, settings ...string) func() (*debug.BuildInfo, bool) {
	return func() (*debug.BuildInfo, bool) {
		bi := &debug.BuildInfo{Main: debug.Module{Version: version}}
		for i := 0; i+1 < len(settings); i += 2 {
			bi.Settings = append(bi.Settings, debug.BuildSetting{Key: settings[i], Value: settings[i+1]})
		}
		return bi, true
	}
}

func TestVersionString(t *testing.T) {
	rev := "2bd4c5c0123456789abcdef0123456789abcdef0"
	cases := []struct {
		name     string
		override string
		read     func() (*debug.BuildInfo, bool)
		want     string
	}{
		{"release build flag wins", "1.2.3", info("v9.9.9"), "1.2.3"},
		{"module version from go install", "", info("v1.4.0"), "v1.4.0"},
		{"devel with revision", "", info("(devel)", "vcs.revision", rev, "vcs.modified", "false"), "devel (2bd4c5c)"},
		{"devel with dirty revision", "", info("(devel)", "vcs.revision", rev, "vcs.modified", "true"), "devel (2bd4c5c-dirty)"},
		{"empty module version", "", info("", "vcs.revision", rev), "devel (2bd4c5c)"},
		{"short revision kept whole", "", info("(devel)", "vcs.revision", "abc"), "devel (abc)"},
		{"pseudo version is not a release", "", info("v0.0.0-20261217101010-2bd4c5c01234", "vcs.revision", rev), "devel (2bd4c5c)"},
		{"pseudo version after a tag", "", info("v1.4.1-0.20261217101010-2bd4c5c01234", "vcs.revision", rev), "devel (2bd4c5c)"},
		{"pseudo version after a prerelease", "", info("v1.4.0-rc.1.0.20261217101010-2bd4c5c01234", "vcs.revision", rev), "devel (2bd4c5c)"},
		{"pseudo version after a numeric prerelease", "", info("v1.4.0-beta.0.20261217101010-2bd4c5c01234", "vcs.revision", rev), "devel (2bd4c5c)"},
		{"pseudo version incompatible", "", info("v2.0.1-0.20261217101010-2bd4c5c01234+incompatible", "vcs.revision", rev), "devel (2bd4c5c)"},
		{"pseudo version dirty", "", info("v1.4.1-0.20261217101010-2bd4c5c01234+dirty", "vcs.revision", rev, "vcs.modified", "true"), "devel (2bd4c5c-dirty)"},
		{"prerelease tag is a release", "", info("v1.4.0-rc.1"), "v1.4.0-rc.1"},
		{"incompatible tag is a release", "", info("v2.0.0+incompatible"), "v2.0.0+incompatible"},
		{"dirty module version is not a release", "", info("v1.4.0+dirty", "vcs.revision", rev, "vcs.modified", "true"), "devel (2bd4c5c-dirty)"},
		{"no revision", "", info("(devel)"), "devel"},
		{"no build info", "", func() (*debug.BuildInfo, bool) { return nil, false }, "devel"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := versionString(tc.override, tc.read); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestVersionCommandNeedsNoConfigAndPrintsOneLine(t *testing.T) {
	old := readBuildInfo
	readBuildInfo = info("v1.4.0")
	defer func() { readBuildInfo = old }()
	for _, arg := range []string{"version", "--version", "-v"} {
		var out, errw strings.Builder
		code := Run(context.Background(), []string{arg}, Runtime{}, &out, &errw)
		if code != ExitOK || out.String() != "kunshi v1.4.0\n" || errw.String() != "" {
			t.Errorf("%s: code=%d out=%q err=%q", arg, code, out.String(), errw.String())
		}
	}
}

func TestUsageListsVersionAndHelpCommandsOnly(t *testing.T) {
	u := usage()
	for _, w := range []string{"kunshi version", "kunshi help", "add -h to a command"} {
		if !strings.Contains(u, w) {
			t.Errorf("usage does not mention %q", w)
		}
	}
	for _, w := range []string{"--version", " -v", "--help"} {
		if strings.Contains(u, w) {
			t.Errorf("usage documents the habit alias %q", w)
		}
	}
}

func TestHelpAliasesAreAcceptedButNotDocumented(t *testing.T) {
	for _, arg := range []string{"help", "--help", "-h"} {
		var out, errw strings.Builder
		code := Run(context.Background(), []string{arg}, Runtime{}, &out, &errw)
		if code != ExitOK || out.String() != usage() || errw.String() != "" {
			t.Errorf("%s: code=%d err=%q", arg, code, errw.String())
		}
	}
}

func TestVersionRejectsExtraArguments(t *testing.T) {
	old := readBuildInfo
	readBuildInfo = info("v1.4.0")
	defer func() { readBuildInfo = old }()
	for _, args := range [][]string{{"version", "extra"}, {"--version", "--config", "x"}, {"-v", "x"}} {
		var out, errw strings.Builder
		code := Run(context.Background(), args, Runtime{}, &out, &errw)
		want := args[0] + ": unexpected argument " + `"` + args[1] + `"` + "\n"
		if code != ExitError || out.String() != "" || errw.String() != want {
			t.Errorf("%v: code=%d out=%q err=%q want err %q", args, code, out.String(), errw.String(), want)
		}
	}
}
