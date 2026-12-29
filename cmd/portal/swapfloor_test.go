package main

import "testing"

func TestTheSwapFloorDefaultsToSixGiBAndTakesAFlagOrItsVariable(t *testing.T) {
	t.Parallel()
	c, err := parseConfig(nil, env(goodEnv()))
	if err != nil || c.swapFloor != 6 {
		t.Fatalf("default swap floor = %v, %v", c.swapFloor, err)
	}
	e := goodEnv()
	e["PORTAL_SWAP_FLOOR"] = "0"
	if c, err = parseConfig(nil, env(e)); err != nil || c.swapFloor != 0 {
		t.Fatalf("swap floor from the variable = %v, %v", c.swapFloor, err)
	}
	if c, err = parseConfig([]string{"-swap-floor", "2"}, env(e)); err != nil || c.swapFloor != 2 {
		t.Fatalf("swap floor from the flag = %v, %v", c.swapFloor, err)
	}
}

func TestASwapFloorThatIsNotAWholeNumberOfZeroOrMoreIsRefused(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"-1", "1.5", "six"} {
		if _, err := parseConfig([]string{"-swap-floor", bad}, env(goodEnv())); err == nil {
			t.Errorf("swap floor %q was accepted", bad)
		}
	}
}
