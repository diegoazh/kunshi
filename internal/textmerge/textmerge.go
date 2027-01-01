// Package textmerge compares and merges short texts line by line. It never
// guesses: two changes that touch the same or neighbouring lines do not merge.
package textmerge

import "slices"

// maxCells bounds the comparison table; larger texts are treated as entirely
// different.
const maxCells = 4_000_000

// hunk replaces base[start:end] with lines.
type hunk struct {
	start, end int
	lines      []string
}

// hunks lists the changes that turn a into b, in order, from their longest
// common subsequence. ok is false when the texts are too large to compare.
func hunks(a, b []string) (out []hunk, ok bool) {
	n, m := len(a), len(b)
	if n*m > maxCells {
		return []hunk{{0, n, b}}, false
	}
	// common[i][j] is the length of the common subsequence of a[i:] and b[j:].
	common := make([][]int, n+1)
	for i := range common {
		common[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	i, j, fromI, fromJ := 0, 0, 0, 0
	flush := func() {
		if i > fromI || j > fromJ {
			out = append(out, hunk{fromI, i, b[fromJ:j]})
		}
	}
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			flush()
			i, j = i+1, j+1
			fromI, fromJ = i, j
		case common[i+1][j] >= common[i][j+1]:
			i++
		default:
			j++
		}
	}
	i, j = n, m
	flush()
	return out, true
}

// Diff returns the lines of a and b marked "  " (both), "- " (only a) and "+ "
// (only b).
func Diff(a, b []string) []string {
	var out []string
	add := func(mark string, lines []string) {
		for _, l := range lines {
			out = append(out, mark+l)
		}
	}
	h, _ := hunks(a, b)
	at := 0
	for _, x := range h {
		add("  ", a[at:x.start])
		add("- ", a[x.start:x.end])
		add("+ ", x.lines)
		at = x.end
	}
	add("  ", a[at:])
	return out
}

// Merge applies to base both the changes made in ours and those made in theirs.
// ok is false when a change of one touches a different change of the other.
func Merge(base, ours, theirs []string) ([]string, bool) {
	mine, ok1 := hunks(base, ours)
	theirHunks, ok2 := hunks(base, theirs)
	if !ok1 || !ok2 {
		return nil, false
	}
	all := slices.Clone(mine)
	for _, t := range theirHunks {
		same := false
		for _, o := range mine {
			if o.start == t.start && o.end == t.end && slices.Equal(o.lines, t.lines) {
				same = true
				break
			}
			// Touching counts: the order of the two would be a guess.
			if t.start <= o.end && o.start <= t.end {
				return nil, false
			}
		}
		if !same {
			all = append(all, t)
		}
	}
	slices.SortFunc(all, func(a, b hunk) int { return a.start - b.start })
	var out []string
	at := 0
	for _, h := range all {
		out = append(out, base[at:h.start]...)
		out = append(out, h.lines...)
		at = h.end
	}
	return append(out, base[at:]...), true
}
