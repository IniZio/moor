package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"testing"
)

// The start box carries every sentence its script says, so the script holds none of them: a start the person can pick
// has its sentence, a day its words, and the time pattern is the one the save checks.
func TestTheStartBoxCarriesEverySentenceItsScriptSays(t *testing.T) {
	g := newSaveRig(t)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-User", "Mia")
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, r)
	hasAll(t, w.Body.String(), `data-behaviour="start-box"`, `data-lines=`)
	var lines composerLines
	if err := json.Unmarshal([]byte(startLines()), &lines); err != nil {
		t.Fatal(err)
	}
	for _, starts := range []string{"hand", "pr", "schedule"} {
		if lines.Starts[starts] == "" {
			t.Errorf("no sentence for a save that starts %q", starts)
		}
	}
	for _, d := range saveDayChoices {
		if lines.Days[d.Value] == "" {
			t.Errorf("no words for the day %q", d.Value)
		}
	}
	if lines.Note != "{agent}, {clause}. Never merges." {
		t.Errorf("the run's line is %q", lines.Note)
	}
	if ok := regexp.MustCompile("^" + lines.Time + "$"); !ok.MatchString("09:30") || ok.MatchString("9:30") || ok.MatchString("24:00") {
		t.Errorf("the time pattern %q does not read 24-hour HH:MM", lines.Time)
	}
}

// A refused save names its field for the page in an event, so the page puts the person there without reading the words.
func TestARefusedSaveNamesItsFieldInAnEvent(t *testing.T) {
	g := newSaveRig(t)
	w := g.post("/api/task-specs", panelForm(url.Values{"name": {"!!!"}}))
	if got := w.Header().Get("HX-Trigger"); w.Code != http.StatusUnprocessableEntity || got != `{"save-refused":{"field":"name"}}` {
		t.Errorf("%d HX-Trigger %q, want the name field in save-refused", w.Code, got)
	}
	w = g.post("/api/task-specs", panelForm(url.Values{"prompt": {""}}))
	if got := w.Header().Get("HX-Trigger"); got != "" {
		t.Errorf("a refusal about no field sent HX-Trigger %q", got)
	}
}
