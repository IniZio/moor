package proxy_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

func TestTheProxyStatesItJudgesPushRulesWhenItReadsItsPolicy(t *testing.T) {
	var mu sync.Mutex
	var got []string
	portal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Header.Get(wire.PushRulesHeader))
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(policy(1))
	}))
	t.Cleanup(portal.Close)
	g := newRig(t, wire.Policy{}, func(c *proxy.Config) { c.Portal = portal.URL })
	if err := g.p.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 || got[len(got)-1] != "1" {
		t.Fatalf("the policy read sent %q, want %s: 1", got, wire.PushRulesHeader)
	}
}
