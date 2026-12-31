package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

// startableRepos lists the repositories moor may start a task on, read just now.
type startableRepos []domain.Repo

func (l startableRepos) List(context.Context) domain.RepositoryList {
	return domain.RepositoryList{Repos: l, FetchedAt: time.Now()}
}

func repoServer(t *testing.T, k *heldKeeper) http.Handler {
	t.Helper()
	h, err := New(Config{UserHeader: "X-User"}, Deps{BoxList: boxTasks, Machines: boxHosts{}, HeldBoxes: k, Repos: startableRepos{{Host: "github.com", Path: "example-org/shop-web"}}})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestABoxIsMadeForARepositoryOnlyWhereATaskMayStart(t *testing.T) {
	k := kaisBox()
	w := ask(repoServer(t, k), http.MethodPost, "/api/boxes", `{"name":"shop","repository":"example-org/shop-web"}`, "kai@example.com")
	var got struct{ Repository string }
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Repository != "example-org/shop-web" {
		t.Fatalf("make: %d %s, want 201 for example-org/shop-web", w.Code, w.Body)
	}
	if !slices.Contains(k.asked, "make kai@example.com shop after 1h0m0s for github.com/example-org/shop-web") {
		t.Errorf("asked %v, want shop made for github.com/example-org/shop-web", k.asked)
	}
	for body, want := range map[string]string{
		`{"name":"x","repository":"example-org/payroll"}`: domain.NotInstalled("example-org/payroll"),
		`{"name":"x","repository":"not a repo"}`:          "is not a repository",
	} {
		w := ask(repoServer(t, k), http.MethodPost, "/api/boxes", body, "kai@example.com")
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s, want 422 %q", body, w.Code, w.Body, want)
		}
	}
	if n := len(k.asked); n != 1 {
		t.Errorf("asked %v, want no make for a refused repository", k.asked)
	}
}

// formMake posts the Boxes page's form the way htmx does, with fields as a form body.
func formMake(h http.Handler, fields string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/boxes", strings.NewReader(fields))
	r.Header.Set("X-User", "kai@example.com")
	r.Header.Set("HX-Request", "true")
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestTheNewBoxFormPicksARepositoryFromTheListATaskPicksFrom(t *testing.T) {
	page := get(repoServer(t, kaisBox()), "/boxes", "text/html", "kai@example.com").Body.String()
	form := page[strings.Index(page, `hx-post="/api/boxes"`):]
	wantIn(t, "the New Box form", form[:strings.Index(form, "</form>")], `id="rpick"`, `aria-label="Repository"`, "example-org/shop-web", `hx-get="/api/repositories/pick"`)
	if bare := get(heldServer(t, kaisBox()), "/boxes", "text/html", "kai@example.com").Body.String(); strings.Contains(bare, `id="rpick"`) {
		t.Error("a portal that lists no repository offers a picker")
	}
}

func TestTheNewBoxFormMakesTheBoxForTheRepositoryPickedOrForNone(t *testing.T) {
	k := kaisBox()
	if w := formMake(repoServer(t, k), "name=shop&repository=example-org/shop-web"); w.Code != http.StatusCreated || w.Header().Get("HX-Refresh") != "true" {
		t.Fatalf("a form make for a repository: %d %v, want 201 and a refresh", w.Code, w.Header())
	}
	if w := formMake(repoServer(t, k), "name=bare"); w.Code != http.StatusCreated {
		t.Fatalf("a form make with no repository: %d %s", w.Code, w.Body)
	}
	want := []string{"make kai@example.com shop after 1h0m0s for github.com/example-org/shop-web", "make kai@example.com bare"}
	if !slices.Equal(k.asked, want) {
		t.Errorf("asked %v, want %v", k.asked, want)
	}
	w := formMake(repoServer(t, k), "name=x&repository=example-org/payroll")
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), domain.NotInstalled("example-org/payroll")) || !strings.Contains(w.Body.String(), "os-toast") {
		t.Errorf("a form make for a repository moor is not on: %d %s, want 422 with the sentence in a toast", w.Code, w.Body)
	}
}
