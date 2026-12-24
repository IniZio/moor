package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/IniZio/moor/internal/domain"
)

// lostStale is the Asks of a portal whose store failed to keep a stale answer. A proposal with no task joins the store's
// error to the stale error, so the answer reads as stale while the ask stays open and nothing is stored.
type lostStale struct{ Asks }

func (lostStale) Answer(context.Context, domain.TaskID, int64, string, domain.Person, domain.Sight) (domain.Ask, error) {
	stale := fmt.Errorf("ask 1: %w: stale, the organisation settings moved on to v3: %w", domain.ErrRefused, &domain.StaleSettingsError{Newest: 3})
	return domain.Ask{}, errors.Join(errors.New("the store is down"), stale)
}

func TestAStaleApplyWhoseAnswerTheStoreDidNotKeepIsRefusedAndNotMovedToDone(t *testing.T) {
	t.Parallel()
	s := &server{deps: Deps{Asks: lostStale{}}}
	r := chi.NewRouter()
	r.Post("/inbox/asks/{ask}/answer", s.inboxAnswer)
	req := httptest.NewRequest(http.MethodPost, "/inbox/asks/1/answer", strings.NewReader(url.Values{"pick": {domain.ApplyAnswer}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if body := w.Body.String(); w.Code != http.StatusConflict || strings.Contains(body, "Moved to Done") || strings.Contains(body, "mo-dl-settled") {
		t.Errorf("an Apply whose stale answer was not kept answered %d %s, want a refusal that settles nothing", w.Code, body)
	}
}
