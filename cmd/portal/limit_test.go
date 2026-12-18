package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IniZio/moor/internal/domain"
)

const limitPath = "/internal/tasks/41/model-limit"

func TestAModelLimitTheDeskProxyReportsShowsAsTheWaitAndClearsOnTheNextAnswer(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	desk := tk.mint("41", domain.DeskProxy)
	until := time.Now().UTC().Truncate(24 * time.Hour).Add(25 * time.Hour)
	limit := `{"host":"api.anthropic.com","until":"` + until.Format(time.RFC3339) + `"}`
	a.do(asProxy(http.MethodPost, limitPath, desk, limit)).has(t, http.StatusNoContent)
	a.do(asProxy(http.MethodPost, limitPath, desk, limit)).has(t, http.StatusNoContent)

	held := a.do(get("Mia", "/tasks/41"))
	held.has(t, http.StatusOK, `id="wait-head">api.anthropic.com reached its usage limit at `, "Waiting for the model usage limit to reset. · ",
		"It resets at "+until.Format("Jan 2, 15:04")+" UTC.")
	held.lacks(t, ">waiting for the usage limit</span>")
	row := rowFor(t, a.do(get("Mia", "/tasks")).body, "41")
	if !strings.Contains(row, "Waiting for the usage limit") {
		t.Errorf("the row does not say it waits: %s", row)
	}
	a.do(get("Mia", "/api/tasks/41")).has(t, http.StatusOK, `"reason":"model_limit"`)
	if n := limitNotes(t, a); n != 1 {
		t.Errorf("the same limit was noted %d times", n)
	}

	a.do(asProxy(http.MethodPost, limitPath, desk, `{"host":"api.anthropic.com"}`)).has(t, http.StatusNoContent)
	page := a.do(get("Mia", "/tasks/41"))
	page.has(t, http.StatusOK, `id="wait-head">api.anthropic.com reached its usage limit at `)
	page.lacks(t, "It resets at")

	a.do(asProxy(http.MethodPost, limitPath, desk, `{"host":"api.anthropic.com","cleared":true}`)).has(t, http.StatusNoContent)
	a.do(get("Mia", "/tasks/41")).lacks(t, "usage limit")
	if row := rowFor(t, a.do(get("Mia", "/tasks")).body, "41"); strings.Contains(row, "usage limit") {
		t.Errorf("the row still waits after the limit cleared: %s", row)
	}
}

func TestAModelLimitReportNeedsTheTasksDeskToken(t *testing.T) {
	t.Parallel()
	a, tk := accessApp(t)
	a.seed(seeded("43", 1, domain.Running, "Mia"))
	body := `{"host":"api.anthropic.com","until":"2099-01-01T00:00:00Z"}`
	for name, token := range map[string]string{
		"the Box proxy's":     tk.mint("41", domain.BoxProxy),
		"another task's desk": tk.mint("43", domain.DeskProxy),
		"none":                "",
	} {
		if got := a.do(asProxy(http.MethodPost, limitPath, token, body)); got.code != http.StatusUnauthorized {
			t.Errorf("%s token: status %d, want 401", name, got.code)
		}
	}
	a.do(asProxy(http.MethodPost, limitPath, tk.mint("41", domain.DeskProxy), `{"host":"api anthropic"}`)).has(t, http.StatusBadRequest)
	a.do(get("Mia", "/tasks/41")).lacks(t, "usage limit")
}

func limitNotes(t *testing.T, a *app) int {
	t.Helper()
	rows, err := a.store().EventsAfter(context.Background(), "41", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range rows {
		var d domain.NoteData
		if r.Kind == domain.KindNote && json.Unmarshal(r.Data, &d) == nil && strings.HasPrefix(d.Text, domain.PhaseModelLimit+":") {
			n++
		}
	}
	return n
}
