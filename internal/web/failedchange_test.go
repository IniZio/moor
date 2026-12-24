package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestARefusalOrFailureToastStaysUntilClosedAndAConfirmingOneClosesByItself(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusInternalServerError} {
		for name, answer := range map[string]func(http.ResponseWriter, *http.Request){
			"toastRefused": func(w http.ResponseWriter, r *http.Request) { toastRefused(w, r, status, "Refused.") },
			"inboxRefused": func(w http.ResponseWriter, r *http.Request) { inboxRefused(w, r, status, "Refused.") },
		} {
			w := httptest.NewRecorder()
			answer(w, httptest.NewRequest(http.MethodPost, "/", nil))
			if body := w.Body.String(); !strings.Contains(body, `data-timeout="0"`) || strings.Contains(body, `data-timeout="5000"`) {
				t.Errorf("%s with %d closes by itself, want it to stay: %s", name, status, body)
			}
		}
	}
	for _, tone := range []toastTone{toastOK, toastInfo} {
		if body := htmlOf(t, toastResponse(tone, "Done.")); !strings.Contains(body, `data-timeout="5000"`) {
			t.Errorf("a %s toast does not close after 5000: %s", tone, body)
		}
	}
	if body := htmlOf(t, actionToast(toastOK, "Marked done.", undoAction{URL: "/inbox/done/undo"})); !strings.Contains(body, `data-timeout="12000"`) {
		t.Errorf("a confirming toast with Undo does not close after 12000: %s", body)
	}
	if body := htmlOf(t, takenToast("audit")); !strings.Contains(body, `data-timeout="0"`) {
		t.Errorf("the taken-name refusal closes by itself: %s", body)
	}
}

func TestEverySignedInPageCarriesTheFailureToastWithItsThreeSentencesAndItsScript(t *testing.T) {
	t.Parallel()
	html := htmlOf(t, layout(page{}, "tasks", bar{Title: "Tasks"}))
	_, tmpl, ok := strings.Cut(html, `<template id="failed-change"`)
	if !ok {
		t.Fatalf("the page has no failure toast template: %s", html)
	}
	tmpl, _, _ = strings.Cut(tmpl, "</template>")
	for _, want := range []string{
		`data-signed-out="You are signed out, so your change was not saved. Sign in, then make it again."`,
		`data-no-answer="moor did not answer, so your change may not be saved. Reload the page to check, then try again."`,
		`data-failed="moor failed with status {status}, so your change may not be saved. Reload the page to check, then try again."`,
		`data-timeout="0"`, `data-tone="bad"`, `data-failed-text`, `>Sign in</a>`,
	} {
		if !strings.Contains(tmpl, want) {
			t.Errorf("the failure toast template lacks %s: %s", want, tmpl)
		}
	}
	if !strings.Contains(html, `<script src="/static/failed.js"`) {
		t.Errorf("the page does not load the failure script: %s", html)
	}
}

func TestTheInboxAnswerButtonsLookBusyWhileTheirRequestRuns(t *testing.T) {
	t.Parallel()
	buttons := regexp.MustCompile(`<button[^>]*>`)
	for name, c := range map[string]struct {
		d    inboxDetail
		want int
	}{
		"a question": {inboxDetail{inboxCard: inboxCard{Act: actAnswer, AskID: "1", TaskID: "7", Options: []string{"Yes", "No"}}}, 3},
		"a proposal": {inboxDetail{inboxCard: inboxCard{Act: actDecide, AskID: "1", TaskID: "7", Apply: "Apply to v3"}}, 2},
	} {
		sent := 0
		for _, b := range buttons.FindAllString(htmlOf(t, inboxAnswerBar(c.d)), -1) {
			if !strings.Contains(b, "hx-post") && !strings.Contains(b, `type="submit"`) {
				continue
			}
			sent++
			if !strings.Contains(b, "data-busy-on-submit") {
				t.Errorf("%s: this answer button never looks busy: %s", name, b)
			}
		}
		if sent != c.want {
			t.Errorf("%s: found %d answer buttons, want %d", name, sent, c.want)
		}
	}
}
