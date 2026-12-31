package cli

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestBoxRunStartsATaskInTheBoxAndPrintsItsNumberAndPage(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusCreated, `{"task":{"id":"41"},"box":"api"}`)
	out, errText, code := run(t, srv, "box", "run", "api", "-repo", "acme/app", "add a test")
	if code != 0 || out != "Started task 41 in Box api: "+srv.URL+"/tasks/41\n" || errText != "" {
		t.Errorf("exit %d, out %q, err %q, want the task's number and page", code, out, errText)
	}
	body := strings.ReplaceAll(ask.body, " ", "")
	if ask.method != "POST" || ask.path != "/api/tasks" || !strings.Contains(body, `"repository":"acme/app"`) || !strings.Contains(body, `"prompt":"addatest"`) || !strings.Contains(body, `"box":"api"`) {
		t.Errorf("the portal heard %+v, want POST /api/tasks with the repository, prompt and Box", *ask)
	}
}

func TestBoxRunFailsWhenThePortalStartedAnOrdinaryTask(t *testing.T) {
	srv, _ := boxMakingPortal(t, http.StatusCreated, `{"task":{"id":"41"}}`)
	out, errText, code := run(t, srv, "box", "run", "api", "-repo", "acme/app", "add a test")
	const want = "moor: This portal is being updated and did not start the task in Box api. It queued task 41 as an ordinary task: stop it, or let it run.\n"
	if code != 1 || out != "" || errText != want {
		t.Errorf("exit %d, out %q, err %q, want %q", code, out, errText, want)
	}
}

func TestBoxRunPrintsThePortalsRefusal(t *testing.T) {
	srv, _ := boxMakingPortal(t, http.StatusConflict, `{"error":"Box api is stopped, so a task cannot start in it."}`)
	_, errText, code := run(t, srv, "box", "run", "api", "-repo", "acme/app", "go")
	if code != 1 || errText != "moor: Box api is stopped, so a task cannot start in it.\n" {
		t.Errorf("exit %d, err %q, want the portal's sentence", code, errText)
	}
}

func TestBoxRunWithWaitAsksToWaitAndPrintsWhichTaskItWaitsBehind(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusCreated, `{"task":{"id":"42"},"box":"api","waits_behind":"41"}`)
	out, errText, code := run(t, srv, "box", "run", "api", "-wait", "-repo", "acme/app", "add a test")
	if code != 0 || out != "Task 42 waits for Box api, behind task 41: "+srv.URL+"/tasks/42\n" || errText != "" {
		t.Errorf("exit %d, out %q, err %q, want the task waiting behind task 41", code, out, errText)
	}
	if body := strings.ReplaceAll(ask.body, " ", ""); !strings.Contains(body, `"wait":true`) {
		t.Errorf("the portal heard %q, want wait true", ask.body)
	}
}

func TestBoxRunWithWaitInAFreeBoxPrintsThatItStarted(t *testing.T) {
	srv, _ := boxMakingPortal(t, http.StatusCreated, `{"task":{"id":"42"},"box":"api"}`)
	out, _, code := run(t, srv, "box", "run", "api", "-wait", "-repo", "acme/app", "go")
	if code != 0 || out != "Started task 42 in Box api: "+srv.URL+"/tasks/42\n" {
		t.Errorf("exit %d, out %q, want the task started", code, out)
	}
}

func TestBoxRunWithNoWaitSendsWaitFalse(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusCreated, `{"task":{"id":"42"},"box":"api"}`)
	run(t, srv, "box", "run", "api", "-repo", "acme/app", "go")
	if body := strings.ReplaceAll(ask.body, " ", ""); !strings.Contains(body, `"wait":false`) {
		t.Errorf("the portal heard %q, want wait false", ask.body)
	}
}

func TestBoxRunWithWaitInABoxBeingMadePrintsThatTheTaskWaitsForTheBoxNotThatItStarted(t *testing.T) {
	srv, _ := boxMakingPortal(t, http.StatusCreated, `{"task":{"id":"42"},"box":"api","waits_for_box":true}`)
	out, errText, code := run(t, srv, "box", "run", "api", "-wait", "-repo", "acme/app", "add a test")
	if code != 0 || out != "Task 42 waits for Box api to be made, then starts: "+srv.URL+"/tasks/42\n" || errText != "" {
		t.Errorf("exit %d, out %q, err %q, want the task waiting for the Box to be made", code, out, errText)
	}
}

// sentForge is the forge field of the body the portal heard, and whether it was sent at all.
func sentForge(t *testing.T, body string) (forge any, sent bool) {
	t.Helper()
	var heard map[string]any
	if err := json.Unmarshal([]byte(body), &heard); err != nil {
		t.Fatalf("the portal heard %q: %v", body, err)
	}
	forge, sent = heard["forge"]
	return forge, sent
}

func TestBoxRunWithAccessSendsItAsTheForgeList(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusCreated, `{"task":{"id":"41"},"box":"api"}`)
	_, errText, code := run(t, srv, "box", "run", "api", "-access", "push,pull_request", "-repo", "acme/app", "go")
	forge, sent := sentForge(t, ask.body)
	if code != 0 || errText != "" || !sent || !reflect.DeepEqual(forge, []any{"push", "pull_request"}) {
		t.Errorf("exit %d, err %q, forge %v (sent %v), want [push pull_request]", code, errText, forge, sent)
	}
}

func TestBoxRunWithNoAccessSendsNoForgeField(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusCreated, `{"task":{"id":"41"},"box":"api"}`)
	run(t, srv, "box", "run", "api", "-repo", "acme/app", "go")
	if forge, sent := sentForge(t, ask.body); sent {
		t.Errorf("the portal heard forge %v, want the field left out so the repository's default applies", forge)
	}
}

func TestBoxRunWithAnEmptyAccessSendsAnEmptyList(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusCreated, `{"task":{"id":"41"},"box":"api"}`)
	run(t, srv, "box", "run", "api", "-access", "", "-repo", "acme/app", "go")
	forge, sent := sentForge(t, ask.body)
	if list, ok := forge.([]any); !sent || !ok || len(list) != 0 {
		t.Errorf("the portal heard forge %v (sent %v), want an empty list, which the API reads as none", forge, sent)
	}
}

func TestBoxRunPrintsThePortalsRefusalOfAnAccessWord(t *testing.T) {
	const refusal = "Access delete is not one of read, push, pull_request, comment, review, label."
	srv, _ := boxMakingPortal(t, http.StatusBadRequest, `{"error":"`+refusal+`"}`)
	out, errText, code := run(t, srv, "box", "run", "api", "-access", "delete", "-repo", "acme/app", "go")
	if code != 1 || out != "" || errText != "moor: "+refusal+"\n" {
		t.Errorf("exit %d, out %q, err %q, want the portal's sentence as it came", code, out, errText)
	}
}

func TestBoxRunUsageSaysWhatAccessIs(t *testing.T) {
	srv, _ := boxMakingPortal(t, http.StatusCreated, `{}`)
	_, errText, _ := run(t, srv, "box", "run", "api", "-h")
	const help = "what the task may do on GitHub for this run: read, push, pull_request, comment, review, label; left out, what the repository's settings give"
	if !strings.Contains(errText, "-access string") || !strings.Contains(errText, help) {
		t.Errorf("flag help %q, want -access with %q", errText, help)
	}
	_, errText, _ = run(t, srv, "box", "run", "api")
	if !strings.Contains(errText, "moor box run NAME [-wait] [-access LIST] -repo OWNER/NAME [-harness H] PROMPT") {
		t.Errorf("usage %q, want the line with [-access LIST]", errText)
	}
}
