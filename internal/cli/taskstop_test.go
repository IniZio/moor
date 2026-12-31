package cli

import (
	"net/http"
	"strings"
	"testing"
)

func TestTaskStopPostsToTheTasksStopAndPrintsOneLine(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusOK, `{"task":{"id":"41","state":"cancelled"}}`)
	out, errText, code := run(t, srv, "task", "stop", "41")
	if code != 0 || out != "Stopped task 41.\n" || errText != "" {
		t.Errorf("exit %d, out %q, err %q, want one line saying the task stopped", code, out, errText)
	}
	if ask.method != "POST" || ask.path != "/api/tasks/41/stop" {
		t.Errorf("the portal heard %+v, want POST /api/tasks/41/stop", *ask)
	}
}

func TestTaskStopPrintsThePortalsSentenceWhenItRefuses(t *testing.T) {
	for status, sentence := range map[int]string{
		http.StatusConflict:  "The task has already finished.",
		http.StatusForbidden: "You may look at this task but not change it.",
	} {
		srv, _ := boxMakingPortal(t, status, `{"error":"`+sentence+`"}`)
		out, errText, code := run(t, srv, "task", "stop", "41")
		if code != 1 || out != "" || errText != "moor: "+sentence+"\n" {
			t.Errorf("status %d: exit %d, out %q, err %q, want the portal's sentence", status, code, out, errText)
		}
	}
}

func TestTaskStopOfATaskThatDoesNotExistSaysSo(t *testing.T) {
	srv, _ := boxMakingPortal(t, http.StatusNotFound, "")
	out, errText, code := run(t, srv, "task", "stop", "99")
	if code != 1 || out != "" || errText != "moor: no task #99\n" {
		t.Errorf("exit %d, out %q, err %q, want no task #99", code, out, errText)
	}
}

func TestTaskStopWithoutOneIDIsUsageAndCallsNothing(t *testing.T) {
	srv, ask := boxMakingPortal(t, http.StatusOK, "")
	for _, args := range [][]string{{"task", "stop"}, {"task", "stop", "1", "2"}} {
		_, errText, code := run(t, srv, args...)
		if code != 1 || !strings.Contains(errText, "moor task stop ID") {
			t.Errorf("%v: exit %d, err %q, want the usage of moor task stop ID", args, code, errText)
		}
	}
	if ask.path != "" {
		t.Errorf("the portal was called: %+v", *ask)
	}
}

func TestTheUsageListsTaskStopBesideTaskEnd(t *testing.T) {
	if !strings.Contains(usage, "moor task stop ID   stop a task you started, also one that still waits") {
		t.Errorf("the usage lacks the line of moor task stop:\n%s", usage)
	}
}
