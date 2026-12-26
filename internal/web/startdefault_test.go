package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func (g *saveRig) postJSON(body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/tasks", strings.NewReader(body))
	r.Header.Set("X-User", "Mia")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, r)
	return w
}

func TestTheStartFormSelectsTheRepositoryDefaultAndNotReadByDefault(t *testing.T) {
	var b strings.Builder
	menu := repoMenu{Seen: []domain.Repo{{Host: "github.com", Path: "example-org/shop-web"}}}
	if err := taskBox(menu, false).Render(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	if !strings.Contains(got, `<option value="read" data-note="reads the repository">Read the repository</option>`) {
		t.Errorf("read is not offered, unselected, in:\n%s", got)
	}
	if strings.Contains(got, `<option value="" data-note="no GitHub access" selected>`) {
		t.Errorf("no access is selected too")
	}
}

func startedActions(t *testing.T, g *saveRig) []domain.ForgeAction {
	t.Helper()
	if len(g.starts) != 1 || len(g.starts[0].Forge) != 1 || !g.starts[0].Forge[0].Here {
		t.Fatalf("starts %+v", g.starts)
	}
	return g.starts[0].Forge[0].Actions
}

// With no access picked the web asks the task service for the repository's default, and says nothing of its own.
func TestAStartWithNoForgeFieldAsksForTheRepositoryDefault(t *testing.T) {
	for name, send := range map[string]func(g *saveRig) *httptest.ResponseRecorder{
		"form": func(g *saveRig) *httptest.ResponseRecorder { return g.post("/api/tasks", panelForm(nil)) },
		"json": func(g *saveRig) *httptest.ResponseRecorder {
			return g.postJSON(`{"repository":"github.com/example-org/shop-web","prompt":"look"}`)
		},
	} {
		g := newSaveRig(t)
		if w := send(g); w.Code/100 != 2 {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body)
		}
		if len(g.starts) != 1 || !g.starts[0].RepoDefault || len(g.starts[0].Forge) != 0 {
			t.Errorf("%s: starts %+v, want one asking for the repository default and naming no access", name, g.starts)
		}
	}
}

func TestAStartWithAnEmptyForgeChoiceGetsNoAccess(t *testing.T) {
	for name, send := range map[string]func(g *saveRig) *httptest.ResponseRecorder{
		"form": func(g *saveRig) *httptest.ResponseRecorder {
			return g.post("/api/tasks", panelForm(map[string][]string{"forge": {""}}))
		},
		"json": func(g *saveRig) *httptest.ResponseRecorder {
			return g.postJSON(`{"repository":"github.com/example-org/shop-web","prompt":"look","forge":[]}`)
		},
	} {
		g := newSaveRig(t)
		if w := send(g); w.Code/100 != 2 {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body)
		}
		if got := startedActions(t, g); len(got) != 0 {
			t.Errorf("%s: actions %v, want none", name, got)
		}
	}
}
