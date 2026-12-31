package cli

import (
	"net/http"
	"strings"
	"testing"
)

func TestTaskEndPostsToTheTasksEndAndPrintsOneLine(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusOK, `{"task":{"id":"41","state":"done"}}`)
	out, errText, code := run(t, srv, "task", "end", "41")
	if code != 0 || out != "Ended task 41.\n" || errText != "" {
		t.Errorf("exit %d, out %q, err %q, want one line saying the task ended", code, out, errText)
	}
	if ask.method != "POST" || ask.path != "/api/tasks/41/end" {
		t.Errorf("the portal heard %+v, want POST /api/tasks/41/end", *ask)
	}
}

func TestTaskEndPrintsThePortalsSentenceWhenItRefuses(t *testing.T) {
	for status, sentence := range map[int]string{
		http.StatusConflict:  "Only a running task that a person started can be ended.",
		http.StatusForbidden: "You may look at this task but not change it.",
	} {
		srv, _ := boxMakingPortal(t, status, `{"error":"`+sentence+`"}`)
		out, errText, code := run(t, srv, "task", "end", "41")
		if code != 1 || out != "" || errText != "moor: "+sentence+"\n" {
			t.Errorf("status %d: exit %d, out %q, err %q, want the portal's sentence", status, code, out, errText)
		}
	}
}

func TestTaskEndOfATaskThatDoesNotExistSaysSo(t *testing.T) {
	srv, _ := boxMakingPortal(t, http.StatusNotFound, "")
	out, errText, code := run(t, srv, "task", "end", "99")
	if code != 1 || out != "" || errText != "moor: no task #99\n" {
		t.Errorf("exit %d, out %q, err %q, want no task #99", code, out, errText)
	}
}

func TestTaskEndWithoutOneIDIsUsageAndCallsNothing(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusOK, "")
	for _, args := range [][]string{{"task", "end"}, {"task", "end", "1", "2"}} {
		_, errText, code := run(t, srv, args...)
		if code != 1 || !strings.Contains(errText, "moor task end ID") {
			t.Errorf("%v: exit %d, err %q, want the usage of moor task end ID", args, code, errText)
		}
	}
	if ask.path != "" {
		t.Errorf("the portal was called: %+v", *ask)
	}
}
