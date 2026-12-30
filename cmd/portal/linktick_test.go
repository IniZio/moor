package main

import (
	"testing"
	"time"
)

func TestTheLinkTickTakesAFlagOrItsVariableAndRefusesWhatIsNotAPositiveDuration(t *testing.T) {
	t.Parallel()
	if c, err := parseConfig(nil, env(goodEnv())); err != nil || c.linkTick != 0 {
		t.Fatalf("default link tick = %v, %v, want zero, which the controller takes as its own default", c.linkTick, err)
	}
	e := goodEnv()
	e["PORTAL_LINK_TICK"] = "250ms"
	if c, err := parseConfig(nil, env(e)); err != nil || c.linkTick != 250*time.Millisecond {
		t.Fatalf("link tick from the variable = %v, %v", c.linkTick, err)
	}
	if c, err := parseConfig([]string{"-link-tick", "1s"}, env(e)); err != nil || c.linkTick != time.Second {
		t.Fatalf("link tick from the flag = %v, %v", c.linkTick, err)
	}
	for _, bad := range []string{"0", "-1s", "soon"} {
		if _, err := parseConfig([]string{"-link-tick", bad}, env(goodEnv())); err == nil {
			t.Errorf("link tick %q was accepted", bad)
		}
	}
}
