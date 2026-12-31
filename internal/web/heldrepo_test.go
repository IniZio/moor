package web

import (
	"context"
	"encoding/json"
	"net/http"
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
