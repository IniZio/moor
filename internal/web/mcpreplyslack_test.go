package web

import (
	"strings"
	"testing"
)

// The reply tool names both places a person may mention moor, and holds the agent to the public channel rule.
func TestTheReplyToolNamesBothSurfacesAndThePublicChannelRule(t *testing.T) {
	for _, want := range []string{"GitHub", "Slack", "Everyone in the channel reads this. Link outputs; do not paste code or secrets from a private repository."} {
		if !strings.Contains(replyDescription, want) {
			t.Errorf("the reply tool's description %q lacks %q", replyDescription, want)
		}
	}
}
