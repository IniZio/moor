package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestARefusalsToastToneFollowsTheStatusItWasRefusedWith(t *testing.T) {
	t.Parallel()
	for status, want := range map[int]string{
		http.StatusBadRequest:          `data-tone="warn"`,
		http.StatusNotFound:            `data-tone="warn"`,
		http.StatusConflict:            `data-tone="warn"`,
		http.StatusUnprocessableEntity: `data-tone="warn"`,
		http.StatusForbidden:           `data-tone="bad"`,
		http.StatusInternalServerError: `data-tone="bad"`,
	} {
		w := httptest.NewRecorder()
		toastRefused(w, httptest.NewRequest(http.MethodPost, "/", nil), status, "Refused.")
		if body := w.Body.String(); !strings.Contains(body, want) {
			t.Errorf("a %d refusal's toast lacks %s: %s", status, want, body)
		}
	}
}
