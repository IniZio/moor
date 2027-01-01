package main

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/adapter/secretbox"
	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/adapter/store/pgtest"
)

const (
	userHeader = "X-Test-User"
	testKeyB64 = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
)

type app struct {
	t       *testing.T
	handler http.Handler
	dsn     string
	key     []byte
	close   func()
	// joinedPortal is the portal the last join command dials.
	joinedPortal string
	// db is the one pool store() opens: a pool per call, kept to the test's end, ran CI's Postgres out of clients.
	dbOnce sync.Once
	db     *store.Store
}

func newApp(t *testing.T, opts ...func(*config)) *app {
	t.Helper()
	return newAppOn(t, pgtest.DSN(t), opts...)
}

// newAppOn builds a portal on the database dsn names, which other portals may share.
func newAppOn(t *testing.T, dsn string, opts ...func(*config)) *app {
	t.Helper()
	return newAppWith(t, context.Background(), dsn, opts...)
}

// newAppWith builds a portal as newAppOn does, on ctx as the process builds it on its signal context.
func newAppWith(t *testing.T, ctx context.Context, dsn string, opts ...func(*config)) *app {
	t.Helper()
	key, err := base64.StdEncoding.DecodeString(testKeyB64)
	if err != nil || len(key) != secretbox.KeySize {
		t.Fatalf("test key: %v", err)
	}
	cfg := config{listen: "127.0.0.1:0", database: dsn, userHeader: userHeader, orgName: "example-org", secretKey: key, streamPoll: 100 * time.Millisecond}
	for _, opt := range opts {
		opt(&cfg)
	}
	handler, closeApp, err := build(ctx, cfg)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	closeOnce := sync.OnceFunc(closeApp)
	t.Cleanup(closeOnce)
	return &app{t: t, handler: handler, dsn: dsn, key: key, close: closeOnce}
}

// req is one request. Header names the person unless Anon is set.
type req struct {
	method, path string
	person       string
	body         string
	json         bool
	form         url.Values
	headers      map[string]string
	ctx          context.Context
}

type reply struct {
	code   int
	body   string
	header http.Header
}

func (a *app) do(r req) reply {
	a.t.Helper()
	var body io.Reader
	switch {
	case r.json:
		body = strings.NewReader(r.body)
	case r.form != nil:
		body = strings.NewReader(r.form.Encode())
	}
	hr := httptest.NewRequest(r.method, r.path, body)
	if r.ctx != nil {
		hr = hr.WithContext(r.ctx)
	}
	if r.person != "" {
		hr.Header.Set(userHeader, r.person)
	}
	switch {
	case r.json:
		hr.Header.Set("Content-Type", "application/json")
	case r.form != nil:
		hr.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range r.headers {
		hr.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	a.handler.ServeHTTP(rec, hr)
	return reply{code: rec.Code, body: rec.Body.String(), header: rec.Header()}
}

func (r reply) has(t *testing.T, code int, parts ...string) {
	t.Helper()
	if r.code != code {
		t.Fatalf("status %d, want %d, body %q", r.code, code, r.body)
	}
	for _, p := range parts {
		if !strings.Contains(r.body, p) {
			t.Errorf("body lacks %q: %s", p, r.body)
		}
	}
}

func (r reply) lacks(t *testing.T, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(r.body, p) {
			t.Errorf("body holds %q: %s", p, r.body)
		}
	}
}

func get(person, path string) req { return req{method: http.MethodGet, path: path, person: person} }

func TestEveryRouteButTheHealthChecksNeedsAPerson(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	for _, r := range []req{
		get("", "/"), get("", "/tasks"), get("", "/hosts"), get("", "/settings"), get("", "/api/me"),
		get("", "/api/settings"), get("", "/api/settings/versions"), get("", "/api/settings/versions/1"),
		{method: http.MethodPut, path: "/api/settings", json: true, body: "{}"},
		{method: http.MethodPost, path: "/api/settings/check", json: true, body: "{}"},
		get("   ", "/api/me"),
	} {
		a.do(r).has(t, http.StatusUnauthorized)
	}
	for _, path := range []string{"/healthz", "/readyz", "/static/app.css", "/static/htmx.min.js", "/static/editor.js", "/static/editor-cm.js"} {
		r := a.do(get("", path))
		if r.code == http.StatusNotFound && path == "/static/app.css" {
			t.Fatalf("%s answers 404: static/app.css is built, not committed: run make generate", path)
		}
		r.has(t, http.StatusOK)
	}
}

func TestMeNamesThePerson(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.do(get("Mia", "/api/me")).has(t, http.StatusOK, `"name":"Mia"`)
}

func TestTabs(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	const rail = `href="/settings" aria-current="page"`
	const inbox = `href="/inbox" aria-describedby="rail-tip-inbox">`
	const inboxBadge = `hx-get="/inbox/count" hx-trigger="load, every 60s[document.visibilityState===&#39;visible&#39;], visibilitychange[document.visibilityState===&#39;visible&#39;] from:document" hx-swap="outerHTML" id="inbox-n"></span>`
	for path, name := range map[string]string{
		"/settings":             "General",
		"/settings/connections": "Connections",
		"/settings/network":     "Network",
		"/settings/yaml":        "As YAML",
		"/settings/history":     "History",
		"/hosts":                "Hosts",
		"/repositories":         "Repositories",
	} {
		r := a.do(get("Mia", path))
		current := `href="` + path + `" aria-current="page"><span class="os-sidebar-text">` + name + "</span>"
		r.has(t, http.StatusOK, `aria-label="moor"`, `<span class="os-sidebar-text">Tasks</span>`, inbox, inboxBadge, rail, ">"+name+"</h1>", `aria-label="Settings"`, current,
			`class="os-breadcrumb-link" href="/repositories">Settings</a>`, `aria-label="Mia"`, `aria-haspopup="menu"`)
		if got := strings.Count(r.body, "</h1>"); got != 1 {
			t.Errorf("%s has %d headings", path, got)
		}
	}
}

func TestPagesLoadNothingFromOutside(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	for _, path := range []string{"/tasks", "/settings", "/hosts"} {
		r := a.do(get("Mia", path))
		r.has(t, http.StatusOK)
		r.lacks(t, "src=\"http", "href=\"http", "https://")
	}
}
