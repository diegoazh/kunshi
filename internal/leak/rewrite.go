package leak

import (
	"runtime"
	"slices"
	"strings"
)

// Link is a directory below the temporary HOME that stands for another one: the
// link to the profile root.
type Link struct {
	Rel string // slash path relative to the temporary HOME, e.g. ".claude"
	To  string // what it stands for
}

// Rewrite replaces every temporary HOME in data with the real paths, in each
// spelling Scan looks for: a linked directory becomes what it stands for, any
// other temporary HOME path becomes home. temps holds the spellings of the
// temporary HOME (as created and with links resolved). A replacement is written
// in the same spelling as the text it replaces.
func Rewrite(data []byte, temps []string, links []Link, home string) ([]byte, bool) {
	return rewrite(data, temps, links, home, runtime.GOOS)
}

type spelling struct {
	text  string
	style int // index in forms
}

func rewrite(data []byte, temps []string, links []Link, home, goos string) ([]byte, bool) {
	fold := goos == "windows"
	var needles []spelling
	for _, t := range temps {
		if t == "" {
			continue
		}
		for i, f := range forms(t, fold) {
			needles = append(needles, spelling{f, i})
		}
	}
	// Longest first: one spelling may be the tail of another (/var and /private/var).
	slices.SortFunc(needles, func(a, b spelling) int { return len(b.text) - len(a.text) })
	hay := string(data)
	if fold {
		hay = lowerASCII(hay)
	}
	var out []byte
	done := 0
	for i := 0; i < len(hay); {
		n, ok := matchAt(hay, i, needles)
		if !ok {
			i++
			continue
		}
		end, to := i+len(n.text), home
		for _, l := range links {
			rel := l.Rel
			if fold {
				rel = lowerASCII(rel)
			}
			if e, ok := matchRel(hay, end, rel); ok {
				end, to = e, l.To
				break
			}
		}
		out = append(append(out, data[done:i]...), inStyle(to, n.style)...)
		i, done = end, end
	}
	if done == 0 {
		return data, false
	}
	return append(out, data[done:]...), true
}

// matchAt returns the needle that stands at i as a whole path.
func matchAt(hay string, i int, needles []spelling) (spelling, bool) {
	for _, n := range needles {
		if strings.HasPrefix(hay[i:], n.text) && endsName(hay, i+len(n.text)) {
			return n, true
		}
	}
	return spelling{}, false
}

// separators are the ways a path separator is written, longest first.
var separators = []string{`\\\\`, `\\`, `\`, `/`}

// matchRel reports whether the components of rel follow at i, and where they end.
func matchRel(hay string, i int, rel string) (int, bool) {
	for _, part := range strings.Split(rel, "/") {
		sep := slices.IndexFunc(separators, func(s string) bool { return strings.HasPrefix(hay[i:], s) })
		if sep < 0 {
			return 0, false
		}
		i += len(separators[sep])
		if !strings.HasPrefix(hay[i:], part) {
			return 0, false
		}
		i += len(part)
	}
	return i, endsName(hay, i)
}

// endsName reports whether the path component that ends at i really ends there.
// A dot continues it only when more of a name follows, so the period of a
// sentence does not.
func endsName(hay string, i int) bool {
	if i >= len(hay) {
		return true
	}
	if hay[i] == '.' {
		return i+1 >= len(hay) || !nameByte(hay[i+1])
	}
	return !nameByte(hay[i])
}

func nameByte(c byte) bool {
	return c == '_' || c == '-' || c >= 0x80 || c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
}

// inStyle writes path the way forms writes its style-th spelling.
func inStyle(path string, style int) string {
	switch style {
	case 1:
		return strings.ReplaceAll(path, `\`, `\\`)
	case 2:
		return strings.ReplaceAll(path, `\`, `\\\\`)
	case 3:
		return strings.ReplaceAll(path, `\`, `/`)
	}
	return path
}

// lowerASCII lower-cases without changing any byte position.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
