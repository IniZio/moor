package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/github/githubtest"
	"github.com/IniZio/moor/internal/domain"
)

var cal = githubtest.User{ID: 3009, Login: "cal", Name: "Cal Example", Repositories: []string{"example-org/shop-web"}}

func TestATasklessProposalFromTheProposeToolIsPushedOnceToItsWatcherThroughTheStoreAndToNoOtherPerson(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	got := map[string]int{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got[r.URL.Path]++
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(srv.Close)
	r := reachAppWith(t, func(c *config) { c.notifyEvery, c.pushClient = time.Hour, srv.Client() })
	if _, err := r.store().SaveTaskSpec(context.Background(), domain.TaskSpecWrite{File: proposedSaved, Text: evidenceSpec, By: "Ken"}); err != nil {
		t.Fatal(err)
	}
	p := &proposeRig{reachRig: r, ana: r.as(ana), ben: r.as(ben)}
	last := r.as(cal)
	p.svc = p.ana.mint("nightly")
	for _, b := range []*browser{p.ana, last} {
		b.call(req{method: http.MethodPut, path: "/api/notify/levels", form: url.Values{"scope": {"spec:PR evidence"}, "level": {"all"}, "label": {"PR evidence"}}}).has(t, http.StatusOK)
	}
	p.ana.call(get("", "/api/push/key")).has(t, http.StatusOK, `"key":"B`)
	for who, b := range map[string]*browser{"ana": p.ana, "ben": p.ben, "cal": last} {
		priv, _ := ecdh.P256().GenerateKey(rand.Reader)
		auth := make([]byte, 16)
		_, _ = rand.Read(auth)
		sub, _ := json.Marshal(map[string]any{"endpoint": srv.URL + "/" + who, "keys": map[string]string{
			"p256dh": base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()), "auth": base64.RawURLEncoding.EncodeToString(auth),
		}})
		b.call(req{method: http.MethodPost, path: "/api/push/subscription", json: true, body: string(sub)}).has(t, http.StatusNoContent)
	}
	cfg := config{listen: "127.0.0.1:0", database: r.dsn, userHeader: userHeader, orgName: "example-org", secretKey: r.key, notifyEvery: time.Hour, pushClient: srv.Client()}
	second, err := assemble(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(second.close)
	if text, isErr := p.proposes(p.svc, map[string]any{"task": "pr-evidence", "note": "Say it plainly", "edits": promptEdit("Show plain evidence.")}); isErr {
		t.Fatalf("propose: %q", text)
	}
	for range 3 {
		if err := second.notifier.Once(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	// Any portal's notifier may claim the ask first, and tells people one after another by person key. cal sorts after
	// ben, so once cal is told, the round that claimed the ask is past ana and ben.
	eventually(t, "the push to cal, whom the round that claimed the ask tells last", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return got["/cal"] == 1
	})
	mu.Lock()
	defer mu.Unlock()
	t.Logf("pushes by endpoint: %v", got)
	if got["/ana"] != 1 || got["/ben"] != 0 || got["/cal"] != 1 {
		t.Fatalf("pushes %v, want one each to ana and cal, who watch the saved task, and none to ben", got)
	}
}
