package proxy_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/proxy"
	"github.com/IniZio/moor/internal/wire"
)

// copyCall is one call the stand-in portal got on a copy route.
type copyCall struct {
	method, path, query, auth string
	body                      []byte
}

// copyPortal answers each call on a copy route with answer, and keeps what it was sent.
type copyPortal struct {
	mu     sync.Mutex
	calls  []copyCall
	answer func(w http.ResponseWriter, r *http.Request)
}

func (c *copyPortal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	c.calls = append(c.calls, copyCall{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Authorization"), body})
	c.mu.Unlock()
	c.answer(w, r)
}

func (c *copyPortal) last(t *testing.T) copyCall {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.calls) != 1 {
		t.Fatalf("the portal got %d calls, want one: %+v", len(c.calls), c.calls)
	}
	return c.calls[0]
}

// storeOver is the store of a proxy of task 7, whose portal is answer, for the repository at path.
func storeOver(t *testing.T, path string, answer func(w http.ResponseWriter, r *http.Request)) (proxy.CopyStore, *copyPortal) {
	t.Helper()
	cp := &copyPortal{answer: answer}
	srv := httptest.NewServer(cp)
	t.Cleanup(srv.Close)
	ca, _, err := proxy.NewCA(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p := proxy.New(proxy.Config{Portal: srv.URL, Task: "7", Token: token, Pass: "pw", CA: ca})
	return proxy.CopyStoreOf(p, domain.Repo{Host: "github.com", Path: domain.RepoPath(path)}), cp
}

func reply(code int, body any) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		if body == nil {
			w.WriteHeader(code)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	}
}

const shopCopyPath = "/internal/tasks/7/copies/github.com/example-org/shop-web"

// A load is the copy route with the version the proxy has, under the proxy's token, and a 200 gives the stored copy,
// its seed, what was made and its bundle.
func TestACopyStoreLoadsTheStoredCopyNewerThanTheVersionItHas(t *testing.T) {
	stored := wire.Copy{
		Version: 3,
		Seeded:  &wire.CopySeed{Refs: map[string]string{"refs/heads/main": "abc"}, Newest: 90},
		ShadowMade: wire.ShadowMade{
			Branches: []wire.ShadowBranch{{Name: "fix", SHA: "def", Subjects: []string{"Fix it"}}},
			Pulls:    []wire.ShadowPull{{Number: 91, Title: "Fix checkout", Head: "fix", Base: "main", SHA: "def"}},
			Bundle:   []byte("pack"),
		},
	}
	s, portal := storeOver(t, "example-org/shop-web", reply(http.StatusOK, stored))
	got, newer, err := s.Load(context.Background(), 2)
	if err != nil || !newer {
		t.Fatalf("Load = %v, %v, want the stored copy", newer, err)
	}
	if got.Version != 3 || got.Seeded == nil || got.Seeded.Newest != 90 || got.Seeded.Refs["refs/heads/main"] != "abc" ||
		len(got.Made.Branches) != 1 || got.Made.Branches[0].Name != "fix" || len(got.Made.Pulls) != 1 || got.Made.Pulls[0].Number != 91 || string(got.Bundle) != "pack" {
		t.Errorf("Load gave %+v, want the stored copy", got)
	}
	if c := portal.last(t); c.method != http.MethodGet || c.path != shopCopyPath || c.query != "after=2" || c.auth != "Bearer "+token {
		t.Errorf("the portal got %+v, want GET %s?after=2 with the proxy's token", c, shopCopyPath)
	}
}

// A 204 says the stored copy is no newer, and gives none.
func TestACopyStoreLoadOf204GivesNothingNewer(t *testing.T) {
	s, _ := storeOver(t, "example-org/shop-web", reply(http.StatusNoContent, nil))
	got, newer, err := s.Load(context.Background(), 3)
	if err != nil || newer || got.Version != 0 || got.Seeded != nil {
		t.Errorf("Load = %+v, %v, %v, want nothing newer", got, newer, err)
	}
}

// A save is a PUT of the copy route with the version the proxy read, and a 200 gives the next version.
func TestACopyStoreSavesWithTheVersionReadAndGivesTheNextOne(t *testing.T) {
	s, portal := storeOver(t, "example-org/shop-web", reply(http.StatusOK, wire.CopyVersion{Version: 5}))
	v, err := s.Save(context.Background(), 4, domain.CopySaved{
		Seeded: &domain.CopySeed{Refs: map[string]domain.Commit{"refs/heads/main": "abc"}, Newest: 90},
		Made: domain.ShadowMade{
			Branches: []domain.ShadowBranch{{Name: "fix", SHA: "def"}},
			Pulls:    []domain.ShadowPull{{Number: 91, Title: "Fix checkout", Comments: []domain.ShadowNote{{ID: 1, Body: "ok"}}}},
		},
		Bundle: []byte("pack"),
	})
	if err != nil || v != 5 {
		t.Fatalf("Save = %d, %v, want 5", v, err)
	}
	c := portal.last(t)
	if c.method != http.MethodPut || c.path != shopCopyPath || c.query != "" || c.auth != "Bearer "+token {
		t.Errorf("the portal got %+v, want PUT %s with the proxy's token", c, shopCopyPath)
	}
	var in wire.Copy
	if err := json.Unmarshal(c.body, &in); err != nil {
		t.Fatal(err)
	}
	if in.Version != 4 || in.Seeded == nil || in.Seeded.Newest != 90 || len(in.Branches) != 1 || in.Branches[0].Name != "fix" ||
		len(in.Pulls) != 1 || in.Pulls[0].Number != 91 || len(in.Pulls[0].Comments) != 1 || string(in.Bundle) != "pack" {
		t.Errorf("the portal was sent %s, want the version read, seed, branches, pull requests and bundle", c.body)
	}
}

// A 409 says the stored copy moved, with the version stored now, and a 422 that the save lacks what is stored.
func TestACopyStoreSaveToldItMovedOrShrinksSaysWhich(t *testing.T) {
	s, _ := storeOver(t, "example-org/shop-web", reply(http.StatusConflict, wire.CopyVersion{Version: 9}))
	_, err := s.Save(context.Background(), 4, domain.CopySaved{})
	var moved *domain.CopyMovedError
	if !errors.As(err, &moved) || moved.Stored != 9 || !errors.Is(err, domain.ErrCopyMoved) {
		t.Errorf("a 409 gave %v, want a *domain.CopyMovedError with stored version 9", err)
	}
	s, _ = storeOver(t, "example-org/shop-web", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "the save has less than the stored copy", http.StatusUnprocessableEntity)
	})
	if _, err := s.Save(context.Background(), 4, domain.CopySaved{}); !errors.Is(err, domain.ErrShadowShrinks) {
		t.Errorf("a 422 gave %v, want domain.ErrShadowShrinks", err)
	}
}

