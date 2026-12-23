package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

const openedPath = copyPath + "/opened"

// copyReadyNotes are the texts of a task's notes that say a copy is ready.
func copyReadyNotes(t *testing.T, a *app, id string) []string {
	t.Helper()
	_, db := a.tasks()
	rows, err := db.EventsAfter(context.Background(), domain.TaskID(id), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		var n domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &n) == nil && strings.HasPrefix(n.Text, "copy of ") {
			out = append(out, n.Text)
		}
	}
	return out
}

func TestAProxyThatOpenedACopyAddsOneNoteToTheTasksPage(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	a.seed(armOf("81", "81", true))
	box := newTokens(a.key).mint("81", domain.BoxProxy)
	a.do(copyReq(http.MethodPost, "81", box, openedPath, `{"took_ms":41000,"bytes":212000000}`)).has(t, http.StatusNoContent)
	if got, want := copyReadyNotes(t, a, "81"), []string{"copy of example-org/shop-web ready in 41 s, 212 MB"}; len(got) != 1 || got[0] != want[0] {
		t.Fatalf("notes %q, want %q", got, want)
	}
	// A repository its row names, in any case, has its own note, worded with the repository as the list spells it.
	a.do(copyReq(http.MethodPost, "81", box, "/internal/tasks/%s/copies/GitHub.com/Example-Org/HOME/opened", `{"took_ms":2500,"bytes":1000000}`)).has(t, http.StatusNoContent)
	if got := copyReadyNotes(t, a, "81"); len(got) != 2 || got[1] != "copy of example-org/home ready in 2.5 s, 1.0 MB" {
		t.Errorf("notes %q, want a second, for the home repository", got)
	}
}

func TestACopyOpenedReportAddsNoNoteWhenItsTokenOrRepositoryIsRefusedOrItsBodyIsBad(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	plain := seeded("85", 1, domain.Running, "Mia")
	plain.Repos = []domain.TaskRepo{{Repo: plain.Repo}}
	other := armOf("82", "81", false)
	other.Repos = append(other.Repos, domain.TaskRepo{Repo: domain.Repo{Host: "gitlab.com", Path: "example-org/tools"}, Actions: []domain.ForgeAction{domain.ForgeRead}})
	a.seed(armOf("81", "81", false), other, plain)
	tk := newTokens(a.key)
	good := `{"took_ms":41000,"bytes":212000000}`
	for name, c := range map[string]struct {
		id, token, path, body string
		want                  int
	}{
		"no token":                     {"81", "", openedPath, good, http.StatusUnauthorized},
		"the desk proxy's token":       {"81", tk.mint("81", domain.DeskProxy), openedPath, good, http.StatusUnauthorized},
		"another task's token":         {"81", tk.mint("82", domain.BoxProxy), openedPath, good, http.StatusUnauthorized},
		"a task no Try measures":       {"85", tk.mint("85", domain.BoxProxy), openedPath, good, http.StatusUnauthorized},
		"a repository the row lacks":   {"81", tk.mint("81", domain.BoxProxy), "/internal/tasks/%s/copies/github.com/example-org/home/opened", good, http.StatusNotFound},
		"a repository on another host": {"82", tk.mint("82", domain.BoxProxy), "/internal/tasks/%s/copies/gitlab.com/example-org/tools/opened", good, http.StatusNotFound},
		"an unknown field":             {"81", tk.mint("81", domain.BoxProxy), openedPath, `{"took_ms":1,"bytes":1,"surprise":1}`, http.StatusBadRequest},
		"a negative time":              {"81", tk.mint("81", domain.BoxProxy), openedPath, `{"took_ms":-1,"bytes":1}`, http.StatusBadRequest},
		"a negative size":              {"81", tk.mint("81", domain.BoxProxy), openedPath, `{"took_ms":1,"bytes":-1}`, http.StatusBadRequest},
	} {
		if got := a.do(copyReq(http.MethodPost, c.id, c.token, c.path, c.body)); got.code != c.want {
			t.Errorf("%s: %d, want %d: %s", name, got.code, c.want, got.body)
		}
	}
	for _, id := range []string{"81", "82", "85"} {
		if got := copyReadyNotes(t, a, id); len(got) != 0 {
			t.Errorf("task %s has notes %q, want none", id, got)
		}
	}
}
