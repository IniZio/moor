package main

import (
	"testing"

	"github.com/IniZio/moor/internal/inbound"
)

// The wait outlasts the longest claim a dead decider leaves, with passes to spare, so a line steers only once no claim
// taken before it was kept can still hold the question.
func TestALineWaitsOutTheLongestClaim(t *testing.T) {
	t.Parallel()
	if inbound.ClaimWait < decideLease+3*slackReadEvery {
		t.Errorf("ClaimWait %s, want at least the claim's lease %s and three passes of %s", inbound.ClaimWait, decideLease, slackReadEvery)
	}
}
