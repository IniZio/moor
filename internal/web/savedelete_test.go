package web

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestASavedTaskPageHasDeleteOnTheVersionItWasReadAt(t *testing.T) {
	h := savedPageRig(t, linkTasks{})
	body := asMia(h, http.MethodGet, "/saved/checks", nil).Body.String()
	hasAll(t, body, `hx-delete="/api/task-specs/checks?base=1"`, `hx-confirm="Delete this saved task? Its runs stay."`, "Delete</button>")
}

func TestASavedTaskPageDrawsNoDeleteForAPersonWhoMayNotSave(t *testing.T) {
	for canDelete, want := range map[bool]bool{false: false, true: true} {
		var out bytes.Buffer
		if err := savedActions(savedPageView{Slug: "checks", VersionN: 1, EditHref: "/task-specs/checks", CanDelete: canDelete}).Render(context.Background(), &out); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(out.String(), "Delete"); got != want || !strings.Contains(out.String(), "Edit") {
			t.Errorf("CanDelete %v: Delete drawn %v: %s", canDelete, got, out.String())
		}
	}
}

func TestDeletingASavedTaskFromItsPageRemovesItAndGoesToTheList(t *testing.T) {
	h := savedPageRig(t, linkTasks{})
	req := httptest.NewRequest(http.MethodDelete, "/api/task-specs/checks?base=1", nil)
	req.Header.Set("X-User", "Mia")
	req.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Header().Get("HX-Redirect") != "/task-specs" {
		t.Fatalf("delete: %d redirect %q %s", w.Code, w.Header().Get("HX-Redirect"), w.Body)
	}
	if got := asMia(h, http.MethodGet, "/api/task-specs/checks", nil).Body.String(); !strings.Contains(got, `"text":""`) || !strings.Contains(got, `"version":2`) {
		t.Errorf("after the delete: %s", got)
	}
}
