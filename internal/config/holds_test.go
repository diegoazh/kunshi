package config

import "testing"

func TestHoldsComparesByMeaning(t *testing.T) {
	const before = `profiles:
  - name: a
    root: /a
    rules: {adapted: [{heading: One, hash: x}, {heading: Two, hash: y}], keep: [k]}
  - {name: b, root: /b}
`
	const after = `profiles:
  - name: a
    root: /a
    rules: {adapted: [{heading: One, hash: z}], keep: [k, new], text: [line], more: {on: true}}
  - {name: b, root: /b}
`
	for cur, want := range map[string]bool{
		before:             false,
		after:              true,
		"# mine\n" + after: true,
		// Renamed, reordered, and something else added.
		"profiles:\n  - {name: b, root: /b}\n  - {name: c, root: /c}\n  - name: renamed\n    root: /a\n    rules: {keep: [mine, new, k], adapted: [{hash: z, heading: One}], text: [line], more: {on: true}}\n": true,
		"profiles:\n  - {name: b, root: /b}\n": true, // the profile is gone
		"profiles: []\n":                       true, // so are all
		"profiles:\n  - {name: a, root: /a, rules: {adapted: [{heading: One, hash: z}, {heading: Two, hash: y}], keep: [k, new], text: [line], more: {on: true}}}\n": false,
		"profiles:\n  - {name: a, root: /a, rules: {adapted: [{heading: One, hash: z}], keep: [k], text: [line], more: {on: true}}}\n":                               false,
		"profiles:\n  - {name: a, root: /a, rules: {adapted: [{heading: One, hash: z}], keep: [k, new], text: [line]}}\n":                                            false,
		"not: [valid": false,
	} {
		if got := Holds([]byte(before), []byte(after), []byte(cur)); got != want {
			t.Errorf("%v want %v:\n%s", got, want, cur)
		}
	}
	// A key taken away must stay away, and a plain value must be the new one.
	if Holds([]byte("a: 1\nb: 2"), []byte("a: 3"), []byte("a: 3\nb: 2")) || !Holds([]byte("a: 1\nb: 2"), []byte("a: 3"), []byte("a: 3")) {
		t.Error("removed key")
	}
}
