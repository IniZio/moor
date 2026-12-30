package cli

import (
	"net/http"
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
	srv, _ := boxMakingPortal(t, http.StatusConflict, `{"error":"Box api is asleep. Start it, then start the task."}`)
	_, errText, code := run(t, srv, "box", "run", "api", "-repo", "acme/app", "go")
	if code != 1 || errText != "moor: Box api is asleep. Start it, then start the task.\n" {
		t.Errorf("exit %d, err %q, want the portal's sentence", code, errText)
	}
}
