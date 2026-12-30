package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestADeleteOfABoxATaskWorksInIsRefusedWithWhyOnTheAPIAndThePage(t *testing.T) {
	const want = "Box api has task 41 working in it. Stop the task first, or wait for it to end."
	k := kaisBox()
	k.err = fmt.Errorf("delete Box box-1: %w", domain.BoxRefusal(want))
	if w := ask(heldServer(t, k), http.MethodDelete, "/api/boxes/1", "", "kai@example.com"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), want) {
		t.Errorf("delete at the API: %d %s, want 409 %q", w.Code, w.Body, want)
	}
	r := httptest.NewRequest(http.MethodDelete, "/api/boxes/1", nil)
	r.Header.Set("X-User", "kai@example.com")
	r.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	heldServer(t, k).ServeHTTP(w, r)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), want) || !strings.Contains(w.Body.String(), "os-toast") {
		t.Errorf("delete from the page: %d %s, want 409 with the sentence in a toast", w.Code, w.Body)
	}
}
