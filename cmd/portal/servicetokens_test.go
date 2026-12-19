package main

import (
	"bytes"
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func (b *browser) mint(name string) string {
	b.t.Helper()
	w := b.call(req{method: http.MethodPost, path: "/api/service-tokens", json: true, body: `{"name":"` + name + `"}`})
	var out struct{ Token string }
	if err := json.Unmarshal([]byte(w.body), &out); err != nil || w.code != http.StatusCreated || !strings.HasPrefix(out.Token, "moor_svc_") {
		b.t.Fatalf("create %s: %d %s", name, w.code, w.body)
	}
	return out.Token
}

func asService(method, path, token, body string) req { return asProxy(method, path, token, body) }

func TestAServiceTokenSeesEveryTaskAndActsUnderItsName(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	tok := r.as(ana).mint("nightly")
	list := r.do(asService(http.MethodGet, "/api/tasks", tok, ""))
	list.has(t, http.StatusOK, `"id":"24"`, `"id":"23"`, `"id":"22"`, `"id":"21"`)
	r.do(asService(http.MethodGet, "/tasks/24", tok, "")).has(t, http.StatusOK, ">Stop</button>")
	r.do(asService(http.MethodPost, "/api/tasks", tok, `{"repository":"example-org/legacy","prompt":"go"}`)).has(t, http.StatusCreated)
	r.do(asService(http.MethodGet, "/api/tasks", tok, "")).has(t, http.StatusOK, `"started_by":"service:nightly"`)
	r.do(asService(http.MethodGet, "/api/me", tok, "")).has(t, http.StatusOK, `"name":"nightly"`)
}

func TestAServiceTokenCannotSaveSettingsOrManageMachinesOrTokens(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	tok := r.as(ana).mint("nightly")
	for _, q := range []req{
		asService(http.MethodPut, "/api/settings", tok, `{"base":1,"text":"credentials: {}\n"}`),
		asService(http.MethodPost, "/api/machines", tok, ""),
		asService(http.MethodPost, "/api/service-tokens", tok, `{"name":"other"}`),
		asService(http.MethodDelete, "/api/service-tokens/nightly", tok, ""),
	} {
		r.do(q).has(t, http.StatusForbidden, "Only a person can do this, not a service token.")
	}
}

func TestAServiceTokenIsToldWhyConnectionsHasNoButtonsAndAPersonIsNot(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	tok := r.as(ana).mint("nightly")
	const why = "A service token reads these and cannot store or change them. Sign in as yourself to change them. Dots mean a value is stored."
	r.do(asService(http.MethodGet, "/settings/connections", tok, "")).has(t, http.StatusOK, why)
	own := r.as(ana).call(get("", "/settings/connections"))
	if !strings.Contains(own.body, "Dots mean a value is stored.") || strings.Contains(own.body, "A service token reads these") {
		t.Errorf("a person's Connections foot is wrong: %s", own.body)
	}
}

func TestARevokedServiceTokenIsRefusedAtOnce(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	a := r.as(ana)
	tok := a.mint("nightly")
	r.do(asService(http.MethodGet, "/api/tasks", tok, "")).has(t, http.StatusOK)
	a.call(req{method: http.MethodDelete, path: "/api/service-tokens/nightly"}).has(t, http.StatusNoContent)
	r.do(asService(http.MethodGet, "/api/tasks", tok, "")).has(t, http.StatusUnauthorized)
	a.call(req{method: http.MethodDelete, path: "/api/service-tokens/nightly"}).has(t, http.StatusNotFound)
}

func TestAServiceTokenValueShowsInNoListAndNoLogLine(t *testing.T) { //nolint:paralleltest // sets the process-wide log and slog output
	logs := &lockedBuffer{}
	log.SetOutput(logs)
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { log.SetOutput(os.Stderr); slog.SetDefault(prev) })
	r := reachApp(t)
	a := r.as(ana)
	tok := a.mint("nightly")
	r.do(asService(http.MethodPost, "/api/tasks", tok, `{"repository":"example-org/shop-web","prompt":"go"}`)).has(t, http.StatusCreated)
	a.call(req{method: http.MethodPost, path: "/api/service-tokens", json: true, body: `{"name":"nightly"}`}).has(t, http.StatusConflict)
	listed := a.call(get("", "/api/service-tokens"))
	listed.has(t, http.StatusOK, `"name":"nightly"`, `"created_by":"ana"`)
	listed.lacks(t, tok, strings.TrimPrefix(tok, "moor_svc_"))
	for _, path := range []string{"/api/tasks", "/api/me"} {
		r.do(asService(http.MethodGet, path, tok, "")).lacks(t, tok)
	}
	if strings.Contains(logs.String(), strings.TrimPrefix(tok, "moor_svc_")) {
		t.Errorf("a log line holds the token: %s", logs.String())
	}
}

// lockedBuffer is a log sink the test reads while background sweeps still write to it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n, _ := b.buf.Write(p) // a bytes.Buffer write only fails by panicking
	return n, nil
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestATaskTokenCannotCreateAServiceToken(t *testing.T) {
	t.Parallel()
	r := reachApp(t)
	for _, kind := range []domain.ProxyKind{taskScope, domain.DeskProxy, domain.BoxProxy} {
		tk := newTokens(r.key).mint("21", kind)
		r.do(asService(http.MethodPost, "/api/service-tokens", tk, `{"name":"sneaky"}`)).has(t, http.StatusUnauthorized)
	}
	if n := rows(t, r.app, "SELECT count(*) FROM service_tokens"); n != 0 {
		t.Errorf("%d service tokens were made with a task token", n)
	}
}
