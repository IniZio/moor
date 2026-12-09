package main

import "testing"

func TestTheKeptEndedTaskCapDefaultsTo20AndTakesAFlagOrItsVariable(t *testing.T) {
	t.Parallel()
	c, err := parseConfig(nil, env(goodEnv()))
	if err != nil || c.keepEnded != 20 {
		t.Fatalf("default cap = %v, %v", c.keepEnded, err)
	}
	e := goodEnv()
	e["PORTAL_KEEP_ENDED"] = "7"
	if c, err = parseConfig(nil, env(e)); err != nil || c.keepEnded != 7 {
		t.Fatalf("cap from the variable = %v, %v", c.keepEnded, err)
	}
	if c, err = parseConfig([]string{"-keep-ended", "3"}, env(e)); err != nil || c.keepEnded != 3 {
		t.Fatalf("cap from the flag = %v, %v", c.keepEnded, err)
	}
}

func TestAKeptEndedTaskCapThatIsNotAboveZeroIsRefused(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"0", "-1", "many", "2.5"} {
		if _, err := parseConfig([]string{"-keep-ended", bad}, env(goodEnv())); err == nil {
			t.Errorf("cap %q was accepted", bad)
		}
	}
}