// Any other answer is an error that names its status, for a load and for a save, and none of them is a moved copy.
func TestACopyStoreNamesTheStatusOfAnyOtherAnswer(t *testing.T) {
	for _, c := range []struct {
		code int
		name string
	}{{http.StatusNotFound, "404"}, {http.StatusForbidden, "403"}, {http.StatusInternalServerError, "500"}, {http.StatusBadGateway, "502"}} {
		s, _ := storeOver(t, "example-org/shop-web", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", c.code) })
		if _, _, err := s.Load(context.Background(), 0); err == nil || !strings.Contains(err.Error(), c.name) {
			t.Errorf("a load answered %d gave %v, want an error naming %s", c.code, err, c.name)
		}
		_, err := s.Save(context.Background(), 0, domain.CopySaved{})
		var moved *domain.CopyMovedError
		if err == nil || !strings.Contains(err.Error(), c.name) || errors.As(err, &moved) || errors.Is(err, domain.ErrShadowShrinks) {
			t.Errorf("a save answered %d gave %v, want an error naming %s", c.code, err, c.name)
		}
	}
	s, _ := storeOver(t, "example-org/shop-web", reply(http.StatusNoContent, nil))
	if _, err := s.Save(context.Background(), 0, domain.CopySaved{}); err == nil || !strings.Contains(err.Error(), "204") {
		t.Errorf("a save answered 204 gave %v, want an error naming 204", err)
	}
}

// Each part of a repository's name is one path segment of the route, escaped.
func TestACopyStoreEscapesTheRepositoryNameInTheRoute(t *testing.T) {
	s, portal := storeOver(t, "example-org/shop web%2F#?", reply(http.StatusNoContent, nil))
	if _, _, err := s.Load(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	const want = "/internal/tasks/7/copies/github.com/example-org/shop%20web%252F%23%3F"
	if c := portal.last(t); c.path != want || c.query != "after=0" {
		t.Errorf("the portal got %q ?%s, want %q ?after=0", c.path, c.query, want)
	}
}
