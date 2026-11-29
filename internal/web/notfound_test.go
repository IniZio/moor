package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User"}, Deps{})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func get(h http.Handler, path, accept, person string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	if accept != "" {
		r.Header.Set("Accept", accept)
	}
	if person != "" {
		r.Header.Set("X-User", person)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestABrowserAskingForAPageThePortalLacksGetsAPageAndDropsItsKeptCopy(t *testing.T) {
	h := newTestServer(t)
	for _, path := range []string{"/auth/login?return=%2F%23%2F", "/nowhere", "/tasks/1/2/3"} {
		w := get(h, path, "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8", "Mia")
		got := fmt.Sprintf("%d %s %s", w.Code, w.Header().Get("Clear-Site-Data"), w.Header().Get("Content-Type"))
		if got != `404 "cache" text/html; charset=utf-8` {
			t.Errorf("%s: status, Clear-Site-Data and Content-Type = %q", path, got)
		}
		wantIn(t, path, w.Body.String(), "This page does not exist.", `href="/tasks"`, `href="/static/style.css"`)
	}
}

func wantIn(t *testing.T, what, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("%s: body lacks %q", what, want)
		}
	}
}

func TestAPageThePortalLacksIsDrawnEvenWithoutAPerson(t *testing.T) {
	w := get(newTestServer(t), "/nowhere", "text/html", "")
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `href="/tasks"`) {
		t.Fatalf("got %d %q, want the 404 page", w.Code, w.Body.String())
	}
}

func TestAPathOfTheApisKeepsItsPlainAnswerWhateverTheBrowserAccepts(t *testing.T) {
	h := newTestServer(t)
	for _, path := range []string{"/api/nothing", "/hooks/nothing", "/runner/nothing"} {
		w := get(h, path, "text/html", "Mia")
		if w.Code != http.StatusNotFound || w.Body.String() != "404 page not found\n" {
			t.Errorf("%s: got %d %q, want the plain 404", path, w.Code, w.Body.String())
		}
		if w.Header().Get("Clear-Site-Data") != "" {
			t.Errorf("%s: Clear-Site-Data is set", path)
		}
	}
}

func TestARequestThatDoesNotAskForHTMLKeepsTheBare404(t *testing.T) {
	for _, accept := range []string{"", "application/json", "*/*"} {
		w := get(newTestServer(t), "/nowhere", accept, "Mia")
		if w.Code != http.StatusNotFound || w.Body.String() != "404 page not found\n" || w.Header().Get("Clear-Site-Data") != "" {
			t.Errorf("Accept %q: got %d %q, want the bare 404", accept, w.Code, w.Body.String())
		}
	}
}

func TestTheRootRedirectAndPagesAreAskedAgainEveryTime(t *testing.T) {
	h := newTestServer(t)
	w := get(h, "/", "text/html", "Mia")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/tasks" {
		t.Fatalf("/ answered %d to %q, want 302 to /tasks", w.Code, w.Header().Get("Location"))
	}
	if got := w.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("/ Cache-Control = %q, want no-cache", got)
	}
	if got := get(h, "/nowhere", "text/html", "Mia").Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("the 404 page Cache-Control = %q, want no-cache", got)
	}
}
