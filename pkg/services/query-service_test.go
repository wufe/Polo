package services

import "testing"

// Regression: matching iterated over a map, so "feature" or "feature/x" won at random (K8)
func TestLongestCheckoutMatch(t *testing.T) {
	checkouts := []string{"feature", "feature/x", "origin/feature/x", "main", "v1.0"}
	cases := []struct {
		input     string
		trimSlash bool
		checkout  string
		rest      string
		found     bool
	}{
		{"feature/x/page", true, "feature/x", "page", true},
		{"feature/x", true, "feature/x", "", true},
		{"feature/y", true, "feature", "y", true},
		{"feature", true, "feature", "", true},
		{"main/a/b?c=d", true, "main", "a/b?c=d", true},
		{"origin/feature/x/z", true, "origin/feature/x", "z", true},
		// The checkout must end at a "/": "feature-2" is not "feature"
		{"feature-2/page", false, "", "", false},
		{"feature/x/page", false, "feature/x", "/page", true},
		{"unknown", true, "", "", false},
		{"", true, "", "", false},
	}
	for _, c := range cases {
		for i := 0; i < 20; i++ { // order of the candidates must not matter
			shuffled := append([]string(nil), checkouts...)
			for j := range shuffled {
				k := (j*7 + i) % len(shuffled)
				shuffled[j], shuffled[k] = shuffled[k], shuffled[j]
			}
			checkout, rest, found := longestCheckoutMatch(c.input, shuffled, c.trimSlash)
			if checkout != c.checkout || rest != c.rest || found != c.found {
				t.Fatalf("longestCheckoutMatch(%q) = %q, %q, %v; want %q, %q, %v", c.input, checkout, rest, found, c.checkout, c.rest, c.found)
			}
		}
	}
}
