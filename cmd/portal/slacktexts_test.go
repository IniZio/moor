package main

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// The reason the portal's own link to Slack keeps reaches the Connections page: with no app-level token the front keeps
// why, and the page keeps that sentence off an organisation that never set the secret, with the row still there.
func TestTheReasonThePortalKeepsForSlackIsOnTheConnectionsPage(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	const reason = "Slack is not connected: there is no app-level token"
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, _, err := a.store().SurfaceLink(context.Background(), "slack")
		if err != nil {
			t.Fatal(err)
		}
		if got == reason {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the portal kept %q for Slack, want %q", got, reason)
		}
		time.Sleep(20 * time.Millisecond)
	}
	r := a.do(get("Mia", "/settings/connections"))
	r.has(t, http.StatusOK, `data-key="slack-app/value"`, "Not set")
	r.lacks(t, reason, "Slack is not connected")
}
