package safetext

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestCleanNeutralisesControlAndBidiCharactersAndKeepsEverythingElse(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain text", "profile work: ok", "profile work: ok"},
		{"our own line breaks and tabs", "a\n\tb\n", "a\n\tb\n"},
		{"escape starts a sequence", "x\x1b[2Jy", `x\x1b[2Jy`},
		{"OSC title with bell", "\x1b]0;pwned\x07", `\x1b]0;pwned\x07`},
		{"OSC 52 clipboard with ST", "\x1b]52;c;ZXZpbA==\x1b\\", `\x1b]52;c;ZXZpbA==\x1b\`},
		{"carriage return would overwrite the line", "ok\rFAILED", `ok\x0dFAILED`},
		{"backspace, NUL, DEL", "a\bb\x00c\x7fd", `a\x08b\x00c\x7fd`},
		{"C1 CSI as a character", "a\u009b2Jb", `a\u009b2Jb`},
		{"C1 NEL", "a\u0085b", `a\u0085b`},
		{"right-to-left override", "file\u202egpj.exe", `file\u202egpj.exe`},
		{"isolates and marks", "\u2066x\u2069\u200e\u200f\u061c", `\u2066x\u2069\u200e\u200f\u061c`},
		{"line and paragraph separators", "a\u2028b\u2029c", `a\u2028b\u2029c`},
		{"invalid UTF-8 byte", "a\xffb", `a\xffb`},
		{"non-ASCII text", "perfil-日本語-ñandú-😀", "perfil-日本語-ñandú-😀"},
		{"windows path with backslashes", `C:\Users\me\.claude-work\CLAUDE.md`, `C:\Users\me\.claude-work\CLAUDE.md`},
		{"UNC path", `\\server\share\dir`, `\\server\share\dir`},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Clean(tc.in)
			if got != tc.want {
				t.Errorf("Clean(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if strings.ContainsAny(got, "\x1b\x07\r\x00\x7f\u009b\u202e") {
				t.Errorf("a dangerous character survived: %q", got)
			}
		})
	}
}

func TestWriterCleansWhatIsWrittenAndReportsTheCallersLength(t *testing.T) {
	var out bytes.Buffer
	w := Writer(&out)
	in := "ok \x1b]0;t\x07\n"
	n, err := w.Write([]byte(in))
	if err != nil || n != len(in) {
		t.Fatalf("n=%d err=%v, want %d", n, err, len(in))
	}
	if got, want := out.String(), "ok \\x1b]0;t\\x07\n"; got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
}

type failing struct{}

func (failing) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestWriterPassesTheUnderlyingError(t *testing.T) {
	if _, err := Writer(failing{}).Write([]byte("x")); err == nil || err.Error() != "disk full" {
		t.Errorf("err=%v", err)
	}
}
