// Package safetext neutralises text that comes from outside this tool before
// it reaches a terminal. File names, link targets, gentle-ai output and error
// text can carry ESC, OSC and other control characters that a terminal
// executes (change the title, move the cursor, write the clipboard, hide or
// reorder what the user reads). Everything the command line prints goes
// through one writer, so no call site has to remember.
package safetext

import (
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Clean returns s with every character that could act on a terminal replaced
// by a visible escape: C0 and C1 controls (ESC, BEL, CR, NUL, DEL, U+0085,
// U+009B, ...), Unicode bidirectional controls and line or paragraph
// separators, and bytes that are not valid UTF-8. Line feeds and tabs are
// kept: they are this tool's own layout. Printable text, including non-ASCII
// text and Windows backslashes, is returned unchanged.
func Clean(s string) string {
	if !needsCleaning(s) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size <= 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case keep(r):
			b.WriteString(s[i : i+size])
		case r < 0x80:
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
		i += size
	}
	return b.String()
}

func needsCleaning(s string) bool {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if (r == utf8.RuneError && size <= 1) || !keep(r) {
			return true
		}
		i += size
	}
	return false
}

// keep reports whether r may be printed as it is.
func keep(r rune) bool {
	switch {
	case r == '\n' || r == '\t':
		return true
	case unicode.IsControl(r): // C0, DEL and C1
		return false
	case r == 0x061C, r == 0x200E, r == 0x200F, // Arabic letter mark, LRM, RLM
		r >= 0x202A && r <= 0x202E, // embeddings and overrides
		r >= 0x2066 && r <= 0x2069, // isolates
		r == 0x2028, r == 0x2029:   // line and paragraph separators
		return false
	}
	return true
}

type writer struct{ w io.Writer }

// Writer returns a writer that cleans everything written to w. Each Write must
// hold whole characters, which fmt's Fprint functions guarantee. It reports the
// length of the caller's data, not of the cleaned data, so io.Writer's contract
// holds.
func Writer(w io.Writer) io.Writer { return writer{w} }

func (s writer) Write(p []byte) (int, error) {
	if _, err := io.WriteString(s.w, Clean(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}
