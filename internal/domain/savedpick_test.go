package domain

import "testing"

var savedNames = []SpecName{"Regression check", "Regression check nightly", "PR evidence"}

func TestPickSavedTakesAWholeNameAtTheStartOnly(t *testing.T) {
	cases := []struct {
		name, text string
		pick       SpecName
		rest       string
		ok         bool
	}{
		{"the exact name alone", "Regression check", "Regression check", "", true},
		{"a name in another case", "regression CHECK", "Regression check", "", true},
		{"a name, a comma and the rest", "Regression check, only the login cases", "Regression check", "only the login cases", true},
		{"a name, a colon and the rest", "PR evidence: the cart page", "PR evidence", "the cart page", true},
		{"a name after spaces", "  Regression check now", "Regression check", "now", true},
		{"a name that goes on with letters is no name", "Regression checks are flaky", "", "", false},
		{"a name that goes on with digits is no name", "Regression check2", "", "", false},
		{"a name of which another is a prefix picks the longer", "Regression check nightly, please", "Regression check nightly", "please", true},
		{"the shorter name when the longer does not follow", "Regression check night shift", "Regression check", "night shift", true},
		{"a name later in the text is a prompt", "please run Regression check", "", "", false},
		{"no name is a prompt", "why does checkout fail on this branch?", "", "", false},
	}
	for _, c := range cases {
		pick, rest, ok := PickSaved(c.text, savedNames)
		if pick != c.pick || rest != c.rest || ok != c.ok {
			t.Errorf("%s: PickSaved(%q) = %q, %q, %v; want %q, %q, %v", c.name, c.text, pick, rest, ok, c.pick, c.rest, c.ok)
		}
	}
}
