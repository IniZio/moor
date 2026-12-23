package proxy_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

func TestAPolicyReadAnsweredBeforeTheTaskEndedDoesNotOutliveTheEnd(t *testing.T) {
	g := newRig(t, policy(1), func(c *proxy.Config) { c.Poll = time.Hour })
	u := "http://" + localhost(g.plain) + "/"
	reached, release := make(chan struct{}), make(chan struct{})
	g.portal.mu.Lock()
	g.portal.policy = policy(2, rule("plain", localhost(g.plain), "*"))
	g.portal.hold = func() { close(reached); <-release }
	g.portal.mu.Unlock()
	read := make(chan error, 1)
	go func() { read <- g.p.Refresh(context.Background()) }()
	<-reached
	g.portal.mu.Lock()
	g.portal.ended = true
	g.portal.mu.Unlock()
	if err := g.p.Refresh(context.Background()); err == nil {
		t.Fatal("a policy read after the task ended passed")
	}
	close(release)
	<-read
	if resp, body := do(t, g.client, "GET", u, nil); resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "its task no longer runs") {
		t.Fatalf("after a read answered before the end landed: %s: %s", resp.Status, body)
	}
}

// answerPolicy answers a policy read, called with mu held, which a hold lets go of while it waits. It keeps the
// read's Moor-Copies header.
func (f *fakePortal) answerPolicy(w http.ResponseWriter, r *http.Request) {
	f.headers = append(f.headers, r.Header.Get(wire.CopiesHeader))
	pol, hold := f.policy, f.hold
	if hold != nil {
		f.hold = nil
		f.mu.Unlock()
		hold()
		f.mu.Lock()
	}
	_ = json.NewEncoder(w).Encode(pol)
}
