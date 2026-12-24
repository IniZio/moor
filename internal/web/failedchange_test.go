package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/domain"
)

func TestARefusalOrFailureToastStaysUntilClosed(t *testing.T) {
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
	if body := htmlOf(t, takenToast("audit")); !strings.Contains(body, `data-timeout="0"`) {
		t.Errorf("the taken-name refusal closes by itself: %s", body)
	}
}

func TestAConfirmingToastClosesByItself(t *testing.T) {
	t.Parallel()
	for _, tone := range []toastTone{toastOK, toastInfo} {
		if body := htmlOf(t, toastResponse(tone, "Done.")); !strings.Contains(body, `data-timeout="5000"`) {
			t.Errorf("a %s toast does not close after 5000: %s", tone, body)
		}
	}
	if body := htmlOf(t, actionToast(toastOK, "Marked done.", undoAction{URL: "/inbox/done/undo"})); !strings.Contains(body, `data-timeout="12000"`) {
		t.Errorf("a confirming toast with Undo does not close after 12000: %s", body)
	}
}

func TestEverySignedInPageCarriesTheFailureToastOnceWithItsFourSentencesAndItsScript(t *testing.T) {
	t.Parallel()
	html := htmlOf(t, layout(page{}, "tasks", bar{Title: "Tasks"}))
	if n := strings.Count(html, `<template id="failed-change"`); n != 1 {
		t.Fatalf("the page carries the failure toast template %d times, want once: %s", n, html)
	}
	_, tmpl, _ := strings.Cut(html, `<template id="failed-change"`)
	tmpl, _, _ = strings.Cut(tmpl, "</template>")
	for _, want := range []string{
		`data-signed-out="You are signed out, so nothing was saved."`,
		`data-no-answer="moor did not answer, so this may not be saved. Reload to check."`,
		`data-refused="moor refused this with status {status}, so nothing was saved."`,
		`data-failed="moor failed with status {status}, so this may not be saved. Reload to check."`,
		`data-timeout="0"`, `data-tone="bad"`, `data-failed-text`, `>Sign in</a>`,
	} {
		if !strings.Contains(tmpl, want) {
			t.Errorf("the failure toast template lacks %s: %s", want, tmpl)
		}
	}
	if n := strings.Count(html, `<script src="/static/failed.js"`); n != 1 {
		t.Errorf("the page loads the failure script %d times, want once: %s", n, html)
	}
}

func TestTheTermsCheckReadsTheFourFailureSentences(t *testing.T) {
	t.Parallel()
	read := map[string]bool{}
	for _, f := range termsFiles() {
		termsScan(t, f, func(_ int, s string) { read[s] = true })
	}
	for _, s := range []string{
		"You are signed out, so nothing was saved.",
		"moor did not answer, so this may not be saved. Reload to check.",
		"moor refused this with status {status}, so nothing was saved.",
		"moor failed with status {status}, so this may not be saved. Reload to check.",
	} {
		if !read[s] {
			t.Errorf("TestPortalTextKeepsRetiredTermsOut never reads %q", s)
		}
	}
}

func TestARefusalWithUndoStaysAndAConfirmingOneClosesAfterTheUndoTime(t *testing.T) {
	t.Parallel()
	u := undoAction{URL: "/inbox/done/undo"}
	for _, tone := range []toastTone{toastWarn, toastBad} {
		if body := htmlOf(t, actionToast(tone, "Refused.", u)); !strings.Contains(body, `data-timeout="0"`) || strings.Contains(body, `data-timeout="12000"`) {
			t.Errorf("a %s toast with Undo closes by itself, want it to stay: %s", tone, body)
		}
	}
	if body := htmlOf(t, actionToast(toastOK, "Marked done.", u)); !strings.Contains(body, `data-timeout="12000"`) {
		t.Errorf("a confirming toast with Undo does not close after 12000: %s", body)
	}
}

func TestTheInboxAnswerButtonsLookBusyWhileTheirRequestRuns(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		d    inboxDetail
		want int
	}{
		"a question": {inboxDetail{inboxCard: inboxCard{Act: actAnswer, AskID: "1", TaskID: "7", Options: []string{"Yes", "No"}}}, 3},
		"a proposal": {inboxDetail{inboxCard: inboxCard{Act: actDecide, AskID: "1", TaskID: "7", Apply: "Apply to v3"}}, 2},
	} {
		sent := answerButtons(htmlOf(t, inboxAnswerBar(c.d)))
		if len(sent) != c.want {
			t.Errorf("%s: found %d answer buttons, want %d", name, len(sent), c.want)
		}
		for _, b := range sent {
			if !strings.Contains(b, "data-busy-on-submit") {
				t.Errorf("%s: this answer button never looks busy: %s", name, b)
			}
		}
	}
}

func TestEveryButtonOfTheInboxActionBarLooksBusyWhileItsRequestRuns(t *testing.T) {
	t.Parallel()
	bar := func(c inboxCard) string { return htmlOf(t, inboxAnswerBar(inboxDetail{inboxCard: c})) }
	blocked := inboxCard{Act: actBlocked, TaskID: "7", BlockedID: "3", Choices: []blockedChoice{{Action: "allow_task", Label: "Allow for this task", Primary: true}, {Action: "allow_repo", Label: "Allow for the repository"}}}
	host, _, _ := strings.Cut(htmlOf(t, inboxHost(blocked, blockedRow{ID: "3", Name: "pypi.org", Request: "GET /simple"})), "popovertarget")
	for name, html := range map[string]string{
		"a question":         bar(inboxCard{Act: actAnswer, AskID: "1", TaskID: "7", Options: []string{"Yes", "No"}}),
		"a proposal":         bar(inboxCard{Act: actDecide, AskID: "1", TaskID: "7", Apply: "Apply to v3"}),
		"a refused proposal": bar(inboxCard{Act: actDecide, AskID: "1", TaskID: "7", Apply: "Apply to v3", Refusal: "Read only."}),
		"a failed Prepare":   bar(inboxCard{Act: actPrepare, TaskID: "7", Open: "Open task", Href: "/tasks/7"}),
		"blocked requests":   bar(blocked),
		"an ended task":      bar(inboxCard{Act: actOpen, Kind: domain.InboxDone, TaskID: "7", Open: "Open result", Href: "/tasks/7"}),
		"a host's Dismiss":   host,
	} {
		buttons := regexp.MustCompile(`<button[^>]*>`).FindAllString(html, -1)
		if len(buttons) == 0 {
			t.Errorf("%s: no button: %s", name, html)
		}
		for _, b := range buttons {
			if !strings.Contains(b, "data-busy-on-submit") {
				t.Errorf("%s: this button never looks busy: %s", name, b)
			}
		}
	}
}

// answerButtons are the opening tags of the buttons that send an answer: those with hx-post and those that submit.
func answerButtons(html string) []string {
	var sent []string
	for _, b := range regexp.MustCompile(`<button[^>]*>`).FindAllString(html, -1) {
		if strings.Contains(b, "hx-post") || strings.Contains(b, `type="submit"`) {
			sent = append(sent, b)
		}
	}
	return sent
}
